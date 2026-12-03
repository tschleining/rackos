package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/tschleining/rackos/internal/appliance/outbound"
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

// protectedDialer preserves the existing
// native monitoring connection interface.
//
// Connection authorization, deadline handling,
// socket ownership, and cancellation cleanup
// are implemented by the shared outbound
// package.
//
// Monitoring retains its established policy
// and error classification contracts.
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

// dialTCP establishes a protected outbound
// connection through the shared implementation.
//
// Existing monitoring dependency seams remain
// available for controlled regression testing.
func (d protectedDialer) dialTCP(
	ctx context.Context,
	target netip.AddrPort,
) (net.Conn, error) {
	conn, err := outbound.DialTCPWithDependencies(
		ctx,
		d.policy.shared,
		target,
		d.loadInterfaces,
		d.dial,
	)

	if err != nil {
		return nil, normalizeSharedDialError(err)
	}

	return conn, nil
}

// normalizeDialError preserves monitoring's
// existing network error classification
// behavior for TCP, HTTP, and HTTPS execution.
func normalizeDialError(err error) error {
	return normalizeSharedDialError(
		outbound.NormalizeDialError(err),
	)
}

// normalizeSharedDialError translates shared
// outbound errors into established monitoring
// diagnostic categories.
//
// Raw network diagnostics must not escape
// through this compatibility boundary.
func normalizeSharedDialError(
	err error,
) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(err, context.Canceled):
		return context.Canceled

	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded

	case errors.Is(
		err,
		outbound.ErrInvalidDialTarget,
	):
		return ErrInvalidDialTarget

	case errors.Is(
		err,
		outbound.ErrDestinationDenied,
	):
		return ErrDestinationDenied

	case errors.Is(
		err,
		outbound.ErrInterfaceStateUnavailable,
	):
		return ErrInterfaceStateUnavailable

	case errors.Is(
		err,
		outbound.ErrDialRefused,
	):
		return ErrDialRefused

	case errors.Is(
		err,
		outbound.ErrDialNetworkFailure,
	):
		return ErrDialNetworkFailure

	case errors.Is(
		err,
		outbound.ErrDialInternalFailure,
	):
		return ErrDialInternalFailure

	default:
		return ErrDialInternalFailure
	}
}
