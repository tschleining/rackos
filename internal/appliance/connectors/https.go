package connectors

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const (
	MaxHTTPSResponseHeaderBytes = 16 * 1024
	MaxHTTPSResponseBodyBytes   = 8 * 1024 * 1024

	MaxHTTPSRequestPathBytes   = 1024
	MaxAuthorizationValueBytes = 4096
)

var (
	ErrHTTPSClientUnavailable = errors.New(
		"connector HTTPS client unavailable",
	)

	ErrInvalidHTTPSRequest = errors.New(
		"invalid connector HTTPS request",
	)

	ErrTLSVerificationFailed = errors.New(
		"connector TLS certificate verification failed",
	)

	ErrInvalidHTTPSResponse = errors.New(
		"invalid connector HTTPS response",
	)

	ErrHTTPSResponseTooLarge = errors.New(
		"connector HTTPS response exceeds size limit",
	)
)

// HTTPSResponse contains the bounded response
// from a single external platform request.
//
// Non-successful HTTP responses contain only
// their status code.
//
// Raw response headers and unsuccessful
// response bodies are not exposed.
type HTTPSResponse struct {
	StatusCode int
	Body       []byte
}

// HTTPSClient performs protected, read-only
// HTTPS requests against a fixed connector
// destination.
//
// The client does not retain credentials.
//
// Platform-specific implementations must
// restrict requests to explicitly approved
// API endpoint paths.
//
// The zero value is unavailable.
type HTTPSClient struct {
	target     netip.AddrPort
	serverName string
	timeout    time.Duration
	roots      *x509.CertPool

	// Private dependency seam for controlled
	// network regression tests.
	dialTCP func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error)
}

// NewHTTPSClient binds a protected HTTPS
// client to one enabled connector configuration.
//
// Successful construction does not establish
// destination authorization or initiate network
// connections.
func NewHTTPSClient(
	cfg ConnectorConfig,
	policy outbound.DestinationPolicy,
	trust CertificateTrust,
) (*HTTPSClient, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	if !cfg.Enabled {
		return nil, ErrHTTPSClientUnavailable
	}

	roots, err := trust.tlsRoots()

	if err != nil {
		return nil, err
	}

	serverName := cfg.Address.String()

	if cfg.ServerName != "" {
		serverName = cfg.ServerName
	}

	dialer := outbound.NewProtectedDialer(
		policy,
	)

	return &HTTPSClient{
		target: netip.AddrPortFrom(
			cfg.Address,
			cfg.Port,
		),

		serverName: serverName,
		timeout:    cfg.Timeout,
		roots:      roots,

		dialTCP: dialer.DialTCP,
	}, nil
}

