package config

import (
	"errors"
	"testing"
)

func TestManagementTLSConfiguration(
	t *testing.T,
) {
	tests := []struct {
		name    string
		env     map[string]string
		invalid bool
	}{
		{
			name: "default requires TLS",
		},
		{
			name: "explicitly enabled",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "true",
			},
		},
		{
			name: "explicitly disabled",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "false",
			},
			invalid: true,
		},
		{
			name: "invalid",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "invalid",
			},
			invalid: true,
		},
		{
			name: "empty",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "",
			},
			invalid: true,
		},
		{
			name: "ambiguous numeric value",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "1",
			},
			invalid: true,
		},
		{
			name: "uppercase value",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "TRUE",
			},
			invalid: true,
		},
		{
			name: "leading whitespace",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": " true",
			},
			invalid: true,
		},
		{
			name: "trailing whitespace",
			env: map[string]string{
				"RACKOS_MANAGEMENT_TLS": "true ",
			},
			invalid: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadTestEnvironment(tc.env)

			if tc.invalid {
				if err == nil {
					t.Fatal(
						"insecure or invalid TLS setting accepted",
					)
				}

				if cfg != (Config{}) {
					t.Fatal(
						"invalid configuration returned partial state",
					)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if !cfg.ManagementTLS {
				t.Fatal(
					"management HTTPS must be enabled",
				)
			}

			if err := cfg.ValidateManagement(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestManagementTLSExplicitDisableError(
	t *testing.T,
) {
	_, err := loadTestEnvironment(
		map[string]string{
			"RACKOS_MANAGEMENT_TLS": "false",
		},
	)

	if !errors.Is(
		err,
		ErrManagementTLSRequired,
	) {
		t.Fatalf(
			"expected mandatory HTTPS error, got %v",
			err,
		)
	}
}

func TestManagementTLSProgrammaticConfiguration(
	t *testing.T,
) {
	cfg := Default()

	if err := cfg.ValidateManagement(); err != nil {
		t.Fatal(err)
	}

	cfg.ManagementTLS = false

	if err := cfg.ValidateManagement(); !errors.Is(
		err,
		ErrManagementTLSRequired,
	) {
		t.Fatalf(
			"expected mandatory HTTPS error, got %v",
			err,
		)
	}
}

func TestManagementTLSZeroConfiguration(
	t *testing.T,
) {
	var cfg Config

	if err := cfg.ValidateManagement(); !errors.Is(
		err,
		ErrManagementTLSRequired,
	) {
		t.Fatalf(
			"zero configuration accepted insecure transport: %v",
			err,
		)
	}
}

func TestManagementTLSIndependentDefaults(
	t *testing.T,
) {
	first := Default()

	first.ManagementTLS = false

	second := Default()

	if !second.ManagementTLS {
		t.Fatal(
			"modifying configuration changed HTTPS defaults",
		)
	}
}
