package monitoring

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func testHTTPSExecutionCheck(t *testing.T) Check {
	t.Helper()

	check := testHTTPExecutionCheck(t)
	check.Config.Type = TypeHTTPS
	check.Config.Port = 8443
	check.Config.ServerName = "nas.home.arpa"

	return check
}

// testMonitoringTLSCertificate creates a temporary
// certificate authority and signed server certificate.
//
// The returned trust pool contains only the test CA.
func testMonitoringTLSCertificate(
	t *testing.T,
	expired bool,
) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	now := time.Now()

	rootKey, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	rootTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "RackOS monitoring test CA",
		},
		NotBefore: now.Add(-2 * time.Hour),
		NotAfter:  now.Add(2 * time.Hour),

		IsCA:                  true,
		BasicConstraintsValid: true,

		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign,
	}

	rootDER, err := x509.CreateCertificate(
		rand.Reader,
		rootTemplate,
		rootTemplate,
		&rootKey.PublicKey,
		rootKey,
	)

	if err != nil {
		t.Fatal(err)
	}

	root, err := x509.ParseCertificate(rootDER)

	if err != nil {
		t.Fatal(err)
	}

	serverKey, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject: pkix.Name{
			CommonName: "RackOS monitoring test server",
		},

		NotBefore: now.Add(-time.Hour),
		NotAfter:  now.Add(time.Hour),

		DNSNames: []string{
			"nas.home.arpa",
		},

		IPAddresses: []net.IP{
			net.IPv4(192, 168, 1, 10),
		},

		KeyUsage: x509.KeyUsageDigitalSignature,

		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},

		BasicConstraintsValid: true,
	}

	if expired {
		serverTemplate.NotAfter =
			now.Add(-30 * time.Minute)
	}

	serverDER, err := x509.CreateCertificate(
		rand.Reader,
		serverTemplate,
		root,
		&serverKey.PublicKey,
		rootKey,
	)

	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(root)

	return tls.Certificate{
		Certificate: [][]byte{
			serverDER,
			rootDER,
		},
		PrivateKey: serverKey,
	}, roots
}

type httpsWireObservation struct {
	serverName   string
	tlsVersion   uint16
	request      *http.Request
	handshakeErr error
	readErr      error
	writeErr     error
	closeErr     error
	extraBytes   int
}

func runHTTPSWireTest(
	t *testing.T,
	check Check,
	certificate tls.Certificate,
	roots *x509.CertPool,
	version uint16,
	response string,
) (ExecutionResult, httpsWireObservation) {
	t.Helper()

	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	if err := remote.SetDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		calls.Add(1)

		if network != "tcp4" ||
			address != "192.168.1.10:8443" {
			return nil, errors.New(
				"unexpected HTTPS destination",
			)
		}

		return local, nil
	}

	serverConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,

		Certificates: []tls.Certificate{
			certificate,
		},

		NextProtos: []string{
			"http/1.1",
		},
	}

	if version != 0 {
		serverConfig.MinVersion = version
		serverConfig.MaxVersion = version
	}

	observed := make(
		chan httpsWireObservation,
		1,
	)

	go func() {
		var observation httpsWireObservation

		defer func() {
			_ = remote.Close()
			observed <- observation
		}()

		server := tls.Server(
			remote,
			serverConfig,
		)

		observation.handshakeErr =
			server.Handshake()

		if observation.handshakeErr != nil {
			return
		}

		state := server.ConnectionState()

		observation.serverName = state.ServerName
		observation.tlsVersion = state.Version

		observation.request, observation.readErr =
			http.ReadRequest(
				bufio.NewReader(server),
			)

		if observation.readErr != nil {
			return
		}

		_, observation.writeErr = io.WriteString(
			server,
			response,
		)

		if observation.writeErr != nil {
			return
		}

		var buffer [1]byte

		observation.extraBytes,
			observation.closeErr = server.Read(
			buffer[:],
		)
	}()

	executor := &NetworkExecutor{
		dialer:   dialer,
		tlsRoots: roots,
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	observation := <-observed

	if calls.Load() != 1 {
		t.Fatal("incorrect HTTPS connection attempt count")
	}

	if err := result.validateForCheck(check); err != nil {
		t.Fatal(err)
	}

	return result, observation
}

