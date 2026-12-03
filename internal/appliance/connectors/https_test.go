package connectors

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
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const testAuthorization = "PVEAPIToken=rackos@pve!monitoring=synthetic-test-token"

const testAPIPath = "/api2/json/cluster/resources"

func testHTTPSConfig() ConnectorConfig {
	cfg := validConfig()

	cfg.Enabled = true

	return cfg
}

func newTestHTTPSCertificate(
	t *testing.T,
	expired bool,
) (tls.Certificate, CertificateTrust) {
	t.Helper()

	root, rootKey, bundle := newTestCA(
		t,
		"RackOS Connector HTTPS Test CA",
	)

	trust, err := NewCustomCertificateTrust(
		bundle,
	)

	if err != nil {
		t.Fatal(err)
	}

	key, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),

		Subject: pkix.Name{
			CommonName: "Connector HTTPS Test Server",
		},

		NotBefore: now.Add(-30 * time.Minute),
		NotAfter:  now.Add(30 * time.Minute),

		DNSNames: []string{
			"pve01.home.arpa",
		},

		IPAddresses: []net.IP{
			net.IPv4(192, 168, 1, 20),
		},

		KeyUsage: x509.KeyUsageDigitalSignature,

		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
		},

		BasicConstraintsValid: true,
	}

	if expired {
		template.NotAfter =
			now.Add(-5 * time.Minute)
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		root,
		&key.PublicKey,
		rootKey,
	)

	if err != nil {
		t.Fatal(err)
	}

	return tls.Certificate{
		Certificate: [][]byte{
			der,
			root.Raw,
		},

		PrivateKey: key,
	}, trust
}

func testHTTPSPolicy(
	t *testing.T,
) outbound.DestinationPolicy {
	t.Helper()

	policy, err :=
		outbound.NewDestinationPolicy(
			[]string{"192.168.1.0/24"},
		)

	if err != nil {
		t.Fatal(err)
	}

	return policy
}

func testHTTPSInterfaces() (
	[]netip.Prefix,
	error,
) {
	return []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/8"),
		netip.MustParsePrefix("192.168.1.5/24"),
	}, nil
}

type httpsWireObservation struct {
	request      *http.Request
	serverName   string
	tlsVersion   uint16
	handshakeErr error
	readErr      error
	writeErr     error
}

func runHTTPSExchange(
	t *testing.T,
	cfg ConnectorConfig,
	certificate tls.Certificate,
	trust CertificateTrust,
	version uint16,
	response string,
) (HTTPSResponse, error, httpsWireObservation) {
	t.Helper()

	policy := testHTTPSPolicy(t)

	client, err := NewHTTPSClient(
		cfg,
		policy,
		trust,
	)

	if err != nil {
		t.Fatal(err)
	}

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	if err := remote.SetDeadline(
		time.Now().Add(5 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	dialCalls := 0

	client.dialTCP = func(
		ctx context.Context,
		target netip.AddrPort,
	) (net.Conn, error) {
		// Retain the actual shared authorization
		// implementation while substituting only
		// the controlled network connection.
		return outbound.DialTCPWithDependencies(
			ctx,
			policy,
			target,
			testHTTPSInterfaces,

			func(
				_ context.Context,
				network string,
				address string,
			) (net.Conn, error) {
				dialCalls++

				if network != "tcp4" ||
					address != "192.168.1.20:8006" {
					return nil, errors.New(
						"unexpected fixture destination",
					)
				}

				return local, nil
			},
		)
	}

	serverConfig := &tls.Config{
		MinVersion: version,
		MaxVersion: version,

		Certificates: []tls.Certificate{
			certificate,
		},

		NextProtos: []string{
			"http/1.1",
		},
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

		observation.serverName =
			state.ServerName

		observation.tlsVersion =
			state.Version

		observation.request,
			observation.readErr =
			http.ReadRequest(
				bufio.NewReader(server),
			)

		if observation.readErr != nil {
			return
		}

		_, observation.writeErr =
			io.WriteString(
				server,
				response,
			)
	}()

	result, requestErr := client.Get(
		context.Background(),
		testAPIPath,
		testAuthorization,
	)

	observation := <-observed

	if dialCalls != 1 {
		t.Fatal(
			"incorrect protected HTTPS connection count",
		)
	}

	return result, requestErr, observation
}

func jsonHTTPSResponse(body string) string {
	return fmt.Sprintf(
		"HTTP/1.1 200 OK\r\n"+
			"Content-Type: application/json\r\n"+
			"Content-Length: %d\r\n"+
			"Connection: close\r\n\r\n%s",
		len(body),
		body,
	)
}

func TestHTTPSClientVerifiedIdentity(t *testing.T) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	tests := []struct {
		name       string
		serverName string
		version    uint16
		authority  string
		sni        string
	}{
		{
			"TLS 1.2 DNS identity",
			"pve01.home.arpa",
			tls.VersionTLS12,
			"pve01.home.arpa:8006",
			"pve01.home.arpa",
		},
		{
			"TLS 1.3 DNS identity",
			"pve01.home.arpa",
			tls.VersionTLS13,
			"pve01.home.arpa:8006",
			"pve01.home.arpa",
		},
		{
			"TLS 1.3 IP identity",
			"",
			tls.VersionTLS13,
			"192.168.1.20:8006",
			"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testHTTPSConfig()

			cfg.ServerName = tt.serverName

			const body = `{"data":[]}`

			result, err, observation :=
				runHTTPSExchange(
					t,
					cfg,
					certificate,
					trust,
					tt.version,
					jsonHTTPSResponse(body),
				)

			if err != nil {
				t.Fatal(err)
			}

			if result.StatusCode != 200 ||
				string(result.Body) != body {
				t.Fatal("incorrect HTTPS response")
			}

			if observation.handshakeErr != nil ||
				observation.readErr != nil ||
				observation.writeErr != nil {
				t.Fatal("HTTPS fixture exchange failed")
			}

			if observation.tlsVersion != tt.version {
				t.Fatal("incorrect TLS version")
			}

			if observation.serverName != tt.sni {
				t.Fatal("incorrect TLS SNI")
			}

			request := observation.request

			if request == nil {
				t.Fatal("HTTPS request missing")
			}

			if request.Method != http.MethodGet ||
				request.Host != tt.authority ||
				request.RequestURI != testAPIPath {
				t.Fatal("incorrect HTTPS request")
			}

			if request.Header.Get(
				"Authorization",
			) != testAuthorization {
				t.Fatal(
					"authorization header was not preserved",
				)
			}

			if request.Header.Get(
				"Accept",
			) != "application/json" {
				t.Fatal("incorrect response media preference")
			}

			if request.Header.Get(
				"Accept-Encoding",
			) != "identity" {
				t.Fatal("unexpected compression negotiation")
			}

			if !request.Close {
				t.Fatal("connection reuse was not disabled")
			}
		})
	}
}

