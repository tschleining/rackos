package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func TestConnectorConfigDefaults(t *testing.T) {
	cfg := Default()

	if cfg.ConnectorAllowedNetworks != "" {
		t.Fatal(
			"connector networks configured by default",
		)
	}

	policy, err :=
		cfg.ConnectorDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	for _, value := range []string{
		"10.0.0.10",
		"172.16.0.10",
		"192.168.1.20",
		"127.0.0.1",
		"8.8.8.8",
	} {
		err := policy.Authorize(
			netip.MustParseAddr(value),
		)

		if !errors.Is(
			err,
			outbound.ErrDestinationDenied,
		) {
			t.Fatal(
				"default connector policy did not deny destination",
			)
		}
	}
}

func TestConnectorConfigEmptyNetworks(t *testing.T) {
	tests := []map[string]string{
		nil,
		{
			connectorAllowedNetworksKey: "",
		},
	}

	for index, env := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			cfg, err :=
				loadTestEnvironment(env)

			if err != nil {
				t.Fatal(err)
			}

			policy, err :=
				cfg.ConnectorDestinationPolicy()

			if err != nil {
				t.Fatal(err)
			}

			err = policy.Authorize(
				netip.MustParseAddr(
					"192.168.1.20",
				),
			)

			if !errors.Is(
				err,
				outbound.ErrDestinationDenied,
			) {
				t.Fatal(
					"empty connector policy permitted destination",
				)
			}
		})
	}
}

func TestConnectorConfigValidNetworks(t *testing.T) {
	tests := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"192.168.1.20/32",
		"192.168.1.20/31",
		"192.168.1.0/24",
		"192.168.1.0/24,10.10.20.0/24",
	}

	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			cfg, err := loadTestEnvironment(
				map[string]string{
					connectorAllowedNetworksKey: value,
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			if cfg.ConnectorAllowedNetworks != value {
				t.Fatal(
					"connector configuration was modified",
				)
			}

			policy, err :=
				cfg.ConnectorDestinationPolicy()

			if err != nil {
				t.Fatal(err)
			}

			err = policy.Authorize(
				netip.MustParseAddr("8.8.8.8"),
			)

			if !errors.Is(
				err,
				outbound.ErrDestinationDenied,
			) {
				t.Fatal(
					"connector policy permitted public destination",
				)
			}
		})
	}
}

func TestConnectorConfigInvalidNetworks(t *testing.T) {
	tests := []string{
		" ",
		"invalid",
		"192.168.1.20",
		"192.168.1.20/24",
		"192.168.1.0/33",
		"192.168.1.0/024",
		"192.168.1.0/24 ",
		" 192.168.1.0/24",
		"192.168.1.0/24,",
		",192.168.1.0/24",
		"192.168.1.0/24,,10.0.0.0/8",
		"192.168.1.0/24, 10.0.0.0/8",
		"192.168.1.0/24,192.168.1.0/24",
		"192.168.0.0/16,192.168.1.0/24",
		"0.0.0.0/0",
		"8.8.8.0/24",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"100.64.0.0/10",
		"224.0.0.0/4",
		"172.0.0.0/8",
		"::1/128",
		"fc00::/7",
		"::ffff:192.168.1.0/120",
	}

	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			cfg, err := loadTestEnvironment(
				map[string]string{
					connectorAllowedNetworksKey: value,
				},
			)

			if !errors.Is(
				err,
				outbound.ErrInvalidNetworkPolicy,
			) {
				t.Fatalf(
					"expected invalid connector network policy: %v",
					err,
				)
			}

			if !strings.Contains(
				err.Error(),
				connectorAllowedNetworksKey,
			) {
				t.Fatal(
					"configuration key missing from error",
				)
			}

			if cfg != (Config{}) {
				t.Fatal(
					"invalid connector configuration returned partial state",
				)
			}
		})
	}
}

func TestConnectorConfigNetworkLimit(t *testing.T) {
	networks := make(
		[]string,
		outbound.MaxAllowedNetworks+1,
	)

	for index := range networks {
		networks[index] = fmt.Sprintf(
			"10.0.0.%d/32",
			index+1,
		)
	}

	_, err := loadTestEnvironment(
		map[string]string{
			connectorAllowedNetworksKey: strings.Join(
				networks[:outbound.MaxAllowedNetworks],
				",",
			),
		},
	)

	if err != nil {
		t.Fatal(
			"maximum connector network count rejected",
		)
	}

	cfg, err := loadTestEnvironment(
		map[string]string{
			connectorAllowedNetworksKey: strings.Join(
				networks,
				",",
			),
		},
	)

	if !errors.Is(
		err,
		outbound.ErrInvalidNetworkPolicy,
	) {
		t.Fatal(
			"connector network limit was not enforced",
		)
	}

	if cfg != (Config{}) {
		t.Fatal(
			"invalid configuration returned partial state",
		)
	}
}

func TestConnectorConfigProgrammaticValidation(
	t *testing.T,
) {
	cfg := Default()

	cfg.ConnectorAllowedNetworks =
		"0.0.0.0/0"

	policy, err :=
		cfg.ConnectorDestinationPolicy()

	if !errors.Is(
		err,
		outbound.ErrInvalidNetworkPolicy,
	) {
		t.Fatal(
			"invalid programmatic configuration accepted",
		)
	}

	err = policy.Authorize(
		netip.MustParseAddr(
			"192.168.1.20",
		),
	)

	if !errors.Is(
		err,
		outbound.ErrDestinationDenied,
	) {
		t.Fatal(
			"invalid programmatic policy did not fail closed",
		)
	}
}