func TestHTTPSExecutorVerifiedIdentity(t *testing.T) {
	certificate, roots :=
		testMonitoringTLSCertificate(t, false)

	tests := []struct {
		name       string
		serverName string
		version    uint16
		authority  string
		sni        string
	}{
		{
			"TLS 1.2 DNS identity",
			"nas.home.arpa",
			tls.VersionTLS12,
			"nas.home.arpa:8443",
			"nas.home.arpa",
		},
		{
			"TLS 1.3 DNS identity",
			"nas.home.arpa",
			tls.VersionTLS13,
			"nas.home.arpa:8443",
			"nas.home.arpa",
		},
		{
			"TLS 1.3 IP identity",
			"",
			tls.VersionTLS13,
			"192.168.1.10:8443",
			"",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testHTTPSExecutionCheck(t)
			check.Config.ServerName = tc.serverName

			result, observation := runHTTPSWireTest(
				t,
				check,
				certificate,
				roots,
				tc.version,
				"HTTP/1.1 200 OK\r\n"+
					"Content-Length: 0\r\n"+
					"Connection: close\r\n\r\n",
			)

			if result.Classification != ResultSuccess ||
				result.HTTPStatus != 200 {
				t.Fatalf(
					"incorrect HTTPS result: %+v",
					result,
				)
			}

			if observation.handshakeErr != nil {
				t.Fatal(observation.handshakeErr)
			}

			if observation.readErr != nil {
				t.Fatal(observation.readErr)
			}

			if observation.writeErr != nil {
				t.Fatal(observation.writeErr)
			}

			if observation.tlsVersion != tc.version {
				t.Fatal("incorrect negotiated TLS version")
			}

			if observation.serverName != tc.sni {
				t.Fatal("incorrect TLS SNI")
			}

			request := observation.request

			if request.Method != http.MethodGet ||
				request.Host != tc.authority ||
				request.RequestURI != check.Config.Path {
				t.Fatal("incorrect HTTPS request")
			}

			if observation.extraBytes != 0 ||
				observation.closeErr == nil {
				t.Fatal("HTTPS connection was not closed")
			}

			var networkError net.Error

			if errors.As(
				observation.closeErr,
				&networkError,
			) && networkError.Timeout() {
				t.Fatal("HTTPS connection cleanup timed out")
			}
		})
	}
}

func TestHTTPSExecutorRejectsInvalidCertificates(
	t *testing.T,
) {
	validCertificate, validRoots :=
		testMonitoringTLSCertificate(t, false)

	expiredCertificate, expiredRoots :=
		testMonitoringTLSCertificate(t, true)

	tests := []struct {
		name        string
		certificate tls.Certificate
		roots       *x509.CertPool
		serverName  string
	}{
		{
			"untrusted certificate chain",
			validCertificate,
			x509.NewCertPool(),
			"nas.home.arpa",
		},
		{
			"incorrect DNS identity",
			validCertificate,
			validRoots,
			"other.home.arpa",
		},
		{
			"expired certificate",
			expiredCertificate,
			expiredRoots,
			"nas.home.arpa",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testHTTPSExecutionCheck(t)
			check.Config.ServerName = tc.serverName

			result, observation := runHTTPSWireTest(
				t,
				check,
				tc.certificate,
				tc.roots,
				tls.VersionTLS13,
				"HTTP/1.1 200 OK\r\n"+
					"Content-Length: 0\r\n\r\n",
			)

			if result.Classification !=
				ResultTLSVerificationFailure ||
				result.HTTPStatus != 0 {
				t.Fatalf(
					"certificate failure misclassified: %+v",
					result,
				)
			}

			if observation.request != nil {
				t.Fatal("HTTP request sent after TLS verification failure")
			}
		})
	}
}

func TestHTTPSExecutorRejectsLegacyTLS(t *testing.T) {
	certificate, roots :=
		testMonitoringTLSCertificate(t, false)

	check := testHTTPSExecutionCheck(t)

	result, observation := runHTTPSWireTest(
		t,
		check,
		certificate,
		roots,
		tls.VersionTLS11,
		"HTTP/1.1 200 OK\r\n"+
			"Content-Length: 0\r\n\r\n",
	)

	if result.Classification == ResultSuccess ||
		result.HTTPStatus != 0 {
		t.Fatal("legacy TLS connection established health")
	}

	if observation.request != nil {
		t.Fatal("HTTP request sent over prohibited TLS version")
	}
}

func TestHTTPSExecutorNeverFollowsRedirects(t *testing.T) {
	certificate, roots :=
		testMonitoringTLSCertificate(t, false)

	check := testHTTPSExecutionCheck(t)

	t.Setenv(
		"HTTPS_PROXY",
		"http://127.0.0.1:9999",
	)

	t.Setenv(
		"https_proxy",
		"http://127.0.0.1:9999",
	)

	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	result, observation := runHTTPSWireTest(
		t,
		check,
		certificate,
		roots,
		tls.VersionTLS13,
		"HTTP/1.1 302 Found\r\n"+
			"Location: https://8.8.8.8/\r\n"+
			"Content-Length: 0\r\n"+
			"Connection: close\r\n\r\n",
	)

	if result.Classification != ResultHTTPStatusFailure ||
		result.HTTPStatus != 302 {
		t.Fatal("HTTPS redirect was not evaluated directly")
	}

	if observation.request == nil ||
		observation.request.Host != "nas.home.arpa:8443" ||
		observation.request.RequestURI != check.Config.Path {
		t.Fatal("proxy environment altered HTTPS request")
	}

	if observation.extraBytes != 0 {
		t.Fatal("HTTPS executor sent additional request data")
	}
}

