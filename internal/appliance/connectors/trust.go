package connectors

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
)

const (
	MaxTrustBundleBytes  = 256 * 1024
	MaxTrustCertificates = 32
)

var (
	ErrInvalidCertificateTrust = errors.New(
		"invalid connector certificate trust",
	)

	ErrCertificateTrustUnavailable = errors.New(
		"connector certificate trust unavailable",
	)
)

type trustMode uint8

const (
	trustModeSystem trustMode = iota + 1
	trustModeCustom
)

// CertificateTrust represents an immutable
// connector certificate trust configuration.
//
// The zero value is intentionally unavailable.
//
// System trust and custom certificate trust
// must be selected explicitly.
type CertificateTrust struct {
	mode  trustMode
	roots *x509.CertPool
}

// NewSystemCertificateTrust selects the
// appliance's operating system certificate
// trust.
//
// System trust availability is verified
// during TLS negotiation.
func NewSystemCertificateTrust() CertificateTrust {
	return CertificateTrust{
		mode: trustModeSystem,
	}
}

// NewCustomCertificateTrust constructs an
// exclusive certificate trust pool from
// explicitly supplied PEM CA certificates.
//
// Custom trust does not inherit system roots.
//
// Invalid input never produces a partially
// usable certificate trust configuration.
func NewCustomCertificateTrust(
	bundle []byte,
) (CertificateTrust, error) {
	if len(bundle) == 0 ||
		len(bundle) > MaxTrustBundleBytes {
		return CertificateTrust{},
			ErrInvalidCertificateTrust
	}

	remaining := trimPEMWhitespace(bundle)

	roots := x509.NewCertPool()

	seen := make(
		map[[sha256.Size]byte]struct{},
	)

	count := 0

	for len(remaining) > 0 {
		if count >= MaxTrustCertificates {
			return CertificateTrust{},
				ErrInvalidCertificateTrust
		}

		block, rest, err :=
			decodeTrustCertificate(remaining)

		if err != nil {
			return CertificateTrust{}, err
		}

		certificate, err :=
			x509.ParseCertificate(block.Bytes)

		if err != nil {
			return CertificateTrust{},
				ErrInvalidCertificateTrust
		}

		if !certificate.BasicConstraintsValid ||
			!certificate.IsCA {
			return CertificateTrust{},
				ErrInvalidCertificateTrust
		}

		if certificate.KeyUsage != 0 &&
			certificate.KeyUsage&
				x509.KeyUsageCertSign == 0 {
			return CertificateTrust{},
				ErrInvalidCertificateTrust
		}

		fingerprint := sha256.Sum256(
			certificate.Raw,
		)

		if _, exists := seen[fingerprint]; exists {
			return CertificateTrust{},
				ErrInvalidCertificateTrust
		}

		seen[fingerprint] = struct{}{}

		roots.AddCert(certificate)

		count++

		remaining = trimPEMWhitespace(rest)
	}

	if count == 0 {
		return CertificateTrust{},
			ErrInvalidCertificateTrust
	}

	return CertificateTrust{
		mode:  trustModeCustom,
		roots: roots,
	}, nil
}

func trimPEMWhitespace(value []byte) []byte {
	return bytes.Trim(
		value,
		" \t\r\n",
	)
}

// decodeTrustCertificate consumes exactly one
// certificate PEM block.
//
// Unlike unrestricted pem.Decode usage, this
// function rejects unexpected leading data,
// nested blocks, unsupported PEM types, and
// malformed blocks rather than skipping them.
func decodeTrustCertificate(
	value []byte,
) (*pem.Block, []byte, error) {
	const begin = "-----BEGIN CERTIFICATE-----"
	const end = "-----END CERTIFICATE-----"

	if !bytes.HasPrefix(
		value,
		[]byte(begin+"\n"),
	) && !bytes.HasPrefix(
		value,
		[]byte(begin+"\r\n"),
	) {
		return nil, nil,
			ErrInvalidCertificateTrust
	}

	endIndex := bytes.Index(
		value,
		[]byte("\n"+end),
	)

	if endIndex < 0 {
		return nil, nil,
			ErrInvalidCertificateTrust
	}

	blockEnd := endIndex + 1 + len(end)

	blockData := value[:blockEnd]
	rest := value[blockEnd:]

	// A second BEGIN marker before the END
	// marker indicates a malformed or nested
	// certificate block.
	if bytes.Contains(
		blockData[len(begin):],
		[]byte("-----BEGIN"),
	) {
		return nil, nil,
			ErrInvalidCertificateTrust
	}

	// The END marker must terminate its line.
	if len(rest) > 0 &&
		rest[0] != '\n' &&
		rest[0] != '\r' {
		return nil, nil,
			ErrInvalidCertificateTrust
	}

	block, remainder := pem.Decode(blockData)

	if block == nil ||
		block.Type != "CERTIFICATE" ||
		len(block.Headers) != 0 ||
		len(remainder) != 0 {
		return nil, nil,
			ErrInvalidCertificateTrust
	}

	return block, rest, nil
}

// tlsRoots supplies certificate authorities
// for a single TLS configuration.
//
// A nil pool selects system trust.
//
// Custom pools are cloned so a caller cannot
// mutate the original trust configuration.
func (trust CertificateTrust) tlsRoots() (
	*x509.CertPool,
	error,
) {
	switch trust.mode {
	case trustModeSystem:
		if trust.roots != nil {
			return nil,
				ErrCertificateTrustUnavailable
		}

		return nil, nil

	case trustModeCustom:
		if trust.roots == nil {
			return nil,
				ErrCertificateTrustUnavailable
		}

		return trust.roots.Clone(), nil

	default:
		return nil,
			ErrCertificateTrustUnavailable
	}
}
