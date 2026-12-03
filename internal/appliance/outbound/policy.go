package outbound

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
)

const MaxAllowedNetworks = 64

var (
	ErrInvalidNetworkPolicy = errors.New(
		"invalid outbound network policy",
	)

	ErrDestinationDenied = errors.New(
		"outbound destination denied",
	)

	ErrInterfaceStateUnavailable = errors.New(
		"outbound interface state unavailable",
	)
)

var privateNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

// DestinationPolicy defines permitted outbound
// destination networks.
//
// The zero value denies every destination.
//
// Its network configuration is immutable after
// construction.
type DestinationPolicy struct {
	networks []netip.Prefix
}

// NewDestinationPolicy validates and copies the
// permitted network configuration.
//
// Empty configurations are valid but deny all
// outbound outbound connections.
func NewDestinationPolicy(
	values []string,
) (DestinationPolicy, error) {
	if len(values) > MaxAllowedNetworks {
		return DestinationPolicy{}, ErrInvalidNetworkPolicy
	}

	networks := make(
		[]netip.Prefix,
		0,
		len(values),
	)

	for _, value := range values {
		prefix, err := netip.ParsePrefix(value)

		if err != nil ||
			!prefix.Addr().Is4() ||
			prefix != prefix.Masked() ||
			prefix.String() != value ||
			!privateNetwork(prefix) {
			return DestinationPolicy{}, ErrInvalidNetworkPolicy
		}

		for _, existing := range networks {
			if existing.Overlaps(prefix) {
				return DestinationPolicy{}, ErrInvalidNetworkPolicy
			}
		}

		networks = append(networks, prefix)
	}

	return DestinationPolicy{
		networks: networks,
	}, nil
}

func privateNetwork(prefix netip.Prefix) bool {
	for _, allowed := range privateNetworks {
		if prefix.Bits() >= allowed.Bits() &&
			allowed.Contains(prefix.Addr()) {
			return true
		}
	}

	return false
}

// Authorize verifies that the destination satisfies
// the configured network policy and is not owned by
// an appliance network interface.
//
// Local interface information is refreshed on every
// authorization attempt.
//
// Callers must repeat authorization immediately
// before establishing an outbound connection.
func (p DestinationPolicy) Authorize(
	address netip.Addr,
) error {
	return p.authorize(
		address,
		systemInterfacePrefixes,
	)
}

func (p DestinationPolicy) authorize(
	address netip.Addr,
	loadInterfaces func() ([]netip.Prefix, error),
) error {
	if !address.Is4() || !address.IsPrivate() {
		return ErrDestinationDenied
	}

	permitted := false

	for _, prefix := range p.networks {
		if !prefix.Contains(address) {
			continue
		}

		if networkBoundary(prefix, address) {
			return ErrDestinationDenied
		}

		permitted = true
		break
	}

	if !permitted {
		return ErrDestinationDenied
	}

	if loadInterfaces == nil {
		return ErrInterfaceStateUnavailable
	}

	interfaces, err := loadInterfaces()

	if err != nil {
		return ErrInterfaceStateUnavailable
	}

	hasIPv4 := false

	for _, prefix := range interfaces {
		if !prefix.IsValid() ||
			prefix.Addr().Is4In6() {
			return ErrInterfaceStateUnavailable
		}

		if !prefix.Addr().Is4() {
			continue
		}

		hasIPv4 = true

		if prefix.Addr() == address ||
			networkBoundary(prefix, address) {
			return ErrDestinationDenied
		}
	}

	if !hasIPv4 {
		return ErrInterfaceStateUnavailable
	}

	return nil
}

// networkBoundary identifies network and broadcast
// addresses for conventional IPv4 subnets.
//
// /31 point-to-point networks and /32 host routes
// do not have conventional broadcast addresses.
func networkBoundary(
	prefix netip.Prefix,
	address netip.Addr,
) bool {
	if !prefix.IsValid() ||
		!prefix.Addr().Is4() ||
		prefix.Bits() >= 31 ||
		!prefix.Contains(address) {
		return false
	}

	network := prefix.Masked().Addr().As4()
	target := address.As4()

	first := binary.BigEndian.Uint32(network[:])
	current := binary.BigEndian.Uint32(target[:])

	hostMask := ^uint32(0) >> uint(prefix.Bits())
	last := first | hostMask

	return current == first || current == last
}

// systemInterfacePrefixes obtains a fresh snapshot
// of appliance interface addresses and network masks.
//
// Host bits must be preserved so appliance-owned
// addresses can be identified independently of the
// subnet boundaries.
func systemInterfacePrefixes() ([]netip.Prefix, error) {
	addresses, err := net.InterfaceAddrs()

	if err != nil {
		return nil, ErrInterfaceStateUnavailable
	}

	prefixes := make(
		[]netip.Prefix,
		0,
		len(addresses),
	)

	for _, address := range addresses {
		if address == nil {
			return nil, ErrInterfaceStateUnavailable
		}

		prefix, err := netip.ParsePrefix(
			address.String(),
		)

		if err != nil || prefix.Addr().Is4In6() {
			return nil, ErrInterfaceStateUnavailable
		}

		prefixes = append(prefixes, prefix)
	}

	return prefixes, nil
}

/*
AuthorizeWithInterfaces evaluates destination
authorization using a trusted interface loader.

This is an internal dependency seam for existing
protected dialers and controlled regression tests.

Interface information must never originate from
administrator-supplied connector configuration
or external platform responses.

Production callers must use current operating
system interface information.
*/
func (p DestinationPolicy) AuthorizeWithInterfaces(
	address netip.Addr,
	loadInterfaces func() ([]netip.Prefix, error),
) error {
	return p.authorize(
		address,
		loadInterfaces,
	)
}

// SystemInterfacePrefixes retrieves current
// operating system interface addresses.
//
// Host bits are preserved to support appliance
// interface address rejection.
func SystemInterfacePrefixes() (
	[]netip.Prefix,
	error,
) {
	return systemInterfacePrefixes()
}