func TestHTTPSClientRejectsInvalidCertificates(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	expiredCertificate, expiredTrust :=
		newTestHTTPSCertificate(
			t,
			true,
		)

	_, _, unrelatedBundle := newTestCA(
		t,
		"Unrelated Connector CA",
	)

	unrelatedTrust, err :=
		NewCustomCertificateTrust(
			unrelatedBundle,
		)

	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		certificate tls.Certificate
		trust       CertificateTrust
		serverName  string
	}{
		{
			"untrusted certificate chain",
			certificate,
			unrelatedTrust,
			"pve01.home.arpa",
		},
		{
			"incorrect DNS identity",
			certificate,
			trust,
			"other.home.arpa",
		},
		{
			"expired certificate",
			expiredCertificate,
			expiredTrust,
			"pve01.home.arpa",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testHTTPSConfig()

			cfg.ServerName = tt.serverName

			result, err, observation :=
				runHTTPSExchange(
					t,
					cfg,
					tt.certificate,
					tt.trust,
					tls.VersionTLS13,
					jsonHTTPSResponse(
						`{"data":[]}`,
					),
				)

			if !errors.Is(
				err,
				ErrTLSVerificationFailed,
			) {
				t.Fatalf(
					"incorrect TLS verification result: %v",
					err,
				)
			}

			if result.StatusCode != 0 ||
				result.Body != nil {
				t.Fatal(
					"certificate failure returned response data",
				)
			}

			if observation.request != nil {
				t.Fatal(
					"HTTP request transmitted after certificate verification failure",
				)
			}
		})
	}
}

func TestHTTPSClientRejectsLegacyTLS(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	result, err, observation :=
		runHTTPSExchange(
			t,
			testHTTPSConfig(),
			certificate,
			trust,
			tls.VersionTLS11,
			jsonHTTPSResponse(
				`{"data":[]}`,
			),
		)

	if err == nil ||
		result.StatusCode != 0 ||
		result.Body != nil {
		t.Fatal("legacy TLS negotiation succeeded")
	}

	if observation.request != nil {
		t.Fatal(
			"authorization transmitted over legacy TLS",
		)
	}
}

func TestHTTPSClientRedirectAndProxyIsolation(
	t *testing.T,
) {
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

	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	const body = "synthetic upstream diagnostic"

	response := fmt.Sprintf(
		"HTTP/1.1 302 Found\r\n"+
			"Location: https://8.8.8.8/\r\n"+
			"Content-Length: %d\r\n"+
			"Connection: close\r\n\r\n%s",
		len(body),
		body,
	)

	result, err, observation :=
		runHTTPSExchange(
			t,
			testHTTPSConfig(),
			certificate,
			trust,
			tls.VersionTLS13,
			response,
		)

	if err != nil {
		t.Fatal(err)
	}

	if result.StatusCode != 302 ||
		result.Body != nil {
		t.Fatal("redirect was not isolated")
	}

	if observation.request == nil ||
		observation.request.Host != "pve01.home.arpa:8006" ||
		observation.request.RequestURI != testAPIPath {
		t.Fatal("proxy environment changed destination")
	}
}