// Get performs one protected HTTPS GET request.
//
// The authorization value is supplied by a trusted
// platform-specific client and is never retained
// by the HTTPS client.
//
// The caller must provide an overall collection
// deadline when multiple requests participate
// in the same collection.
//
// Get never follows redirects or initiates a
// second connection attempt.
func (client *HTTPSClient) Get(
	ctx context.Context,
	path string,
	authorization string,
) (HTTPSResponse, error) {
	if err := ctx.Err(); err != nil {
		return HTTPSResponse{}, err
	}

	if client == nil ||
		client.dialTCP == nil ||
		!client.target.IsValid() ||
		client.target.Port() == 0 {
		return HTTPSResponse{},
			ErrHTTPSClientUnavailable
	}

	if !validHTTPSRequestPath(path) ||
		!validAuthorizationValue(authorization) {
		return HTTPSResponse{},
			ErrInvalidHTTPSRequest
	}

	requestCtx, cancel := context.WithTimeout(
		ctx,
		client.timeout,
	)

	defer cancel()

	requestURL := url.URL{
		Scheme: "https",
		Host:   client.target.String(),
		Path:   path,
	}

	request, err := http.NewRequestWithContext(
		requestCtx,
		http.MethodGet,
		requestURL.String(),
		nil,
	)

	if err != nil {
		return HTTPSResponse{},
			ErrInvalidHTTPSRequest
	}

	request.Host = net.JoinHostPort(
		client.serverName,
		strconv.Itoa(
			int(client.target.Port()),
		),
	)

	request.Header.Set("User-Agent", "RackOS")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Accept-Encoding", "identity")

	request.Close = true

	// Complete protected TCP connection
	// establishment outside the HTTP transport.
	raw, err := client.dialTCP(
		requestCtx,
		client.target,
	)

	if err != nil {
		if contextErr := requestCtx.Err(); contextErr != nil {
			return HTTPSResponse{}, contextErr
		}

		return HTTPSResponse{},
			normalizeHTTPSIOError(err)
	}

	if raw == nil {
		return HTTPSResponse{},
			outbound.ErrDialInternalFailure
	}

	defer raw.Close()

	// Cancellation must release the underlying
	// connection during TLS and HTTP operations.
	stopClose := context.AfterFunc(
		requestCtx,
		func() {
			_ = raw.Close()
		},
	)

	defer stopClose()

	if err := requestCtx.Err(); err != nil {
		return HTTPSResponse{}, err
	}

	deadline, ok := requestCtx.Deadline()

	if !ok {
		return HTTPSResponse{},
			outbound.ErrDialInternalFailure
	}

	if err := raw.SetDeadline(deadline); err != nil {
		if contextErr := requestCtx.Err(); contextErr != nil {
			return HTTPSResponse{}, contextErr
		}

		return HTTPSResponse{},
			outbound.ErrDialInternalFailure
	}

	// Certificate verification is mandatory.
	//
	// The TLS verification identity does not
	// change the authorized network destination.
	secure := tls.Client(
		raw,
		&tls.Config{
			MinVersion: tls.VersionTLS12,

			ServerName: client.serverName,

			RootCAs: client.roots,

			NextProtos: []string{
				"http/1.1",
			},
		},
	)

	err = secure.HandshakeContext(
		requestCtx,
	)

	if contextErr := requestCtx.Err(); contextErr != nil {
		return HTTPSResponse{}, contextErr
	}

	if err != nil {
		return HTTPSResponse{},
			normalizeHTTPSIOError(err)
	}

	protocol :=
		secure.ConnectionState().NegotiatedProtocol

	if protocol != "" &&
		protocol != "http/1.1" {
		return HTTPSResponse{},
			ErrInvalidHTTPSResponse
	}

	// Attach credentials only after successful
	// certificate and server identity verification.
	request.Header.Set(
		"Authorization",
		authorization,
	)

	transport := newHTTPSExchangeTransport(
		client.target,
		secure,
	)

	defer func() {
		_ = raw.Close()
		transport.CloseIdleConnections()
	}()

	// RoundTrip performs a single exchange.
	// It does not follow HTTP redirects.
	response, err := transport.RoundTrip(
		request,
	)

	if err != nil {
		if contextErr := requestCtx.Err(); contextErr != nil {
			return HTTPSResponse{}, contextErr
		}

		return HTTPSResponse{},
			normalizeHTTPSIOError(err)
	}

	if response == nil ||
		response.Body == nil {
		return HTTPSResponse{},
			ErrInvalidHTTPSResponse
	}

	// Close the socket before response body
	// cleanup to prevent unbounded draining.
	defer func() {
		_ = raw.Close()
		_ = response.Body.Close()
	}()

	if err := requestCtx.Err(); err != nil {
		return HTTPSResponse{}, err
	}

	status := response.StatusCode

	if status < 100 || status > 599 {
		return HTTPSResponse{},
			ErrInvalidHTTPSResponse
	}

	// Do not consume external diagnostic bodies,
	// redirect targets, or authentication errors.
	if status < 200 || status > 299 {
		return HTTPSResponse{
			StatusCode: status,
		}, nil
	}

	if !validHTTPSResponseEncoding(response) {
		return HTTPSResponse{},
			ErrInvalidHTTPSResponse
	}

	mediaType, _, err := mime.ParseMediaType(
		response.Header.Get("Content-Type"),
	)

	if err != nil ||
		mediaType != "application/json" {
		return HTTPSResponse{},
			ErrInvalidHTTPSResponse
	}

	if response.ContentLength >
		MaxHTTPSResponseBodyBytes {
		return HTTPSResponse{},
			ErrHTTPSResponseTooLarge
	}

	// Enforce the actual body size independently
	// of the declared Content-Length.
	body, err := io.ReadAll(
		io.LimitReader(
			response.Body,
			MaxHTTPSResponseBodyBytes+1,
		),
	)

	if contextErr := requestCtx.Err(); contextErr != nil {
		return HTTPSResponse{}, contextErr
	}

	if err != nil {
		return HTTPSResponse{},
			normalizeHTTPSIOError(err)
	}

	if len(body) > MaxHTTPSResponseBodyBytes {
		return HTTPSResponse{},
			ErrHTTPSResponseTooLarge
	}

	return HTTPSResponse{
		StatusCode: status,
		Body:       body,
	}, nil
}

