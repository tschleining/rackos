package connectors

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/netip"
)

const (
	CredentialKeyBytes = 32

	MaxCredentialPlaintextBytes = 4096

	credentialEnvelopeVersion = byte(1)
	credentialNonceBytes      = 12
	credentialTagBytes        = 16

	credentialEnvelopeOverhead = 1 + credentialNonceBytes + credentialTagBytes

	MaxCredentialEnvelopeBytes = MaxCredentialPlaintextBytes +
		credentialEnvelopeOverhead

	credentialAADDomain = "rackos.connector.credentials"
)

var (
	ErrInvalidCredentialKey = errors.New(
		"invalid connector credential encryption key",
	)

	ErrInvalidCredentialBinding = errors.New(
		"invalid connector credential binding",
	)

	ErrInvalidCredentialPlaintext = errors.New(
		"invalid connector credential plaintext",
	)

	ErrCredentialCipherUnavailable = errors.New(
		"connector credential cipher unavailable",
	)

	ErrCredentialEncryptionFailed = errors.New(
		"connector credential encryption failed",
	)

	ErrCredentialDecryptionFailed = errors.New(
		"connector credential decryption failed",
	)
)

// CredentialBinding identifies the connector and
// security context to which encrypted credential
// material belongs.
//
// Generation identifies the credential material
// generation, not the ordinary connector
// configuration revision.
//
// TrustDigest must identify the explicitly selected
// certificate trust configuration.
//
// The persistent credential subsystem must construct
// and validate this binding from authoritative
// appliance-owned configuration.
type CredentialBinding struct {
	ConnectorID string
	Type        ConnectorType

	Address    netip.Addr
	Port       uint16
	ServerName string

	TrustDigest [sha256.Size]byte

	Generation int64
}

// Validate verifies the structural integrity of
// credential binding information.
//
// Successful validation does not establish persistent
// ownership or destination authorization.
func (binding CredentialBinding) Validate() error {
	if !ValidConnectorID(binding.ConnectorID) {
		return ErrInvalidCredentialBinding
	}

	switch binding.Type {
	case TypeProxmox:

	default:
		return ErrInvalidCredentialBinding
	}

	if !binding.Address.Is4() ||
		!binding.Address.IsPrivate() {
		return ErrInvalidCredentialBinding
	}

	if binding.Port == 0 {
		return ErrInvalidCredentialBinding
	}

	if binding.ServerName != "" &&
		!validServerName(binding.ServerName) {
		return ErrInvalidCredentialBinding
	}

	if binding.TrustDigest == ([sha256.Size]byte{}) {
		return ErrInvalidCredentialBinding
	}

	if binding.Generation < 1 {
		return ErrInvalidCredentialBinding
	}

	return nil
}

// authenticatedData constructs the canonical,
// versioned associated authenticated data.
//
// Length-prefixed variable fields prevent
// ambiguous binding representations.
//
// The encoding is part of the persistent credential
// envelope contract and must remain stable.
func (binding CredentialBinding) authenticatedData() []byte {
	data := make([]byte, 0, 512)

	data = appendCredentialField(
		data,
		credentialAADDomain,
	)

	data = append(
		data,
		credentialEnvelopeVersion,
	)

	data = appendCredentialField(
		data,
		binding.ConnectorID,
	)

	data = appendCredentialField(
		data,
		string(binding.Type),
	)

	address := binding.Address.As4()

	data = append(data, address[:]...)

	data = binary.BigEndian.AppendUint16(
		data,
		binding.Port,
	)

	data = appendCredentialField(
		data,
		binding.ServerName,
	)

	data = append(
		data,
		binding.TrustDigest[:]...,
	)

	data = binary.BigEndian.AppendUint64(
		data,
		uint64(binding.Generation),
	)

	return data
}

func appendCredentialField(
	data []byte,
	value string,
) []byte {
	data = binary.BigEndian.AppendUint32(
		data,
		uint32(len(value)),
	)

	return append(data, value...)
}

