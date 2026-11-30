package config

import (
	"fmt"
	"strings"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const monitoringAllowedNetworksKey = "RACKOS_MONITORING_ALLOWED_NETWORKS"

// MonitoringDestinationPolicy constructs an immutable
// destination policy from the appliance configuration.
//
// Unset and explicitly empty configurations deny all
// outbound monitoring connections.
//
// Invalid configurations must prevent appliance startup.
//
// Network validation remains owned by the monitoring
// subsystem rather than duplicated in configuration.
func (cfg Config) MonitoringDestinationPolicy() (
	monitoring.DestinationPolicy,
	error,
) {
	var networks []string

	if cfg.MonitoringAllowedNetworks != "" {
		networks = strings.Split(
			cfg.MonitoringAllowedNetworks,
			",",
		)
	}

	policy, err := monitoring.NewDestinationPolicy(
		networks,
	)
	if err != nil {
		return monitoring.DestinationPolicy{}, fmt.Errorf(
			"invalid %s: %w",
			monitoringAllowedNetworksKey,
			err,
		)
	}

	return policy, nil
}