func TestConnectorConfigErrorSanitization(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-configuration"

	_, err := loadTestEnvironment(
		map[string]string{
			connectorAllowedNetworksKey: marker,
		},
	)

	if !errors.Is(
		err,
		outbound.ErrInvalidNetworkPolicy,
	) {
		t.Fatal(
			"invalid connector configuration accepted",
		)
	}

	if strings.Contains(err.Error(), marker) {
		t.Fatal(
			"connector configuration value exposed",
		)
	}
}

func TestMonitoringNetworksDoNotAuthorizeConnectors(
	t *testing.T,
) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			monitoringAllowedNetworksKey: "192.168.1.0/24",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if cfg.ConnectorAllowedNetworks != "" {
		t.Fatal(
			"monitoring networks propagated to connectors",
		)
	}

	policy, err :=
		cfg.ConnectorDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	err = policy.Authorize(
		netip.MustParseAddr(
			"192.168.1.20",
		),
	)

	if !errors.Is(
		err,
		outbound.ErrDestinationDenied,
	) {
		t.Fatal(
			"monitoring policy authorized connector destination",
		)
	}
}

func TestConnectorNetworksDoNotAuthorizeMonitoring(
	t *testing.T,
) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			connectorAllowedNetworksKey: "192.168.1.20/32",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if cfg.MonitoringAllowedNetworks != "" {
		t.Fatal(
			"connector networks propagated to monitoring",
		)
	}

	policy, err :=
		cfg.MonitoringDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	err = policy.Authorize(
		netip.MustParseAddr(
			"192.168.1.20",
		),
	)

	if !errors.Is(
		err,
		monitoring.ErrDestinationDenied,
	) {
		t.Fatal(
			"connector policy authorized monitoring destination",
		)
	}
}

func TestConnectorAndMonitoringPoliciesRemainIndependent(
	t *testing.T,
) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			monitoringAllowedNetworksKey: "10.10.20.0/24",

			connectorAllowedNetworksKey: "192.168.1.20/32",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	monitoringPolicy, err :=
		cfg.MonitoringDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	connectorPolicy, err :=
		cfg.ConnectorDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	err = monitoringPolicy.Authorize(
		netip.MustParseAddr(
			"192.168.1.20",
		),
	)

	if !errors.Is(
		err,
		monitoring.ErrDestinationDenied,
	) {
		t.Fatal(
			"monitoring inherited connector permissions",
		)
	}

	err = connectorPolicy.Authorize(
		netip.MustParseAddr(
			"10.10.20.10",
		),
	)

	if !errors.Is(
		err,
		outbound.ErrDestinationDenied,
	) {
		t.Fatal(
			"connector inherited monitoring permissions",
		)
	}

	// Verify the permitted connector destination
	// using controlled interface information.
	//
	// No actual network connection is established.
	err = connectorPolicy.AuthorizeWithInterfaces(
		netip.MustParseAddr(
			"192.168.1.20",
		),

		func() ([]netip.Prefix, error) {
			return []netip.Prefix{
				netip.MustParsePrefix(
					"127.0.0.1/8",
				),

				netip.MustParsePrefix(
					"192.168.1.5/24",
				),
			}, nil
		},
	)

	if err != nil {
		t.Fatal(
			"authorized connector destination rejected",
		)
	}
}

func TestConnectorPolicyRejectsApplianceOwnedAddress(
	t *testing.T,
) {
	cfg := Default()

	cfg.ConnectorAllowedNetworks =
		"192.168.1.20/32"

	policy, err :=
		cfg.ConnectorDestinationPolicy()

	if err != nil {
		t.Fatal(err)
	}

	err = policy.AuthorizeWithInterfaces(
		netip.MustParseAddr(
			"192.168.1.20",
		),

		func() ([]netip.Prefix, error) {
			return []netip.Prefix{
				netip.MustParsePrefix(
					"127.0.0.1/8",
				),

				netip.MustParsePrefix(
					"192.168.1.20/24",
				),
			}, nil
		},
	)

	if !errors.Is(
		err,
		outbound.ErrDestinationDenied,
	) {
		t.Fatal(
			"connector policy permitted appliance-owned address",
		)
	}
}

func TestConnectorConfigPreservesExistingOverrides(
	t *testing.T,
) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			"RACKOS_HTTP_ADDR": "127.0.0.1:18080",

			"RACKOS_GRPC_ADDR": "127.0.0.1:15051",

			"RACKOS_DATA_DIR": "/tmp/rackos-connectors",

			"RACKOS_PERFORMANCE_RETENTION": "720h",

			monitoringAllowedNetworksKey: "10.10.20.0/24",

			connectorAllowedNetworksKey: "192.168.1.20/32",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if cfg.HTTPAddr != "127.0.0.1:18080" ||
		cfg.GRPCAddr != "127.0.0.1:15051" ||
		cfg.DataDir != "/tmp/rackos-connectors" {
		t.Fatal(
			"connector changed existing appliance configuration",
		)
	}

	if !cfg.PerformanceRetention.Enabled() {
		t.Fatal(
			"connector changed performance retention configuration",
		)
	}

	if !cfg.ManagementTLS {
		t.Fatal(
			"connector disabled management HTTPS",
		)
	}

	if cfg.MonitoringAllowedNetworks !=
		"10.10.20.0/24" {
		t.Fatal(
			"monitoring configuration changed",
		)
	}

	if cfg.ConnectorAllowedNetworks !=
		"192.168.1.20/32" {
		t.Fatal(
			"connector configuration changed",
		)
	}
}
