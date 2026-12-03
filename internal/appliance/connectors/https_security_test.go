package connectors

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func TestHTTPSClientRejectsInvalidConfiguration(
	t *testing.T,
) {
	cfg := testHTTPSConfig()

	cfg.Port = 0

	client, err := NewHTTPSClient(
		cfg,
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if client != nil ||
		!errors.Is(
			err,
			ErrInvalidConnectorConfig,
		) {
		t.Fatal("invalid configuration accepted")
	}
}

func TestHTTPSClientRejectsDisabledConnector(
	t *testing.T,
) {
	cfg := testHTTPSConfig()

	cfg.Enabled = false

	client, err := NewHTTPSClient(
		cfg,
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if client != nil ||
		!errors.Is(
			err,
			ErrHTTPSClientUnavailable,
		) {
		t.Fatal("disabled connector accepted")
	}
}

func TestHTTPSClientRejectsUnavailableTrust(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		testHTTPSPolicy(t),
		CertificateTrust{},
	)

	if client != nil ||
		!errors.Is(
			err,
			ErrCertificateTrustUnavailable,
		) {
		t.Fatal("unavailable trust did not fail closed")
	}
}

func TestHTTPSClientZeroValue(t *testing.T) {
	var zero HTTPSClient

	for _, client := range []*HTTPSClient{
		nil,
		&zero,
	} {
		_, err := client.Get(
			context.Background(),
			testAPIPath,
			testAuthorization,
		)

		if !errors.Is(
			err,
			ErrHTTPSClientUnavailable,
		) {
			t.Fatal("uninitialized HTTPS client accepted")
		}
	}
}

func TestHTTPSClientDenyByDefault(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		outbound.DestinationPolicy{},
		NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	result, err := client.Get(
		context.Background(),
		testAPIPath,
		testAuthorization,
	)

	if !errors.Is(
		err,
		outbound.ErrDestinationDenied,
	) {
		t.Fatalf(
			"empty policy did not deny HTTPS request: %v",
			err,
		)
	}

	if result.StatusCode != 0 ||
		result.Body != nil {
		t.Fatal("denied request returned response data")
	}
}

func TestHTTPSClientRejectsInvalidPathsBeforeDial(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	client.dialTCP = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		t.Fatal("invalid request initiated a connection")
		return nil, nil
	}

	paths := []string{
		"",
		"api2/json/version",
		"https://example.com/api",
		"//example.com/api",
		"/api/../version",
		"/api/./version",
		"/api//version",
		"/api?type=node",
		"/api#fragment",
		"/api/%2e%2e/version",
		"/api\\version",
		"/api\nversion",
		"/api version",
		"/api/\x00",
		"/" + strings.Repeat(
			"a",
			MaxHTTPSRequestPathBytes,
		),
	}

	for index, path := range paths {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			_, err := client.Get(
				context.Background(),
				path,
				testAuthorization,
			)

			if !errors.Is(
				err,
				ErrInvalidHTTPSRequest,
			) {
				t.Fatal("invalid request path accepted")
			}
		})
	}
}

func TestHTTPSClientRejectsInvalidAuthorizationBeforeDial(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	client.dialTCP = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		t.Fatal(
			"invalid authorization initiated a connection",
		)

		return nil, nil
	}

	values := []string{
		"",
		" ",
		" leading",
		"trailing ",
		"credential\r\nX-Injected: value",
		"credential\n",
		"credential\tvalue",
		"credential\x00value",
		"credential\x7f",
		"credential-é",
		strings.Repeat(
			"a",
			MaxAuthorizationValueBytes+1,
		),
	}

	for index, value := range values {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			_, err := client.Get(
				context.Background(),
				testAPIPath,
				value,
			)

			if !errors.Is(
				err,
				ErrInvalidHTTPSRequest,
			) {
				t.Fatal("invalid authorization accepted")
			}
		})
	}
}

