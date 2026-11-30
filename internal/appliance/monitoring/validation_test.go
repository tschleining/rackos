package monitoring

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testCheckConfig(kind CheckType) CheckConfig {
	cfg := DefaultCheckConfig(kind)

	cfg.Name = "Test infrastructure"
	cfg.Address = netip.MustParseAddr("192.168.1.10")

	if kind == TypeTCP {
		cfg.Port = 22
	}

	return cfg
}

func TestDefaultCheckConfig(t *testing.T) {
	for _, kind := range []CheckType{
		TypeTCP,
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := DefaultCheckConfig(kind)

			if cfg.Type != kind {
				t.Fatal("incorrect check type")
			}

			if cfg.Enabled {
				t.Fatal("new check must be disabled")
			}

			if cfg.Interval != DefaultInterval {
				t.Fatal("incorrect default interval")
			}

			if cfg.Timeout != DefaultTimeout {
				t.Fatal("incorrect default timeout")
			}

			if !errors.Is(
				cfg.Validate(),
				ErrInvalidCheckConfig,
			) {
				t.Fatal("incomplete configuration accepted")
			}
		})
	}

	http := DefaultCheckConfig(TypeHTTP)

	if http.Port != 80 || http.Path != "/" {
		t.Fatal("incorrect HTTP defaults")
	}

	https := DefaultCheckConfig(TypeHTTPS)

	if https.Port != 443 || https.Path != "/" {
		t.Fatal("incorrect HTTPS defaults")
	}
}

func TestParseTargetAddress(t *testing.T) {
	valid := []string{
		"10.0.0.1",
		"172.16.0.1",
		"172.31.255.254",
		"192.168.1.10",
	}

	for _, value := range valid {
		t.Run(value, func(t *testing.T) {
			address, err := ParseTargetAddress(value)

			if err != nil {
				t.Fatal(err)
			}

			if address.String() != value {
				t.Fatal("unexpected address")
			}
		})
	}

	invalid := []string{
		"",
		"localhost",
		"proxmox.home.arpa",
		"192.168.1.010",
		"192.168.1.10 ",
		" 192.168.1.10",
		"192.168.1.10:443",
		"192.168.1.10/24",
		"https://192.168.1.10",
		"127.0.0.1",
		"0.0.0.0",
		"169.254.169.254",
		"172.15.0.1",
		"172.32.0.1",
		"100.64.0.1",
		"8.8.8.8",
		"224.0.0.1",
		"255.255.255.255",
		"::1",
		"fd00::1",
		"::ffff:192.168.1.10",
	}

	for _, value := range invalid {
		t.Run(value, func(t *testing.T) {
			_, err := ParseTargetAddress(value)

			if !errors.Is(err, ErrInvalidCheckConfig) {
				t.Fatal("invalid destination accepted")
			}
		})
	}
}

