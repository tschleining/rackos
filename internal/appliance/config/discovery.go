package config

import (
	"fmt"
	"strings"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const discoveryAllowedNetworksKey = "RACKOS_DISCOVERY_ALLOWED_NETWORKS"

func (cfg Config) DiscoveryNetworks() ([]string, error) {
	networks := make([]string, 0)

	if cfg.DiscoveryAllowedNetworks != "" {
		networks = strings.Split(
			cfg.DiscoveryAllowedNetworks,
			",",
		)
	}

	if _, err := outbound.NewDestinationPolicy(
		networks,
	); err != nil {
		return nil, fmt.Errorf(
			"invalid %s: %w",
			discoveryAllowedNetworksKey,
			err,
		)
	}

	return networks, nil
}