func TestHTTPSClientCanceledBeforeDial(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	client.dialTCP = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		t.Fatal("canceled request initiated a connection")
		return nil, nil
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	_, err = client.Get(
		ctx,
		testAPIPath,
		testAuthorization,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("request cancellation was not respected")
	}
}

func TestHTTPSClientHandshakeCancellation(
	t *testing.T,
) {
	client, err := NewHTTPSClient(
		testHTTPSConfig(),
		testHTTPSPolicy(t),
		NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	client.dialTCP = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		return local, nil
	}

	if err := remote.SetDeadline(
		time.Now().Add(5 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	observed := make(chan error, 1)

	go func() {
		var buffer [1]byte

		// Observe the beginning of the TLS
		// handshake before canceling.
		_, err := remote.Read(buffer[:])

		cancel()

		observed <- err
	}()

	result, err := client.Get(
		ctx,
		testAPIPath,
		testAuthorization,
	)

	if readErr := <-observed; readErr != nil {
		t.Fatal(readErr)
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf(
			"incorrect cancellation result: %v",
			err,
		)
	}

	if result.Body != nil ||
		result.StatusCode != 0 {
		t.Fatal("canceled handshake returned a response")
	}

	assertHTTPSConnectionClosed(
		t,
		remote,
	)
}

func assertHTTPSConnectionClosed(
	t *testing.T,
	remote net.Conn,
) {
	t.Helper()

	err := remote.SetReadDeadline(
		time.Now().Add(time.Second),
	)

	if err != nil &&
		!errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}

	// A partially transmitted TLS record may
	// have bytes remaining before closure.
	_, err = io.Copy(
		io.Discard,
		remote,
	)

	if err != nil {
		t.Fatal("connection was not released")
	}
}

func TestHTTPSClientResponseBodyDeadline(
	t *testing.T,
) {
	certificate, trust :=
		newTestHTTPSCertificate(
			t,
			false,
		)

	cfg := testHTTPSConfig()

	cfg.Timeout = MinTimeout

	client, err := NewHTTPSClient(
		cfg,
		testHTTPSPolicy(t),
		trust,
	)

	if err != nil {
		t.Fatal(err)
	}

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	client.dialTCP = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		return local, nil
	}

	if err := remote.SetDeadline(
		time.Now().Add(5 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	serverResult := make(chan error, 1)

	go func() {
		defer remote.Close()

		server := tls.Server(
			remote,
			&tls.Config{
				MinVersion: tls.VersionTLS12,

				Certificates: []tls.Certificate{
					certificate,
				},

				NextProtos: []string{
					"http/1.1",
				},
			},
		)

		if err := server.Handshake(); err != nil {
			serverResult <- err
			return
		}

		_, err := http.ReadRequest(
			bufio.NewReader(server),
		)

		if err != nil {
			serverResult <- err
			return
		}

		// Send a valid response header and only
		// part of the declared response body.
		_, err = io.WriteString(
			server,
			"HTTP/1.1 200 OK\r\n"+
				"Content-Type: application/json\r\n"+
				"Content-Length: 100\r\n\r\n"+
				"{",
		)

		if err != nil {
			serverResult <- err
			return
		}

		// Wait for the client's deadline
		// to release the connection.
		var buffer [1]byte

		_, err = server.Read(buffer[:])

		serverResult <- err
	}()

	result, err := client.Get(
		context.Background(),
		testAPIPath,
		testAuthorization,
	)

	if !errors.Is(
		err,
		context.DeadlineExceeded,
	) {
		t.Fatalf(
			"response deadline was not enforced: %v",
			err,
		)
	}

	if result.Body != nil ||
		result.StatusCode != 0 {
		t.Fatal("timed-out response returned partial data")
	}

	closeErr := <-serverResult

	if closeErr == nil {
		t.Fatal("response connection remained active")
	}

	var networkError net.Error

	if errors.As(
		closeErr,
		&networkError,
	) && networkError.Timeout() {
		t.Fatal("response connection cleanup timed out")
	}
}

func TestHTTPSExchangeTransportRejectsAlternateConnections(
	t *testing.T,
) {
	target := netip.MustParseAddrPort(
		"192.168.1.20:8006",
	)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	// No handshake or network exchange is
	// needed to validate connection ownership.
	secure := tls.Client(
		local,
		&tls.Config{
			ServerName: "pve01.home.arpa",
			MinVersion: tls.VersionTLS12,
		},
	)

	transport := newHTTPSExchangeTransport(
		target,
		secure,
	)

	defer transport.CloseIdleConnections()

	ctx := context.Background()

	for _, destination := range []string{
		"192.168.1.21:8006",
		"192.168.1.20:443",
		"pve01.home.arpa:8006",
		"127.0.0.1:8006",
		"8.8.8.8:443",
	} {
		conn, err :=
			transport.DialTLSContext(
				ctx,
				"tcp",
				destination,
			)

		if conn != nil ||
			!errors.Is(
				err,
				outbound.ErrDestinationDenied,
			) {
			t.Fatal(
				"alternate HTTPS destination accepted",
			)
		}
	}

	conn, err := transport.DialContext(
		ctx,
		"tcp",
		target.String(),
	)

	if conn != nil ||
		!errors.Is(
			err,
			outbound.ErrDestinationDenied,
		) {
		t.Fatal("plaintext HTTP connection accepted")
	}

	conn, err = transport.DialTLSContext(
		ctx,
		"tcp",
		target.String(),
	)

	if err != nil || conn != secure {
		t.Fatal("verified connection was not transferred")
	}

	conn, err = transport.DialTLSContext(
		ctx,
		"tcp",
		target.String(),
	)

	if conn != nil ||
		!errors.Is(
			err,
			outbound.ErrDialInternalFailure,
		) {
		t.Fatal("connection was transferred more than once")
	}
}

func TestNormalizeHTTPSIOError(t *testing.T) {
	tests := []struct {
		name string
		raw  error
		want error
	}{
		{
			"nil",
			nil,
			nil,
		},
		{
			"cancellation",
			context.Canceled,
			context.Canceled,
		},
		{
			"timeout",
			context.DeadlineExceeded,
			context.DeadlineExceeded,
		},
		{
			"policy denied",
			outbound.ErrDestinationDenied,
			outbound.ErrDestinationDenied,
		},
		{
			"interface unavailable",
			outbound.ErrInterfaceStateUnavailable,
			outbound.ErrInterfaceStateUnavailable,
		},
		{
			"connection refused",
			outbound.ErrDialRefused,
			outbound.ErrDialRefused,
		},
		{
			"network failure",
			outbound.ErrDialNetworkFailure,
			outbound.ErrDialNetworkFailure,
		},
		{
			"TLS verification",

			&tls.CertificateVerificationError{
				Err: errors.New(
					"synthetic-sensitive-certificate-data",
				),
			},

			ErrTLSVerificationFailed,
		},
		{
			"system trust unavailable",

			&tls.CertificateVerificationError{
				Err: x509.SystemRootsError{
					Err: errors.New(
						"synthetic-sensitive-trust-data",
					),
				},
			},

			ErrCertificateTrustUnavailable,
		},
		{
			"truncated response",
			io.ErrUnexpectedEOF,
			outbound.ErrDialNetworkFailure,
		},
		{
			"unexpected failure",

			errors.New(
				"synthetic-sensitive-diagnostic",
			),

			outbound.ErrDialInternalFailure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeHTTPSIOError(
				tt.raw,
			)

			if got != tt.want {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					got,
				)
			}

			if got != nil &&
				strings.Contains(
					got.Error(),
					"synthetic-sensitive",
				) {
				t.Fatal("raw diagnostic was exposed")
			}
		})
	}
}