// validHTTPSRequestPath accepts a restricted
// subset of origin-relative API paths.
//
// Query strings, URL fragments, encoded path
// components, and path traversal are prohibited.
//
// Platform-specific endpoint authorization
// remains the responsibility of the caller.
func validHTTPSRequestPath(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxHTTPSRequestPathBytes ||
		value[0] != '/' ||
		strings.Contains(value, "//") {
		return false
	}

	for _, character := range value {
		switch {
		case character >= 'a' && character <= 'z':
		case character >= 'A' && character <= 'Z':
		case character >= '0' && character <= '9':
		case character == '/':
		case character == '-':
		case character == '_':
		case character == '.':
		case character == '~':
		default:
			return false
		}
	}

	for _, segment := range strings.Split(
		value,
		"/",
	) {
		if segment == "." ||
			segment == ".." {
			return false
		}
	}

	return true
}

// validAuthorizationValue rejects malformed or
// excessively large authorization header values.
//
// Platform-specific credential syntax is validated
// independently by the platform implementation.
func validAuthorizationValue(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxAuthorizationValueBytes ||
		strings.TrimSpace(value) != value {
		return false
	}

	for index := 0; index < len(value); index++ {
		if value[index] < 0x20 ||
			value[index] > 0x7e {
			return false
		}
	}

	return true
}

func validHTTPSResponseEncoding(
	response *http.Response,
) bool {
	values := response.Header.Values(
		"Content-Encoding",
	)

	if len(values) == 0 {
		return true
	}

	return len(values) == 1 &&
		strings.EqualFold(
			strings.TrimSpace(values[0]),
			"identity",
		)
}

// newHTTPSExchangeTransport transfers one
// already-authorized and verified TLS connection
// to a single HTTP exchange.
//
// The transport cannot establish any additional
// network connections.
func newHTTPSExchangeTransport(
	target netip.AddrPort,
	conn *tls.Conn,
) *http.Transport {
	var claimed atomic.Bool

	denied := func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		return nil, outbound.ErrDestinationDenied
	}

	claim := func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if network != "tcp" &&
			network != "tcp4" {
			return nil, outbound.ErrDestinationDenied
		}

		if address != target.String() {
			return nil, outbound.ErrDestinationDenied
		}

		if conn == nil {
			return nil,
				outbound.ErrDialInternalFailure
		}

		if !claimed.CompareAndSwap(false, true) {
			return nil,
				outbound.ErrDialInternalFailure
		}

		return conn, nil
	}

	return &http.Transport{
		Proxy: nil,

		DisableKeepAlives:  true,
		DisableCompression: true,

		MaxConnsPerHost: 1,

		MaxResponseHeaderBytes: MaxHTTPSResponseHeaderBytes,

		ForceAttemptHTTP2: false,

		TLSNextProto: make(
			map[string]func(
				string,
				*tls.Conn,
			) http.RoundTripper,
		),

		DialContext:    denied,
		DialTLSContext: claim,
	}
}

// normalizeHTTPSIOError preserves bounded network
// and certificate error classifications.
//
// Raw upstream or operating system diagnostics
// are never returned.
func normalizeHTTPSIOError(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled

	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded

	case errors.Is(err, outbound.ErrDestinationDenied):
		return outbound.ErrDestinationDenied

	case errors.Is(err, outbound.ErrInvalidDialTarget):
		return outbound.ErrInvalidDialTarget

	case errors.Is(err, outbound.ErrInterfaceStateUnavailable):
		return outbound.ErrInterfaceStateUnavailable

	case errors.Is(err, outbound.ErrDialRefused):
		return outbound.ErrDialRefused

	case errors.Is(err, outbound.ErrDialNetworkFailure):
		return outbound.ErrDialNetworkFailure

	case errors.Is(err, outbound.ErrDialInternalFailure):
		return outbound.ErrDialInternalFailure
	}

	var rootsError x509.SystemRootsError

	if errors.As(err, &rootsError) {
		return ErrCertificateTrustUnavailable
	}

	var verificationError *tls.CertificateVerificationError

	if errors.As(err, &verificationError) {
		return ErrTLSVerificationFailed
	}

	switch {
	case errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.EPIPE):

		return outbound.ErrDialNetworkFailure

	default:
		return outbound.NormalizeDialError(err)
	}
}