func TestCheckConfigValid(t *testing.T) {
	for _, kind := range []CheckType{
		TypeTCP,
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := testCheckConfig(kind)

			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}

			cfg.Enabled = true

			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}

	cfg := testCheckConfig(TypeHTTPS)
	cfg.Name = "ストレージ NAS"
	cfg.Path = "/api/health-status"
	cfg.ServerName = "storage.home.arpa"
	cfg.Port = 8443
	cfg.Interval = MinInterval
	cfg.Timeout = MaxTimeout

	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	cfg.Interval = MaxInterval
	cfg.Timeout = MinTimeout

	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*CheckConfig)
	}{
		{
			"empty name",
			func(c *CheckConfig) { c.Name = "" },
		},
		{
			"whitespace name",
			func(c *CheckConfig) { c.Name = " NAS " },
		},
		{
			"oversized name",
			func(c *CheckConfig) {
				c.Name = strings.Repeat("a", MaxNameBytes+1)
			},
		},
		{
			"invalid UTF-8",
			func(c *CheckConfig) { c.Name = "\xff" },
		},
		{
			"control character",
			func(c *CheckConfig) { c.Name = "NAS\nserver" },
		},
		{
			"directional formatting",
			func(c *CheckConfig) { c.Name = "NAS\u202Eserver" },
		},
		{
			"invalid check type",
			func(c *CheckConfig) { c.Type = "unknown" },
		},
		{
			"missing address",
			func(c *CheckConfig) { c.Address = netip.Addr{} },
		},
		{
			"public address",
			func(c *CheckConfig) {
				c.Address = netip.MustParseAddr("8.8.8.8")
			},
		},
		{
			"mapped IPv4 address",
			func(c *CheckConfig) {
				c.Address = netip.MustParseAddr("::ffff:192.168.1.10")
			},
		},
		{
			"zero port",
			func(c *CheckConfig) { c.Port = 0 },
		},
		{
			"short interval",
			func(c *CheckConfig) {
				c.Interval = MinInterval - time.Second
			},
		},
		{
			"long interval",
			func(c *CheckConfig) {
				c.Interval = MaxInterval + time.Second
			},
		},
		{
			"fractional interval",
			func(c *CheckConfig) {
				c.Interval = DefaultInterval + time.Millisecond
			},
		},
		{
			"zero timeout",
			func(c *CheckConfig) { c.Timeout = 0 },
		},
		{
			"short timeout",
			func(c *CheckConfig) {
				c.Timeout = MinTimeout - time.Millisecond
			},
		},
		{
			"long timeout",
			func(c *CheckConfig) {
				c.Timeout = MaxTimeout + time.Second
			},
		},
		{
			"fractional timeout",
			func(c *CheckConfig) {
				c.Timeout = DefaultTimeout + time.Millisecond
			},
		},
		{
			"TCP HTTP path",
			func(c *CheckConfig) { c.Path = "/" },
		},
		{
			"TCP TLS server name",
			func(c *CheckConfig) {
				c.ServerName = "nas.home.arpa"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testCheckConfig(TypeTCP)
			tc.mutate(&cfg)

			if !errors.Is(
				cfg.Validate(),
				ErrInvalidCheckConfig,
			) {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestHTTPPathValidation(t *testing.T) {
	valid := []string{
		"/",
		"/health",
		"/api/v1/status",
		"/health/",
		"/.well-known/status",
		"/service_name-1.2~test",
	}

	for _, path := range valid {
		t.Run(path, func(t *testing.T) {
			cfg := testCheckConfig(TypeHTTP)
			cfg.Path = path

			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}

	invalid := []string{
		"",
		"health",
		"http://192.168.1.10/",
		"//192.168.1.10/",
		"/a//b",
		"/.",
		"/..",
		"/a/../b",
		"/a/./b",
		"/health?token=secret",
		"/health#fragment",
		"/%2e%2e/",
		"/%2Fhealth",
		"/health\\status",
		"/health status",
		"/health\r\n",
		"/状态",
		"/" + strings.Repeat("a", MaxPathBytes),
	}

	for _, kind := range []CheckType{
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			for _, path := range invalid {
				t.Run(path, func(t *testing.T) {
					cfg := testCheckConfig(kind)
					cfg.Path = path

					if !errors.Is(
						cfg.Validate(),
						ErrInvalidCheckConfig,
					) {
						t.Fatal("invalid HTTP path accepted")
					}
				})
			}
		})
	}
}

func TestTLSServerNameValidation(t *testing.T) {
	valid := []string{
		"",
		"nas",
		"nas.home.arpa",
		"proxmox-01.example.internal",
		"xn--bcher-kva.home.arpa",
	}

	for _, name := range valid {
		t.Run(name, func(t *testing.T) {
			cfg := testCheckConfig(TypeHTTPS)
			cfg.ServerName = name

			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}

	invalid := []string{
		"NAS.home.arpa",
		"nas.home.arpa.",
		".nas.home.arpa",
		"nas..home.arpa",
		"-nas.home.arpa",
		"nas-.home.arpa",
		"*.home.arpa",
		"nas_home.arpa",
		"nas.home.arpa:443",
		"https://nas.home.arpa",
		"nas.home.arpa/path",
		"user@nas.home.arpa",
		"192.168.1.10",
		"123",
		"::1",
		"nas home.arpa",
		"nas\n.home.arpa",
		"bücher.home.arpa",
		strings.Repeat("a", 64) + ".home.arpa",
		strings.Repeat(strings.Repeat("a", 63)+".", 3) +
			strings.Repeat("a", 63),
	}

	for _, name := range invalid {
		t.Run(name, func(t *testing.T) {
			cfg := testCheckConfig(TypeHTTPS)
			cfg.ServerName = name

			if !errors.Is(
				cfg.Validate(),
				ErrInvalidCheckConfig,
			) {
				t.Fatal("invalid TLS server name accepted")
			}
		})
	}

	cfg := testCheckConfig(TypeHTTP)
	cfg.ServerName = "nas.home.arpa"

	if !errors.Is(
		cfg.Validate(),
		ErrInvalidCheckConfig,
	) {
		t.Fatal("HTTP check accepted a TLS server name")
	}
}