func TestHTTPSExecutorPolicyDenied(t *testing.T) {
	check := testHTTPSExecutionCheck(t)

	executor := NewNetworkExecutor(
		DestinationPolicy{},
	)

	if executor.tlsRoots != nil {
		t.Fatal("production executor did not select system roots")
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultPolicyDenied ||
		result.HTTPStatus != 0 {
		t.Fatal("HTTPS execution bypassed destination policy")
	}
}

// httpsTrackedConn observes actual underlying
// connection closure without relying on timing alone.
type httpsTrackedConn struct {
	net.Conn

	closed     chan struct{}
	closedOnce atomic.Bool
}

func (c *httpsTrackedConn) Close() error {
	err := c.Conn.Close()

	if c.closedOnce.CompareAndSwap(false, true) {
		close(c.closed)
	}

	return err
}

func TestHTTPSExecutorHandshakeDeadline(t *testing.T) {
	tests := []struct {
		name         string
		cancelParent bool
	}{
		{"configured timeout", false},
		{"parent cancellation", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testHTTPSExecutionCheck(t)
			check.Config.Timeout = MinTimeout

			dialer := testProtectedDialer(t)

			local, remote := net.Pipe()

			defer local.Close()
			defer remote.Close()

			tracked := &httpsTrackedConn{
				Conn:   local,
				closed: make(chan struct{}),
			}

			ctx, cancel := context.WithCancel(
				context.Background(),
			)

			defer cancel()

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				return tracked, nil
			}

			received := make(chan error, 1)

			if tc.cancelParent {
				if err := remote.SetReadDeadline(
					time.Now().Add(3 * time.Second),
				); err != nil {
					t.Fatal(err)
				}

				go func() {
					var buffer [1]byte

					// Observe the beginning of the TLS
					// handshake before canceling.
					_, err := remote.Read(buffer[:])

					if err == nil {
						cancel()
					}

					received <- err
				}()
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			// The remote peer never completes the
			// TLS handshake.
			result, err := executor.Execute(
				ctx,
				check,
			)

			if tc.cancelParent {
				if readErr := <-received; readErr != nil {
					t.Fatal(readErr)
				}

				if !errors.Is(err, context.Canceled) {
					t.Fatalf(
						"incorrect cancellation error: %v",
						err,
					)
				}

				if result != (ExecutionResult{}) {
					t.Fatal("canceled handshake returned a result")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}

				if result.Classification != ResultTimeout ||
					result.HTTPStatus != 0 {
					t.Fatal("stalled TLS handshake did not time out")
				}
			}

			// The HTTP transport can complete its
			// cancellation before its dial goroutine
			// finishes cleaning up the socket.
			select {
			case <-tracked.closed:
			case <-time.After(3 * time.Second):
				t.Fatal("TLS connection was not released")
			}

			assertDialerConnectionClosed(
				t,
				remote,
			)
		})
	}
}

func TestNormalizeTLSHandshakeError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{
			"certificate verification",
			&tls.CertificateVerificationError{
				Err: errors.New(
					"sensitive certificate diagnostic",
				),
			},
			ErrTLSVerificationFailed,
		},
		{
			"local trust store unavailable",
			&tls.CertificateVerificationError{
				Err: x509.SystemRootsError{
					Err: errors.New(
						"sensitive local trust-store error",
					),
				},
			},
			ErrDialInternalFailure,
		},
		{
			"unexpected EOF",
			io.ErrUnexpectedEOF,
			ErrDialNetworkFailure,
		},
		{
			"deadline exceeded",
			context.DeadlineExceeded,
			context.DeadlineExceeded,
		},
		{
			"cancellation",
			context.Canceled,
			context.Canceled,
		},
		{
			"unexpected TLS error",
			errors.New("sensitive TLS diagnostic"),
			ErrDialInternalFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeTLSHandshakeError(
				tc.err,
			)

			if got != tc.want {
				t.Fatalf(
					"expected %v, got %v",
					tc.want,
					got,
				)
			}
		})
	}
}
func TestHTTPSCertificateErrorPropagation(t *testing.T) {
	raw := &tls.CertificateVerificationError{
		Err: errors.New(
			"synthetic certificate verification failure",
		),
	}

	normalized := normalizeTLSHandshakeError(raw)

	if !errors.Is(normalized, ErrTLSVerificationFailed) {
		t.Fatalf(
			"TLS normalization lost certificate failure: %v",
			normalized,
		)
	}

	for _, err := range []error{
		normalized,
		errors.Join(
			errors.New("synthetic transport wrapper"),
			normalized,
		),
	} {
		outcome, executionErr := classifyHTTPError(err)

		if executionErr != nil {
			t.Fatal(executionErr)
		}

		if outcome.classification !=
			ResultTLSVerificationFailure {
			t.Fatalf(
				"HTTP classification lost certificate failure: %s",
				outcome.classification,
			)
		}

		if outcome.httpStatus != 0 {
			t.Fatal("certificate failure returned HTTP status")
		}
	}
}
