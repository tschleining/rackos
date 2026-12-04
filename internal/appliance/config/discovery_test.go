package config

import (
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func TestDiscoveryConfigDefaults(t *testing.T) {
	networks, err := Default().DiscoveryNetworks()

	if err != nil {
		t.Fatal(err)
	}

	if len(networks) != 0 {
		t.Fatal(
			"discovery networks configured by default",
		)
	}
}

func TestDiscoveryConfigIndependentAuthorization(
	t *testing.T,
) {
	cfg := Default()

	cfg.MonitoringAllowedNetworks =
		"192.168.1.0/24"

	cfg.ConnectorAllowedNetworks =
		"192.168.1.0/24"

	networks, err := cfg.DiscoveryNetworks()

	if err != nil {
		t.Fatal(err)
	}

	if len(networks) != 0 {
		t.Fatal(
			"other network policies authorized discovery",
		)
	}
}

func TestDiscoveryConfigEnvironment(t *testing.T) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			discoveryAllowedNetworksKey: "192.168.1.0/24,10.0.0.10/32",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	networks, err := cfg.DiscoveryNetworks()

	if err != nil {
		t.Fatal(err)
	}

	if len(networks) != 2 ||
		networks[0] != "192.168.1.0/24" ||
		networks[1] != "10.0.0.10/32" {
		t.Fatal("incorrect discovery networks")
	}
}

func TestDiscoveryConfigInvalidNetworks(t *testing.T) {
	for _, value := range []string{
		"0.0.0.0/0",
		"8.8.8.0/24",
		"127.0.0.0/24",
		"192.168.1.10/24",
		"192.168.1.0/24,192.168.1.10/32",
		"192.168.1.0/24,",
		"::1/128",
	} {
		t.Run(value, func(t *testing.T) {
			_, err := loadTestEnvironment(
				map[string]string{
					discoveryAllowedNetworksKey: value,
				},
			)

			if !errors.Is(
				err,
				outbound.ErrInvalidNetworkPolicy,
			) {
				t.Fatalf(
					"expected invalid network policy, got %v",
					err,
				)
			}
		})
	}
}
