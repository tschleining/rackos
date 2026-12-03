package connectors

import (
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func validConfig() ConnectorConfig {
	cfg := DefaultConnectorConfig(
		TypeProxmox,
	)

	cfg.Name = "Home Lab Proxmox"
	cfg.Address = netip.MustParseAddr(
		"192.168.1.20",
	)

	cfg.ServerName = "pve01.home.arpa"

	return cfg
}

func validConnector() Connector {
	now := time.Date(
		2026,
		time.December,
		1,
		12,
		0,
		0,
		0,
		time.UTC,
	)

	return Connector{
		ID: "00000000-0000-4000-8000-000000000001",

		Revision: 1,

		Config: validConfig(),

		CreatedAt: now,
		UpdatedAt: now,
	}
}

func TestDefaultConnectorConfig(t *testing.T) {
	cfg := DefaultConnectorConfig(
		TypeProxmox,
	)

	if cfg.Type != TypeProxmox {
		t.Fatal("unexpected connector type")
	}

	if cfg.Port != 8006 {
		t.Fatal("unexpected default port")
	}

	if cfg.Interval != 60*time.Second {
		t.Fatal("unexpected default interval")
	}

	if cfg.Timeout != 15*time.Second {
		t.Fatal("unexpected default timeout")
	}

	if cfg.Enabled {
		t.Fatal("new connector must be disabled")
	}

	if cfg.Address.IsValid() {
		t.Fatal("default destination must be unset")
	}

	if cfg.Name != "" ||
		cfg.ServerName != "" {
		t.Fatal("unexpected default identity settings")
	}

	if err := cfg.Validate(); !errors.Is(
		err,
		ErrInvalidConnectorConfig,
	) {
		t.Fatal(
			"incomplete default configuration was accepted",
		)
	}
}

func TestConnectorConfigValid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ConnectorConfig)
	}{
		{
			name: "default operational settings",
			mutate: func(
				_ *ConnectorConfig,
			) {
			},
		},
		{
			name: "enabled configuration",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Enabled = true
			},
		},
		{
			name: "IP certificate identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = ""
			},
		},
		{
			name: "nondefault API port",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Port = 8443
			},
		},
		{
			name: "maximum port",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Port = 65535
			},
		},
		{
			name: "minimum interval and timeout",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = MinInterval
				cfg.Timeout = MinTimeout
			},
		},
		{
			name: "maximum interval and timeout",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = MaxInterval
				cfg.Timeout = MaxTimeout
			},
		},
		{
			name: "maximum display name",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = strings.Repeat(
					"a",
					MaxNameBytes,
				)
			},
		},
		{
			name: "UTF8 display name",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Laboratoire Montréal"
			},
		},
		{
			name: "single label TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve01"
			},
		},
		{
			name: "maximum TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = strings.Join(
					[]string{
						strings.Repeat("a", 63),
						strings.Repeat("b", 63),
						strings.Repeat("c", 63),
						strings.Repeat("d", 61),
					},
					".",
				)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()

			tt.mutate(&cfg)

			if err := cfg.Validate(); err != nil {
				t.Fatalf(
					"valid configuration rejected: %v",
					err,
				)
			}
		})
	}
}

func TestConnectorConfigInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ConnectorConfig)
	}{
		{
			name: "empty type",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Type = ""
			},
		},
		{
			name: "unsupported type",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Type = "unsupported"
			},
		},
		{
			name: "empty name",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = ""
			},
		},
		{
			name: "oversized name",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = strings.Repeat(
					"a",
					MaxNameBytes+1,
				)
			},
		},
		{
			name: "oversized UTF8 name",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = strings.Repeat(
					"é",
					65,
				)
			},
		},
		{
			name: "leading whitespace",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = " Proxmox"
			},
		},
		{
			name: "trailing whitespace",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Proxmox "
			},
		},
		{
			name: "control character",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Prox\nmox"
			},
		},
		{
			name: "format character",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Prox\u202emox"
			},
		},
		{
			name: "unicode line separator",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Prox\u2028mox"
			},
		},
		{
			name: "unicode paragraph separator",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = "Prox\u2029mox"
			},
		},
		{
			name: "invalid UTF8",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Name = string(
					[]byte{0xff},
				)
			},
		},
		{
			name: "unset address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Address = netip.Addr{}
			},
		},
		{
			name: "public address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"8.8.8.8",
				)
			},
		},
		{
			name: "loopback address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"127.0.0.1",
				)
			},
		},
		{
			name: "IPv6 address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"fd00::1",
				)
			},
		},
		{
			name: "mapped IPv4 address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"::ffff:192.168.1.20",
				)
			},
		},
		{
			name: "zero port",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Port = 0
			},
		},
		{
			name: "uppercase TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "PVE01.home.arpa"
			},
		},
		{
			name: "TLS identity is IP address",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "192.168.1.20"
			},
		},
		{
			name: "TLS identity contains port",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve.home.arpa:8006"
			},
		},
		{
			name: "TLS identity is URL",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "https://pve.home.arpa"
			},
		},
		{
			name: "wildcard TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "*.home.arpa"
			},
		},
		{
			name: "trailing DNS dot",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve.home.arpa."
			},
		},
		{
			name: "empty DNS label",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve..arpa"
			},
		},
		{
			name: "leading DNS hyphen",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "-pve.home.arpa"
			},
		},
		{
			name: "trailing DNS hyphen",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve-.home.arpa"
			},
		},
		{
			name: "nonASCII TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "pvé.home.arpa"
			},
		},
		{
			name: "numeric TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = "12345"
			},
		},
		{
			name: "oversized DNS label",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = strings.Repeat(
					"a",
					64,
				) + ".home.arpa"
			},
		},
		{
			name: "oversized TLS identity",
			mutate: func(cfg *ConnectorConfig) {
				cfg.ServerName = strings.Join(
					[]string{
						strings.Repeat("a", 63),
						strings.Repeat("b", 63),
						strings.Repeat("c", 63),
						strings.Repeat("d", 62),
					},
					".",
				)
			},
		},
		{
			name: "interval below minimum",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = MinInterval -
					time.Second
			},
		},
		{
			name: "interval above maximum",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = MaxInterval +
					time.Second
			},
		},
		{
			name: "fractional interval",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = 60*time.Second +
					time.Millisecond
			},
		},
		{
			name: "zero timeout",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Timeout = 0
			},
		},
		{
			name: "negative timeout",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Timeout = -time.Second
			},
		},
		{
			name: "timeout above maximum",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Timeout = MaxTimeout +
					time.Second
			},
		},
		{
			name: "fractional timeout",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Timeout = 5*time.Second +
					time.Millisecond
			},
		},
		{
			name: "timeout equals interval",
			mutate: func(cfg *ConnectorConfig) {
				cfg.Interval = 30 * time.Second
				cfg.Timeout = 30 * time.Second
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Disabled state must not bypass
			// configuration validation.
			for _, enabled := range []bool{
				false,
				true,
			} {
				cfg := validConfig()

				cfg.Enabled = enabled

				tt.mutate(&cfg)

				err := cfg.Validate()

				if !errors.Is(
					err,
					ErrInvalidConnectorConfig,
				) {
					t.Fatalf(
						"invalid configuration accepted (enabled=%t): %v",
						enabled,
						err,
					)
				}
			}
		})
	}
}

func TestParseTargetAddress(t *testing.T) {
	valid := []string{
		"10.0.0.1",
		"10.255.255.254",
		"172.16.0.1",
		"172.31.255.254",
		"192.168.0.1",
		"192.168.255.254",
	}

	for _, value := range valid {
		t.Run("valid/"+value, func(t *testing.T) {
			address, err := ParseTargetAddress(
				value,
			)

			if err != nil {
				t.Fatal(err)
			}

			if address.String() != value {
				t.Fatal(
					"address did not preserve canonical representation",
				)
			}
		})
	}

	invalid := []string{
		"",
		"0.0.0.0",
		"8.8.8.8",
		"127.0.0.1",
		"169.254.1.1",
		"100.64.0.1",
		"172.15.0.1",
		"172.32.0.1",
		"192.0.2.1",
		"224.0.0.1",
		"255.255.255.255",
		"192.168.001.20",
		"192.168.1.20 ",
		" 192.168.1.20",
		"192.168.1.20:8006",
		"192.168.1.20/24",
		"https://192.168.1.20",
		"pve.home.arpa",
		"::1",
		"fd00::1",
		"::ffff:192.168.1.20",
	}

	for _, value := range invalid {
		t.Run("invalid/"+value, func(t *testing.T) {
			address, err := ParseTargetAddress(
				value,
			)

			if !errors.Is(
				err,
				ErrInvalidConnectorConfig,
			) {
				t.Fatal(
					"invalid address was accepted",
				)
			}

			if address.IsValid() {
				t.Fatal(
					"invalid parse returned a usable address",
				)
			}
		})
	}
}

