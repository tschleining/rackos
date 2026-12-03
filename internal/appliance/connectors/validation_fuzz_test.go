package connectors

import (
	"errors"
	"testing"
)

func FuzzParseTargetAddress(f *testing.F) {
	for _, value := range []string{
		"192.168.1.20",
		"10.0.0.1",
		"172.16.0.1",
		"127.0.0.1",
		"::ffff:192.168.1.20",
		"https://192.168.1.20",
		"",
	} {
		f.Add(value)
	}

	f.Fuzz(func(t *testing.T, value string) {
		address, err := ParseTargetAddress(
			value,
		)

		if err != nil {
			if !errors.Is(
				err,
				ErrInvalidConnectorConfig,
			) {
				t.Fatal(
					"unexpected error classification",
				)
			}

			if address.IsValid() {
				t.Fatal(
					"failed parse returned a valid address",
				)
			}

			return
		}

		if !address.Is4() ||
			!address.IsPrivate() ||
			address.String() != value {
			t.Fatal(
				"accepted noncanonical or prohibited address",
			)
		}
	})
}

func FuzzConnectorConfigText(f *testing.F) {
	f.Add(
		"Home Lab Proxmox",
		"pve01.home.arpa",
	)

	f.Add(
		"Proxmox",
		"",
	)

	f.Add(
		"",
		"",
	)

	f.Add(
		"Proxmox\n",
		"PVE01.home.arpa",
	)

	f.Fuzz(func(
		t *testing.T,
		name string,
		serverName string,
	) {
		cfg := validConfig()

		cfg.Name = name
		cfg.ServerName = serverName

		err := cfg.Validate()

		if err != nil &&
			!errors.Is(
				err,
				ErrInvalidConnectorConfig,
			) {
			t.Fatal(
				"unexpected validation error classification",
			)
		}

		// Administrative state must not alter
		// configuration validation.
		cfg.Enabled = !cfg.Enabled

		enabledErr := cfg.Validate()

		if (err == nil) != (enabledErr == nil) {
			t.Fatal(
				"administrative state changed validation outcome",
			)
		}
	})
}
