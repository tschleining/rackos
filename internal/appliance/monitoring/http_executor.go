package monitoring

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync/atomic"
	"syscall"
)

const MaxHTTPResponseHeaderBytes = 16 * 1024

// executeHTTP performs a single HTTP or HTTPS exchange.
//
// Destination authorization and connection establishment
// finish before the HTTP transport is invoked.
//
// The executor owns the underlying connection throughout
// the complete execution lifecycle.
func (e *NetworkExecutor) executeHTTP(
	ctx context.Context,
	cfg CheckConfig,
) (executionOutcome, error) {
	target := netip.AddrPortFrom(
		cfg.Address,
		cfg.Port,
	)

	secure := cfg.Type == TypeHTTPS
	scheme := "http"

	if secure {
		scheme = "https"
	}

	requestURL := url.URL{
		Scheme: scheme,
		Host:   target.String(),
		Path:   cfg.Path,
	}

	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	request, err := http.NewRequestWithContext(
		requestCtx,
		http.MethodGet,
		requestURL.String(),
		nil,
	)

	if err != nil {
		return executionOutcome{}, ErrInvalidExecutionCheck
	}

	request.Header.Set("User-Agent", "RackOS")
	request.Close = true

	// Perform authorization and connection establishment
	// synchronously, outside the HTTP transport.
	raw, err := e.dialer.dialTCP(
		requestCtx,
		target,
	)

	if err != nil {
		return classifyHTTPError(err)
	}

	defer raw.Close()

	// Cancellation releases the underlying socket,
	// including during TLS handshake and HTTP I/O.
	stopClose := context.AfterFunc(
		requestCtx,
		func() {
			_ = raw.Close()
		},
	)

	defer stopClose()

	if err := requestCtx.Err(); err != nil {
		return classifyHTTPError(err)
	}

	// The deadline covers the remaining protocol
	// operations, not only connection establishment.
	if deadline, ok := requestCtx.Deadline(); ok {
		if err := raw.SetDeadline(deadline); err != nil {
			if contextErr := requestCtx.Err(); contextErr != nil {
				return classifyHTTPError(contextErr)
			}

			return classifyHTTPError(ErrDialInternalFailure)
		}
	}

	var conn net.Conn = raw

	if secure {
		serverName := cfg.Address.String()

		if cfg.ServerName != "" {
			serverName = cfg.ServerName
		}

		conn, err = e.establishHTTPS(
			requestCtx,
			raw,
			serverName,
		)

		if err != nil {
			return classifyHTTPError(err)
		}

		request.Host = net.JoinHostPort(
			serverName,
			strconv.Itoa(int(cfg.Port)),
		)
	}

	if err := requestCtx.Err(); err != nil {
		return classifyHTTPError(err)
	}

	transport := newHTTPTransport(
		target,
		conn,
		secure,
	)

	defer func() {
		_ = raw.Close()
		transport.CloseIdleConnections()
	}()

	// RoundTrip evaluates the original response
	// without following redirects.
	response, err := transport.RoundTrip(request)

	if err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return classifyHTTPError(contextErr)
		}

		return classifyHTTPError(err)
	}

	status := response.StatusCode
	contextErr := ctx.Err()

	// Response headers establish the HTTP result.
	// Close the underlying socket before body cleanup.
	// An unresponsive body or upgraded protocol must
	// not prolong the execution.
	cancel()
	_ = raw.Close()
	_ = response.Body.Close()

	if contextErr != nil {
		return classifyHTTPError(contextErr)
	}

	if status < 100 || status > 599 {
		return executionOutcome{
			classification: ResultNetworkFailure,
		}, nil
	}

	classification := ResultHTTPStatusFailure

	if status >= 200 && status <= 299 {
		classification = ResultSuccess
	}

	return executionOutcome{
		classification: classification,
		httpStatus:     status,
	}, nil
}

// newHTTPTransport creates a single-exchange transport.
//
// It cannot initiate network connections. Its dial
// callbacks can only return the connection previously
// established by the executor.
func newHTTPTransport(
	target netip.AddrPort,
	conn net.Conn,
	secure bool,
) *http.Transport {
	var claimed atomic.Bool

	claim := func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if network != "tcp" && network != "tcp4" {
			return nil, ErrDestinationDenied
		}

		if address != target.String() {
			return nil, ErrDestinationDenied
		}

		if conn == nil {
			return nil, ErrDialInternalFailure
		}

		if !claimed.CompareAndSwap(false, true) {
			return nil, ErrDialInternalFailure
		}

		return conn, nil
	}

	denied := func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		return nil, ErrDestinationDenied
	}

	transport := &http.Transport{
		Proxy: nil,

		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxConnsPerHost:        1,
		MaxResponseHeaderBytes: MaxHTTPResponseHeaderBytes,

		ForceAttemptHTTP2: false,

		TLSNextProto: make(
			map[string]func(
				string,
				*tls.Conn,
			) http.RoundTripper,
		),

		DialContext:    denied,
		DialTLSContext: denied,
	}

	if secure {
		transport.DialTLSContext = claim
	} else {
		transport.DialContext = claim
	}

	return transport
}

// classifyHTTPError preserves protected connection
// and certificate verification classifications.
func classifyHTTPError(
	err error,
) (executionOutcome, error) {
	switch {
	case errors.Is(err, ErrTLSVerificationFailed):
		return executionOutcome{
			classification: ResultTLSVerificationFailure,
		}, nil

	case errors.Is(err, ErrDestinationDenied),
		errors.Is(err, ErrDialRefused),
		errors.Is(err, ErrDialNetworkFailure),
		errors.Is(err, ErrDialInternalFailure),
		errors.Is(err, ErrInterfaceStateUnavailable),
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):

		return classifyConnectionOutcome(err)

	case errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.EPIPE):

		return executionOutcome{
			classification: ResultNetworkFailure,
		}, nil

	default:
		return classifyConnectionOutcome(
			normalizeDialError(err),
		)
	}
}
