package config

import (
	"fmt"
	"strings"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const connectorAllowedNetworksKey = "RACKOS_CONNECTOR_ALLOWED_NETWORKS"

// ConnectorDestinationPolicy constructs an
// immutable outbound destination policy for
// native platform connectors.
//
// Connector authorization is independent of
// appliance-native monitoring authorization.
//
// Unset and explicitly empty configuration
// values deny all outbound connector access.
func (cfg Config) ConnectorDestinationPolicy() (
	outbound.DestinationPolicy,
	error,
) {
	var networks []string

	if cfg.ConnectorAllowedNetworks != "" {
		networks = strings.Split(
			cfg.ConnectorAllowedNetworks,
			",",
		)
	}

	policy, err := outbound.NewDestinationPolicy(
		networks,
	)

	if err != nil {
		return outbound.DestinationPolicy{},
			fmt.Errorf(
				"invalid %s: %w",
				connectorAllowedNetworksKey,
				err,
			)
	}

	return policy, nil
}
