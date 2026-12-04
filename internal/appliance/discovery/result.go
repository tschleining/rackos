package discovery

import (
	"net/netip"
)

func parseJobNetwork(
	value string,
) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)

	if err != nil ||
		!prefix.Addr().Is4() ||
		!prefix.Addr().IsPrivate() ||
		prefix.Bits() < MinPrefixBits ||
		prefix != prefix.Masked() ||
		prefix.String() != value {
		return netip.Prefix{}, ErrInvalidNetwork
	}

	return prefix, nil
}

func validateScanResult(
	network string,
	result *ScanResult,
) error {
	prefix, err := parseJobNetwork(
		network,
	)

	if err != nil || result == nil {
		return ErrInvalidScanResult
	}

	if result.Network != prefix ||
		result.StartedAt.IsZero() ||
		result.CompletedAt.IsZero() ||
		result.CompletedAt.Before(
			result.StartedAt,
		) {
		return ErrInvalidScanResult
	}

	expected := enumerateHosts(
		prefix,
	)

	if len(result.Hosts) != len(expected) {
		return ErrInvalidScanResult
	}

	for index, host := range result.Hosts {
		if host.Address != expected[index] ||
			len(host.Ports) == 0 ||
			len(host.Ports) > len(discoveryPorts) {
			return ErrInvalidScanResult
		}

		observed := false
		stopped := false

		for i, probe := range host.Ports {
			if stopped ||
				probe.Port != discoveryPorts[i] {
				return ErrInvalidScanResult
			}

			switch probe.State {
			case ProbeOpen, ProbeRefused:
				observed = true

			case ProbeTimeoutState,
				ProbeNetworkFailure:

			case ProbePolicyDenied,
				ProbeInternalError:
				stopped = true

			default:
				return ErrInvalidScanResult
			}
		}

		if host.Observed != observed {
			return ErrInvalidScanResult
		}

		if !stopped &&
			len(host.Ports) != len(discoveryPorts) {
			return ErrInvalidScanResult
		}
	}

	return nil
}
