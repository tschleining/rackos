package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// MaxDialTimeout bounds individual outbound
// TCP connection attempts independently of
// the caller's overall execution deadline.
const MaxDialTimeout = 10 * time.Second

var (
	ErrInvalidDialTarget = errors.New(
		"invalid outbound connection target",
	)

	ErrDialRefused = errors.New(
		"outbound connection refused",
	)

	ErrDialNetworkFailure = errors.New(
		"outbound network failure",
	)

	ErrDialInternalFailure = errors.New(
		"internal outbound connection failure",
	)
)

type dialContextFunc func(
	context.Context,
	string,
	string,
) (net.Conn, error)

// ProtectedDialer centralizes outbound TCP destination
// authorization for appliance-native outbound.
//
// Its production constructor uses the operating
// system's current interface information and Go's
// standard network dialer.
//
// Alternative implementations are restricted to
// internal package testing.
type ProtectedDialer struct {
	policy         DestinationPolicy
	loadInterfaces func() ([]netip.Prefix, error)
	dial           dialContextFunc
}

func NewProtectedDialer(
	policy DestinationPolicy,
) ProtectedDialer {
	networkDialer := &net.Dialer{
		KeepAlive: -1,
	}

	return ProtectedDialer{
		policy:         policy,
		loadInterfaces: systemInterfacePrefixes,
		dial:           networkDialer.DialContext,
	}
}

// DialTCP establishes a direct connection to an
// authorized IPv4 address and port.
//
// The caller supplies its execution context. An
// additional timeout bounds the connection attempt
// even if the caller omitted a deadline.
//
// The caller owns the returned connection and must
// close it.
func (d ProtectedDialer) DialTCP(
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
		MaxDialTimeout,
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

		return nil, NormalizeDialError(err)
	}

	if conn == nil {
		return nil, ErrDialInternalFailure
	}

	return conn, nil
}

// NormalizeDialError converts operating system and
// network errors into bounded diagnostic categories.
//
// Unexpected failures are classified as internal
// failures rather than assumed target failures.
//
// Raw network error strings are never returned.
func NormalizeDialError(err error) error {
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

// DialTCPWithDependencies performs protected
// connection establishment using trusted
// internal dependencies.
//
// This compatibility seam preserves existing
// monitoring dependency injection and controlled
// network regression tests.
//
// Production callers must use current operating
// system interface information and a trusted
// direct network dialer.
//
// Neither dependency may originate from external
// platform responses or administrator-controlled
// configuration.
//
// New production connector implementations should
// ordinarily use NewProtectedDialer instead.
func DialTCPWithDependencies(
	ctx context.Context,
	policy DestinationPolicy,
	target netip.AddrPort,
	loadInterfaces func() ([]netip.Prefix, error),
	dial func(
		context.Context,
		string,
		string,
	) (net.Conn, error),
) (net.Conn, error) {
	protected := ProtectedDialer{
		policy:         policy,
		loadInterfaces: loadInterfaces,
		dial:           dial,
	}

	return protected.DialTCP(
		ctx,
		target,
	)
}