func TestHTTPSClientDiscardsErrorBodies(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	for _, status := range []int{
		400,
		401,
		403,
		404,
		429,
		500,
		503,
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			const body = "synthetic-sensitive-upstream-diagnostic"

			response := fmt.Sprintf(
				"HTTP/1.1 %d Failure\r\n"+
					"Content-Length: %d\r\n"+
					"Connection: close\r\n\r\n%s",
				status,
				len(body),
				body,
			)

			result, err, _ :=
				runHTTPSExchange(
					t,
					testHTTPSConfig(),
					certificate,
					trust,
					tls.VersionTLS13,
					response,
				)

			if err != nil {
				t.Fatal(err)
			}

			if result.StatusCode != status {
				t.Fatal("HTTP status was not preserved")
			}

			if result.Body != nil {
				t.Fatal("upstream error body was exposed")
			}
		})
	}
}

func TestHTTPSClientResponseValidation(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	tests := []struct {
		name     string
		response string
		want     error
	}{
		{
			"unsupported media type",

			"HTTP/1.1 200 OK\r\n" +
				"Content-Type: text/html\r\n" +
				"Content-Length: 0\r\n\r\n",

			ErrInvalidHTTPSResponse,
		},
		{
			"missing media type",

			"HTTP/1.1 200 OK\r\n" +
				"Content-Length: 0\r\n\r\n",

			ErrInvalidHTTPSResponse,
		},
		{
			"unsupported compression",

			"HTTP/1.1 200 OK\r\n" +
				"Content-Type: application/json\r\n" +
				"Content-Encoding: gzip\r\n" +
				"Content-Length: 0\r\n\r\n",

			ErrInvalidHTTPSResponse,
		},
		{
			"multiple content encodings",

			"HTTP/1.1 200 OK\r\n" +
				"Content-Type: application/json\r\n" +
				"Content-Encoding: identity\r\n" +
				"Content-Encoding: gzip\r\n" +
				"Content-Length: 0\r\n\r\n",

			ErrInvalidHTTPSResponse,
		},
		{
			"oversized declared response",

			fmt.Sprintf(
				"HTTP/1.1 200 OK\r\n"+
					"Content-Type: application/json\r\n"+
					"Content-Length: %d\r\n\r\n",
				MaxHTTPSResponseBodyBytes+1,
			),

			ErrHTTPSResponseTooLarge,
		},
		{
			"truncated response",

			"HTTP/1.1 200 OK\r\n" +
				"Content-Type: application/json\r\n" +
				"Content-Length: 100\r\n\r\n" +
				"{}",

			outbound.ErrDialNetworkFailure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err, _ :=
				runHTTPSExchange(
					t,
					testHTTPSConfig(),
					certificate,
					trust,
					tls.VersionTLS13,
					tt.response,
				)

			if !errors.Is(err, tt.want) {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					err,
				)
			}

			if result.StatusCode != 0 ||
				result.Body != nil {
				t.Fatal("invalid response returned data")
			}
		})
	}
}

func TestHTTPSClientChunkedResponseLimit(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	body := strings.Repeat(
		"x",
		MaxHTTPSResponseBodyBytes+1,
	)

	response := fmt.Sprintf(
		"HTTP/1.1 200 OK\r\n"+
			"Content-Type: application/json\r\n"+
			"Transfer-Encoding: chunked\r\n"+
			"Connection: close\r\n\r\n"+
			"%x\r\n%s\r\n0\r\n\r\n",
		len(body),
		body,
	)

	result, err, _ := runHTTPSExchange(
		t,
		testHTTPSConfig(),
		certificate,
		trust,
		tls.VersionTLS13,
		response,
	)

	if !errors.Is(
		err,
		ErrHTTPSResponseTooLarge,
	) {
		t.Fatalf(
			"chunked response limit failed: %v",
			err,
		)
	}

	if result.Body != nil {
		t.Fatal("oversized response returned body")
	}
}

func TestHTTPSClientResponseHeaderLimit(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	response :=
		"HTTP/1.1 200 OK\r\n" +
			"Content-Type: application/json\r\n" +
			"X-Synthetic-Header: " +
			strings.Repeat(
				"x",
				MaxHTTPSResponseHeaderBytes+1024,
			) +
			"\r\nContent-Length: 0\r\n\r\n"

	result, err, _ := runHTTPSExchange(
		t,
		testHTTPSConfig(),
		certificate,
		trust,
		tls.VersionTLS13,
		response,
	)

	if err == nil ||
		result.Body != nil ||
		result.StatusCode != 0 {
		t.Fatal("oversized response headers accepted")
	}
}