func TestValidConnectorID(t *testing.T) {
	tests := []struct {
		id    string
		valid bool
	}{
		{
			"00000000-0000-4000-8000-000000000001",
			true,
		},
		{
			"abcdef01-2345-4678-9abc-def012345678",
			true,
		},
		{
			"abcdef01-2345-4678-aabc-def012345678",
			true,
		},
		{
			"abcdef01-2345-4678-babc-def012345678",
			true,
		},
		{
			"ABCDEF01-2345-4678-9ABC-DEF012345678",
			false,
		},
		{
			"00000000-0000-0000-0000-000000000000",
			false,
		},
		{
			"00000000-0000-1000-8000-000000000001",
			false,
		},
		{
			"00000000-0000-4000-7000-000000000001",
			false,
		},
		{
			"00000000-0000-4000-c000-000000000001",
			false,
		},
		{
			"00000000000040008000000000000001",
			false,
		},
		{
			"00000000-0000-4000-8000-000000000001\n",
			false,
		},
		{
			"",
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			if ValidConnectorID(tt.id) != tt.valid {
				t.Fatal(
					"unexpected identity validation result",
				)
			}
		})
	}
}

func TestConnectorValid(t *testing.T) {
	connector := validConnector()

	if err := connector.Validate(); err != nil {
		t.Fatal(err)
	}

	// Revisions must remain precise throughout
	// the entire positive int64 range.
	connector.Revision = math.MaxInt64

	if err := connector.Validate(); err != nil {
		t.Fatal(err)
	}

	connector.UpdatedAt = connector.CreatedAt.Add(
		time.Second,
	)

	if err := connector.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestConnectorInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Connector)
	}{
		{
			name: "invalid identity",
			mutate: func(connector *Connector) {
				connector.ID = "invalid"
			},
		},
		{
			name: "zero revision",
			mutate: func(connector *Connector) {
				connector.Revision = 0
			},
		},
		{
			name: "negative revision",
			mutate: func(connector *Connector) {
				connector.Revision = -1
			},
		},
		{
			name: "zero creation timestamp",
			mutate: func(connector *Connector) {
				connector.CreatedAt = time.Time{}
			},
		},
		{
			name: "zero update timestamp",
			mutate: func(connector *Connector) {
				connector.UpdatedAt = time.Time{}
			},
		},
		{
			name: "Unix epoch timestamp",
			mutate: func(connector *Connector) {
				connector.CreatedAt = time.Unix(
					0,
					0,
				)
			},
		},
		{
			name: "negative Unix timestamp",
			mutate: func(connector *Connector) {
				connector.CreatedAt = time.Unix(
					-1,
					0,
				)
			},
		},
		{
			name: "submillisecond timestamp",
			mutate: func(connector *Connector) {
				connector.UpdatedAt =
					connector.UpdatedAt.Add(
						time.Nanosecond,
					)
			},
		},
		{
			name: "update before creation",
			mutate: func(connector *Connector) {
				connector.UpdatedAt =
					connector.CreatedAt.Add(
						-time.Second,
					)
			},
		},
		{
			name: "timestamp beyond supported calendar",
			mutate: func(connector *Connector) {
				connector.UpdatedAt = time.Date(
					10000,
					time.January,
					1,
					0,
					0,
					0,
					0,
					time.UTC,
				)
			},
		},
		{
			name: "invalid stored configuration",
			mutate: func(connector *Connector) {
				connector.Config.Port = 0
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connector := validConnector()

			tt.mutate(&connector)

			if err := connector.Validate(); !errors.Is(
				err,
				ErrInvalidConnector,
			) {
				t.Fatalf(
					"invalid connector accepted: %v",
					err,
				)
			}
		})
	}
}

func TestConnectorValidationSanitized(t *testing.T) {
	const marker = "synthetic-sensitive-value"

	cfg := validConfig()

	cfg.ServerName = "https://" + marker

	err := cfg.Validate()

	if !errors.Is(
		err,
		ErrInvalidConnectorConfig,
	) {
		t.Fatal("invalid configuration accepted")
	}

	if strings.Contains(
		err.Error(),
		marker,
	) {
		t.Fatal("validation exposed supplied data")
	}

	connector := validConnector()

	connector.Config = cfg

	err = connector.Validate()

	if !errors.Is(
		err,
		ErrInvalidConnector,
	) ||
		!errors.Is(
			err,
			ErrInvalidConnectorConfig,
		) {
		t.Fatal(
			"stored configuration error lost classification",
		)
	}

	if strings.Contains(
		err.Error(),
		marker,
	) {
		t.Fatal(
			"stored configuration validation exposed supplied data",
		)
	}
}
