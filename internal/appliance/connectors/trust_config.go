package connectors

import (
	"bytes"
	"crypto/sha256"
)

type CertificateTrustMode string

const (
	TrustModeSystem CertificateTrustMode = "system"
	TrustModeCustom CertificateTrustMode = "custom"
)

const trustDigestDomain = "rackos.connector.certificate-trust.v1\x00"

// CertificateTrustConfig represents certificate
// trust configuration suitable for persistence.
//
// Custom CA bundles contain public certificates,
// not private signing keys.
//
// Management responses must use dedicated
// nonsecret response representations rather
// than serialize persistent trust records.
type CertificateTrustConfig struct {
	Mode CertificateTrustMode

	CABundle []byte `json:"-"`
}

// clone returns an independent copy of the
// certificate trust configuration.
func (cfg CertificateTrustConfig) clone() CertificateTrustConfig {
	return CertificateTrustConfig{
		Mode:     cfg.Mode,
		CABundle: bytes.Clone(cfg.CABundle),
	}
}

// resolve validates the trust configuration,
// constructs certificate trust, and derives
// its deterministic security binding digest.
//
// The digest binds the explicit trust mode
// and exact configured CA bundle bytes.
//
// Callers must not modify the configuration
// concurrently with resolution.
func (cfg CertificateTrustConfig) resolve() (
	CertificateTrust,
	[sha256.Size]byte,
	error,
) {
	var zero [sha256.Size]byte

	switch cfg.Mode {
	case TrustModeSystem:
		if len(cfg.CABundle) != 0 {
			return CertificateTrust{},
				zero,
				ErrInvalidCertificateTrust
		}

		digest := sha256.Sum256(
			[]byte(
				trustDigestDomain + "system",
			),
		)

		return NewSystemCertificateTrust(),
			digest,
			nil

	case TrustModeCustom:
		trust, err := NewCustomCertificateTrust(
			cfg.CABundle,
		)

		if err != nil {
			return CertificateTrust{},
				zero,
				err
		}

		hash := sha256.New()

		_, _ = hash.Write(
			[]byte(
				trustDigestDomain + "custom\x00",
			),
		)

		_, _ = hash.Write(cfg.CABundle)

		var digest [sha256.Size]byte

		copy(digest[:], hash.Sum(nil))

		return trust, digest, nil

	default:
		return CertificateTrust{},
			zero,
			ErrInvalidCertificateTrust
	}
}

// Validate verifies that the configured trust
// mode and certificate material are compatible.
//
// This does not authenticate a remote server.
func (cfg CertificateTrustConfig) Validate() error {
	_, _, err := cfg.resolve()

	return err
}
