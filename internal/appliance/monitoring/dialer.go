package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
)

var (
	ErrInvalidDialTarget = errors.New(
		"invalid monitoring connection target",
	)

	ErrDialRefused = errors.New(
		"monitoring connection refused",
	)

	ErrDialNetworkFailure = errors.New(
		"monitoring network failure",
	)

	ErrDialInternalFailure = errors.New(
		"internal monitoring connection failure",
	)
)

type dialContextFunc func(
	context.Context,
	string,
	string,
) (net.Conn, error)

// protectedDialer centralizes outbound TCP destination
// authorization for appliance-native monitoring.
//
// Its production constructor uses the operating
// system's current interface information and Go's
// standard network dialer.
//
// Alternative implementations are restricted to
// internal package testing.
type protectedDialer struct {
	policy         DestinationPolicy
	loadInterfaces func() ([]netip.Prefix, error)
	dial           dialContextFunc
}

func newProtectedDialer(
	policy DestinationPolicy,
) protectedDialer {
	networkDialer := &net.Dialer{
		KeepAlive: -1,
	}

	return protectedDialer{
		policy:         policy,
		loadInterfaces: systemInterfacePrefixes,
		dial:           networkDialer.DialContext,
	}
}

// dialTCP establishes a direct connection to an
// authorized IPv4 address and port.
//
// The caller supplies its execution context. An
// additional timeout bounds the connection attempt
// even if the caller omitted a deadline.
//
// The caller owns the returned connection and must
// close it.
func (d protectedDialer) dialTCP(
	ctx context.Context,
	target netip.AddrPort,
) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if target.Port() == 0 {
		return nil, ErrInvalidDialTarget
	}

	dialCtx, cancel := context.WithTimeout(
		ctx,
		MaxTimeout,
	)

	defer cancel()

	// Refresh destination authorization immediately
	// before handing the target to the network dialer.
	err := d.policy.authorize(
		target.Addr(),
		d.loadInterfaces,
	)

	if contextErr := dialCtx.Err(); contextErr != nil {
		if errors.Is(contextErr, context.Canceled) {
			return nil, context.Canceled
		}

		return nil, ErrDialInternalFailure
	}

	if err != nil {
		return nil, err
	}

	if d.dial == nil {
		return nil, ErrDialInternalFailure
	}

	// A canonical IP literal and explicit tcp4 network
	// prevent hostname resolution and IPv6 fallback.
	conn, err := d.dial(
		dialCtx,
		"tcp4",
		target.String(),
	)

	// Cancellation may occur immediately after the
	// underlying connection attempt succeeds.
	if contextErr := dialCtx.Err(); contextErr != nil {
		if conn != nil {
			_ = conn.Close()
		}

		return nil, contextErr
	}

	if err != nil {
		if conn != nil {
			_ = conn.Close()
		}

		return nil, normalizeDialError(err)
	}

	if conn == nil {
		return nil, ErrDialInternalFailure
	}

	return conn, nil
}

// normalizeDialError converts operating system and
// network errors into bounded diagnostic categories.
//
// Unexpected failures are classified as internal
// failures rather than assumed target failures.
//
// Raw network error strings are never returned.
func normalizeDialError(err error) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(err, context.Canceled):
		return context.Canceled

	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded

	case errors.Is(err, syscall.ECONNREFUSED):
		return ErrDialRefused

	case errors.Is(err, syscall.ETIMEDOUT):
		return context.DeadlineExceeded

	case errors.Is(err, syscall.EAGAIN),
		errors.Is(err, syscall.ENOBUFS),
		errors.Is(err, syscall.ENOMEM),
		errors.Is(err, syscall.EMFILE),
		errors.Is(err, syscall.ENFILE),
		errors.Is(err, syscall.EADDRNOTAVAIL):

		return ErrDialInternalFailure

	case errors.Is(err, syscall.ENETUNREACH),
		errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETDOWN),
		errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.ECONNABORTED):

		return ErrDialNetworkFailure
	}

	var networkError net.Error

	if errors.As(err, &networkError) &&
		networkError.Timeout() {
		return context.DeadlineExceeded
	}

	return ErrDialInternalFailure
}
