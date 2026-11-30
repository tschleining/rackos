package config

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

func TestMonitoringConfigDefaults(t *testing.T) {
	cfg := Default()

	if cfg.MonitoringAllowedNetworks != "" {
		t.Fatal("monitoring networks configured by default")
	}

	policy, err := cfg.MonitoringDestinationPolicy()
	if err != nil {
		t.Fatal(err)
	}

	for _, address := range []string{
		"10.0.0.10",
		"172.16.0.10",
		"192.168.1.10",
		"127.0.0.1",
		"8.8.8.8",
	} {
		err := policy.Authorize(
			netip.MustParseAddr(address),
		)

		if !errors.Is(err, monitoring.ErrDestinationDenied) {
			t.Fatalf(
				"default policy did not deny %s: %v",
				address,
				err,
			)
		}
	}
}

func TestMonitoringConfigEmptyNetworks(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "unset",
		},
		{
			name: "explicitly empty",
			env: map[string]string{
				monitoringAllowedNetworksKey: "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadTestEnvironment(tt.env)
			if err != nil {
				t.Fatal(err)
			}

			policy, err := cfg.MonitoringDestinationPolicy()
			if err != nil {
				t.Fatal(err)
			}

			err = policy.Authorize(
				netip.MustParseAddr("192.168.1.10"),
			)

			if !errors.Is(
				err,
				monitoring.ErrDestinationDenied,
			) {
				t.Fatalf(
					"empty configuration permitted destination: %v",
					err,
				)
			}
		})
	}
}

func TestMonitoringConfigValidNetworks(t *testing.T) {
	tests := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"192.168.1.0/24",
		"10.0.0.0/31",
		"10.0.0.10/32",
		"192.168.1.0/24,10.10.20.0/24",
	}

	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			cfg, err := loadTestEnvironment(
				map[string]string{
					monitoringAllowedNetworksKey: value,
				},
			)
			if err != nil {
				t.Fatal(err)
			}

			if cfg.MonitoringAllowedNetworks != value {
				t.Fatal("network configuration was modified")
			}

			policy, err := cfg.MonitoringDestinationPolicy()
			if err != nil {
				t.Fatal(err)
			}

			err = policy.Authorize(
				netip.MustParseAddr("8.8.8.8"),
			)

			if !errors.Is(
				err,
				monitoring.ErrDestinationDenied,
			) {
				t.Fatalf(
					"public destination was not denied: %v",
					err,
				)
			}
		})
	}
}

func TestMonitoringConfigInvalidNetworks(t *testing.T) {
	tests := []string{
		" ",
		"invalid",
		"192.168.1.1",
		"192.168.1.1/24",
		"192.168.1.0/33",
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
					monitoringAllowedNetworksKey: value,
				},
			)

			if !errors.Is(
				err,
				monitoring.ErrInvalidNetworkPolicy,
			) {
				t.Fatalf(
					"expected invalid network policy, got %v",
					err,
				)
			}

			if !strings.Contains(
				err.Error(),
				monitoringAllowedNetworksKey,
			) {
				t.Fatal("configuration key missing from error")
			}

			if cfg != (Config{}) {
				t.Fatal("invalid configuration returned partial state")
			}
		})
	}
}

func TestMonitoringConfigNetworkLimit(t *testing.T) {
	networks := make(
		[]string,
		monitoring.MaxAllowedNetworks+1,
	)

	for i := range networks {
		networks[i] = fmt.Sprintf(
			"10.0.0.%d/32",
			i+1,
		)
	}

	_, err := loadTestEnvironment(
		map[string]string{
			monitoringAllowedNetworksKey: strings.Join(
				networks[:monitoring.MaxAllowedNetworks],
				",",
			),
		},
	)
	if err != nil {
		t.Fatalf("maximum network count rejected: %v", err)
	}

	cfg, err := loadTestEnvironment(
		map[string]string{
			monitoringAllowedNetworksKey: strings.Join(
				networks,
				",",
			),
		},
	)

	if !errors.Is(
		err,
		monitoring.ErrInvalidNetworkPolicy,
	) {
		t.Fatalf("expected network limit rejection: %v", err)
	}

	if cfg != (Config{}) {
		t.Fatal("invalid configuration returned partial state")
	}
}

func TestMonitoringConfigProgrammaticValidation(t *testing.T) {
	cfg := Default()

	cfg.MonitoringAllowedNetworks = "0.0.0.0/0"

	policy, err := cfg.MonitoringDestinationPolicy()

	if !errors.Is(
		err,
		monitoring.ErrInvalidNetworkPolicy,
	) {
		t.Fatalf("invalid programmatic configuration: %v", err)
	}

	err = policy.Authorize(
		netip.MustParseAddr("192.168.1.10"),
	)

	if !errors.Is(err, monitoring.ErrDestinationDenied) {
		t.Fatal("invalid configuration did not fail closed")
	}
}

func TestMonitoringConfigErrorSanitization(t *testing.T) {
	const value = "sensitive-invalid-configuration"

	_, err := loadTestEnvironment(
		map[string]string{
			monitoringAllowedNetworksKey: value,
		},
	)

	if err == nil {
		t.Fatal("invalid configuration accepted")
	}

	if strings.Contains(err.Error(), value) {
		t.Fatal("configuration value exposed in error")
	}
}

func TestMonitoringConfigExistingOverrides(t *testing.T) {
	cfg, err := loadTestEnvironment(
		map[string]string{
			"RACKOS_HTTP_ADDR":             "127.0.0.1:18080",
			"RACKOS_GRPC_ADDR":             "127.0.0.1:15051",
			"RACKOS_DATA_DIR":              "/tmp/rackos-monitoring",
			"RACKOS_PERFORMANCE_RETENTION": "720h",
			monitoringAllowedNetworksKey:   "192.168.1.0/24",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.HTTPAddr != "127.0.0.1:18080" ||
		cfg.GRPCAddr != "127.0.0.1:15051" ||
		cfg.DataDir != "/tmp/rackos-monitoring" {
		t.Fatal("monitoring changed existing configuration")
	}

	if !cfg.PerformanceRetention.Enabled() {
		t.Fatal("monitoring changed retention configuration")
	}

	if !cfg.ManagementTLS {
		t.Fatal("monitoring disabled management TLS")
	}

	if cfg.MonitoringAllowedNetworks != "192.168.1.0/24" {
		t.Fatal("monitoring configuration was not preserved")
	}
}