// CredentialCipher provides authenticated
// encryption for connector credential material.
//
// The cipher does not manage encryption key
// persistence or credential storage.
//
// The zero value is unavailable.
//
// Constructed ciphers are immutable and may be
// reused for independent credential operations.
type CredentialCipher struct {
	aead cipher.AEAD
}

// NewCredentialCipher constructs an AES-256-GCM
// credential cipher.
//
// The caller remains responsible for obtaining
// and protecting the encryption key.
//
// This function must not be used with
// passwords or other low-entropy key material.
func NewCredentialCipher(
	key []byte,
) (*CredentialCipher, error) {
	if len(key) != CredentialKeyBytes {
		return nil, ErrInvalidCredentialKey
	}

	block, err := aes.NewCipher(key)

	if err != nil {
		return nil, ErrInvalidCredentialKey
	}

	aead, err := cipher.NewGCM(block)

	if err != nil {
		return nil, ErrCredentialCipherUnavailable
	}

	if aead.NonceSize() != credentialNonceBytes ||
		aead.Overhead() != credentialTagBytes {
		return nil, ErrCredentialCipherUnavailable
	}

	return &CredentialCipher{
		aead: aead,
	}, nil
}

// Seal encrypts and authenticates credential
// material for the supplied binding.
//
// Each operation generates an independent
// cryptographically random nonce.
//
// The returned envelope contains:
//
//	version || nonce || ciphertext || tag
//
// The caller retains ownership of the plaintext.
func (credentials *CredentialCipher) Seal(
	binding CredentialBinding,
	plaintext []byte,
) ([]byte, error) {
	if credentials == nil ||
		credentials.aead == nil {
		return nil, ErrCredentialCipherUnavailable
	}

	if err := binding.Validate(); err != nil {
		return nil, err
	}

	if len(plaintext) == 0 ||
		len(plaintext) > MaxCredentialPlaintextBytes {
		return nil, ErrInvalidCredentialPlaintext
	}

	var nonce [credentialNonceBytes]byte

	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, ErrCredentialEncryptionFailed
	}

	envelope := make(
		[]byte,
		0,
		len(plaintext)+credentialEnvelopeOverhead,
	)

	envelope = append(
		envelope,
		credentialEnvelopeVersion,
	)

	envelope = append(
		envelope,
		nonce[:]...,
	)

	envelope = credentials.aead.Seal(
		envelope,
		nonce[:],
		plaintext,
		binding.authenticatedData(),
	)

	return envelope, nil
}

// Open authenticates and decrypts a credential
// envelope for the supplied binding.
//
// Modified, unsupported, truncated, oversized,
// or incorrectly bound envelopes are rejected.
//
// Failed operations never return plaintext.
//
// The caller owns the returned plaintext and
// should minimize its lifetime in memory.
func (credentials *CredentialCipher) Open(
	binding CredentialBinding,
	envelope []byte,
) ([]byte, error) {
	if credentials == nil ||
		credentials.aead == nil {
		return nil, ErrCredentialCipherUnavailable
	}

	if err := binding.Validate(); err != nil {
		return nil, err
	}

	if len(envelope) <= credentialEnvelopeOverhead ||
		len(envelope) > MaxCredentialEnvelopeBytes {
		return nil, ErrCredentialDecryptionFailed
	}

	if envelope[0] != credentialEnvelopeVersion {
		return nil, ErrCredentialDecryptionFailed
	}

	nonceEnd := 1 + credentialNonceBytes

	nonce := envelope[1:nonceEnd]

	ciphertext := envelope[nonceEnd:]

	plaintext, err := credentials.aead.Open(
		nil,
		nonce,
		ciphertext,
		binding.authenticatedData(),
	)

	if err != nil {
		return nil, ErrCredentialDecryptionFailed
	}

	if len(plaintext) == 0 ||
		len(plaintext) > MaxCredentialPlaintextBytes {
		clear(plaintext)

		return nil, ErrCredentialDecryptionFailed
	}

	return plaintext, nil
}
