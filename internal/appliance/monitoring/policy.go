package monitoring

import (
	"errors"
	"net/netip"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const MaxAllowedNetworks = outbound.MaxAllowedNetworks

var (
	ErrInvalidNetworkPolicy = errors.New(
		"invalid monitoring network policy",
	)

	ErrDestinationDenied = errors.New(
		"monitoring destination denied",
	)

	ErrInterfaceStateUnavailable = errors.New(
		"monitoring interface state unavailable",
	)
)

// DestinationPolicy defines permitted monitoring
// destination networks.
//
// The shared outbound implementation owns network
// validation and destination authorization.
//
// Monitoring retains its existing public contract
// and error classifications.
//
// The zero value denies all destinations.
type DestinationPolicy struct {
	shared outbound.DestinationPolicy
}

// NewDestinationPolicy validates and copies the
// permitted monitoring network configuration.
//
// Monitoring authorization remains independent
// of connector authorization.
func NewDestinationPolicy(
	values []string,
) (DestinationPolicy, error) {
	policy, err := outbound.NewDestinationPolicy(
		values,
	)

	if err != nil {
		return DestinationPolicy{},
			ErrInvalidNetworkPolicy
	}

	return DestinationPolicy{
		shared: policy,
	}, nil
}

// Authorize verifies destination authorization
// using current operating system interfaces.
func (p DestinationPolicy) Authorize(
	address netip.Addr,
) error {
	return normalizePolicyError(
		p.shared.Authorize(address),
	)
}

// authorize preserves the existing internal
// monitoring interface loader seam.
func (p DestinationPolicy) authorize(
	address netip.Addr,
	loadInterfaces func() ([]netip.Prefix, error),
) error {
	return normalizePolicyError(
		p.shared.AuthorizeWithInterfaces(
			address,
			loadInterfaces,
		),
	)
}

// systemInterfacePrefixes preserves the existing
// protected monitoring dialer dependency.
func systemInterfacePrefixes() (
	[]netip.Prefix,
	error,
) {
	prefixes, err :=
		outbound.SystemInterfacePrefixes()

	if err != nil {
		return nil, normalizePolicyError(err)
	}

	return prefixes, nil
}

// normalizePolicyError preserves monitoring's
// established diagnostic categories.
//
// Shared implementation errors must not change
// existing monitoring error contracts.
func normalizePolicyError(err error) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(
		err,
		outbound.ErrInvalidNetworkPolicy,
	):
		return ErrInvalidNetworkPolicy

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

	default:
		return ErrInterfaceStateUnavailable
	}
}
