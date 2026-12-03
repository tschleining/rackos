package connectors

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"
)

func TestTrustConfigSystem(t *testing.T) {
	cfg := CertificateTrustConfig{
		Mode: TrustModeSystem,
	}

	trust, digest, err := cfg.resolve()

	if err != nil {
		t.Fatal(err)
	}

	if digest == ([sha256.Size]byte{}) {
		t.Fatal("system trust digest is missing")
	}

	roots, err := trust.tlsRoots()

	if err != nil || roots != nil {
		t.Fatal("incorrect system trust representation")
	}

	_, repeated, err := cfg.resolve()

	if err != nil || repeated != digest {
		t.Fatal("system trust digest is not deterministic")
	}
}

func TestTrustConfigCustom(t *testing.T) {
	certificate, _, bundle := newTestCA(
		t,
		"Credential Trust Configuration CA",
	)

	cfg := CertificateTrustConfig{
		Mode:     TrustModeCustom,
		CABundle: bundle,
	}

	trust, digest, err := cfg.resolve()

	if err != nil {
		t.Fatal(err)
	}

	if digest == ([sha256.Size]byte{}) {
		t.Fatal("custom trust digest is missing")
	}

	roots, err := trust.tlsRoots()

	if err != nil || roots == nil {
		t.Fatal("incorrect custom trust representation")
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal("configured certificate authority rejected")
	}

	_, repeated, err := cfg.resolve()

	if err != nil || repeated != digest {
		t.Fatal("custom trust digest is not deterministic")
	}
}

func TestTrustConfigRejectsInvalidConfigurations(
	t *testing.T,
) {
	_, _, bundle := newTestCA(
		t,
		"Trust Configuration Fixture CA",
	)

	tests := []struct {
		name string
		cfg  CertificateTrustConfig
	}{
		{
			"zero configuration",
			CertificateTrustConfig{},
		},
		{
			"unsupported mode",
			CertificateTrustConfig{
				Mode: "unsupported",
			},
		},
		{
			"system trust contains custom CA",
			CertificateTrustConfig{
				Mode:     TrustModeSystem,
				CABundle: bundle,
			},
		},
		{
			"missing custom CA",
			CertificateTrustConfig{
				Mode: TrustModeCustom,
			},
		},
		{
			"invalid custom CA",
			CertificateTrustConfig{
				Mode: TrustModeCustom,

				CABundle: []byte("invalid"),
			},
		},
		{
			"oversized custom CA bundle",
			CertificateTrustConfig{
				Mode: TrustModeCustom,

				CABundle: make(
					[]byte,
					MaxTrustBundleBytes+1,
				),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			trust, digest, err :=
				tt.cfg.resolve()

			if !errors.Is(
				err,
				ErrInvalidCertificateTrust,
			) {
				t.Fatal("invalid trust configuration accepted")
			}

			if digest != ([sha256.Size]byte{}) {
				t.Fatal("invalid configuration returned a digest")
			}

			if _, err := trust.tlsRoots(); !errors.Is(
				err,
				ErrCertificateTrustUnavailable,
			) {
				t.Fatal("invalid configuration returned usable trust")
			}

			if err := tt.cfg.Validate(); !errors.Is(
				err,
				ErrInvalidCertificateTrust,
			) {
				t.Fatal("invalid trust passed validation")
			}
		})
	}
}

func TestTrustConfigDigestIsolation(t *testing.T) {
	_, _, firstPEM := newTestCA(
		t,
		"First Credential CA",
	)

	_, _, secondPEM := newTestCA(
		t,
		"Second Credential CA",
	)

	firstThenSecond := bytes.Join(
		[][]byte{firstPEM, secondPEM},
		nil,
	)

	secondThenFirst := bytes.Join(
		[][]byte{secondPEM, firstPEM},
		nil,
	)

	formattedFirst := bytes.Join(
		[][]byte{
			[]byte("\n"),
			firstPEM,
		},
		nil,
	)

	configs := []CertificateTrustConfig{
		{
			Mode: TrustModeSystem,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: firstPEM,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: secondPEM,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: firstThenSecond,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: secondThenFirst,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: formattedFirst,
		},
	}

	seen := make(
		map[[sha256.Size]byte]struct{},
	)

	for _, cfg := range configs {
		_, digest, err := cfg.resolve()

		if err != nil {
			t.Fatal(err)
		}

		if _, exists := seen[digest]; exists {
			t.Fatal(
				"distinct trust configurations share a digest",
			)
		}

		seen[digest] = struct{}{}
	}
}

func TestTrustConfigCloneIsolation(t *testing.T) {
	_, _, bundle := newTestCA(
		t,
		"Trust Clone Isolation CA",
	)

	original := CertificateTrustConfig{
		Mode:     TrustModeCustom,
		CABundle: bundle,
	}

	clone := original.clone()

	if !bytes.Equal(
		original.CABundle,
		clone.CABundle,
	) {
		t.Fatal("incorrect certificate trust clone")
	}

	clear(clone.CABundle)

	if err := original.Validate(); err != nil {
		t.Fatal(
			"cloned trust configuration modified original",
		)
	}
}
