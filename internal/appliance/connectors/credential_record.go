package connectors

import (
	"crypto/sha256"
	"errors"
)

var (
	ErrCredentialKeyMismatch = errors.New(
		"connector credential encryption key mismatch",
	)

	ErrInvalidProtectedCredential = errors.New(
		"invalid protected connector credential",
	)

	ErrCredentialGenerationMismatch = errors.New(
		"connector credential generation mismatch",
	)

	ErrCredentialRecordInconsistent = errors.New(
		"inconsistent connector credential record",
	)
)

// ProtectedCredentialRecord represents encrypted
// connector credential material and its associated
// certificate trust configuration.
//
// This is an internal persistence representation,
// not a management API response model.
//
// The credential generation must match authoritative
// connector security metadata.
type ProtectedCredentialRecord struct {
	ConnectorID string
	Generation  int64

	Trust CertificateTrustConfig

	Envelope []byte `json:"-"`
}

// OpenedCredential contains authenticated credential
// material and the certificate trust configuration
// bound to that material.
//
// Callers must minimize plaintext lifetime and must
// never serialize or log this representation.
type OpenedCredential struct {
	Plaintext []byte `json:"-"`

	Trust CertificateTrust `json:"-"`
}

// CredentialProtector binds protected credential
// operations to a verified appliance encryption key.
//
// Construction requires the expected key fingerprint
// from authoritative persistent appliance metadata.
//
// The zero value is unavailable.
type CredentialProtector struct {
	cipher *CredentialCipher
}

// NewCredentialProtector verifies that the loaded
// appliance credential key matches the expected
// persistent key fingerprint.
//
// A missing or mismatched fingerprint never causes
// automatic key initialization or replacement.
func NewCredentialProtector(
	key LoadedCredentialKey,
	expectedFingerprint [sha256.Size]byte,
) (*CredentialProtector, error) {
	if key.Cipher == nil ||
		key.Cipher.aead == nil {
		return nil,
			ErrCredentialCipherUnavailable
	}

	var zero [sha256.Size]byte

	if key.Fingerprint == zero ||
		expectedFingerprint == zero ||
		key.Fingerprint != expectedFingerprint {
		return nil, ErrCredentialKeyMismatch
	}

	return &CredentialProtector{
		cipher: key.Cipher,
	}, nil
}

// credentialBindingForConnector constructs the
// authenticated security binding from authoritative
// connector configuration.
//
// The supplied generation must originate from
// appliance-owned credential lifecycle metadata.
func credentialBindingForConnector(
	connector Connector,
	generation int64,
	digest [sha256.Size]byte,
) CredentialBinding {
	return CredentialBinding{
		ConnectorID: connector.ID,

		Type: connector.Config.Type,

		Address:    connector.Config.Address,
		Port:       connector.Config.Port,
		ServerName: connector.Config.ServerName,

		TrustDigest: digest,

		Generation: generation,
	}
}

// Protect validates and encrypts credential material
// for a connector and explicit credential generation.
//
// The caller must reserve the generation and encryption
// operation through the persistent lifecycle before
// invoking this operation in production.
//
// Protect does not persist the returned record or
// modify connector configuration.
func (protector *CredentialProtector) Protect(
	connector Connector,
	generation int64,
	trustConfig CertificateTrustConfig,
	plaintext []byte,
) (ProtectedCredentialRecord, error) {
	if protector == nil ||
		protector.cipher == nil {
		return ProtectedCredentialRecord{},
			ErrCredentialCipherUnavailable
	}

	if err := connector.Validate(); err != nil {
		return ProtectedCredentialRecord{},
			ErrInvalidProtectedCredential
	}

	if generation < 1 {
		return ProtectedCredentialRecord{},
			ErrCredentialGenerationMismatch
	}

	if len(plaintext) == 0 ||
		len(plaintext) > MaxCredentialPlaintextBytes {
		return ProtectedCredentialRecord{},
			ErrInvalidCredentialPlaintext
	}

	// Bound the configuration before copying
	// caller-owned certificate material.
	if len(trustConfig.CABundle) >
		MaxTrustBundleBytes {
		return ProtectedCredentialRecord{},
			ErrInvalidCertificateTrust
	}

	trustConfig = trustConfig.clone()

	_, digest, err := trustConfig.resolve()

	if err != nil {
		return ProtectedCredentialRecord{}, err
	}

	binding := credentialBindingForConnector(
		connector,
		generation,
		digest,
	)

	envelope, err := protector.cipher.Seal(
		binding,
		plaintext,
	)

	if err != nil {
		return ProtectedCredentialRecord{}, err
	}

	return ProtectedCredentialRecord{
		ConnectorID: connector.ID,
		Generation:  generation,

		Trust: trustConfig,

		Envelope: envelope,
	}, nil
}

// Open authenticates a protected credential record
// against the current authoritative connector
// configuration and credential generation.
//
// The expected generation must not be obtained
// solely from the supplied encrypted record.
//
// Both plaintext and trust are withheld until
// the complete security binding authenticates.
func (protector *CredentialProtector) Open(
	connector Connector,
	expectedGeneration int64,
	record ProtectedCredentialRecord,
) (OpenedCredential, error) {
	if protector == nil ||
		protector.cipher == nil {
		return OpenedCredential{},
			ErrCredentialCipherUnavailable
	}

	if err := connector.Validate(); err != nil {
		return OpenedCredential{},
			ErrInvalidProtectedCredential
	}

	if record.ConnectorID != connector.ID {
		return OpenedCredential{},
			ErrInvalidProtectedCredential
	}

	if expectedGeneration < 1 ||
		record.Generation != expectedGeneration {
		return OpenedCredential{},
			ErrCredentialGenerationMismatch
	}

	if len(record.Envelope) <=
		credentialEnvelopeOverhead ||
		len(record.Envelope) >
			MaxCredentialEnvelopeBytes {
		return OpenedCredential{},
			ErrCredentialDecryptionFailed
	}

	trust, digest, err := record.Trust.resolve()

	if err != nil {
		return OpenedCredential{}, err
	}

	binding := credentialBindingForConnector(
		connector,
		expectedGeneration,
		digest,
	)

	plaintext, err := protector.cipher.Open(
		binding,
		record.Envelope,
	)

	if err != nil {
		return OpenedCredential{}, err
	}

	return OpenedCredential{
		Plaintext: plaintext,

		Trust: trust,
	}, nil
}

// OpenCurrent authenticates a credential record against
// authoritative connector security metadata.
//
// Credential presence, connector identity, generation,
// destination configuration, and certificate trust must
// all agree before credential material is returned.
//
// The caller must obtain state and record from a
// consistent persistent database observation.
func (protector *CredentialProtector) OpenCurrent(
	state ConnectorCredentialState,
	record *ProtectedCredentialRecord,
) (OpenedCredential, error) {
	if err := state.Validate(); err != nil {
		return OpenedCredential{}, err
	}

	if !state.Provisioned {
		if record != nil {
			return OpenedCredential{},
				ErrCredentialRecordInconsistent
		}

		return OpenedCredential{},
			ErrConnectorCredentialRequired
	}

	if record == nil {
		return OpenedCredential{},
			ErrCredentialRecordInconsistent
	}

	return protector.Open(
		state.Connector,
		state.Generation,
		*record,
	)
}
