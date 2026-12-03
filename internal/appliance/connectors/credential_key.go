package connectors

import (
	"bytes"
	"crypto/sha256"
	"errors"
)

const (
	CredentialKeyDirectory = "connector-secrets"
	CredentialKeyFilename  = "credential.key"
)

var (
	ErrCredentialKeyUnavailable = errors.New(
		"connector credential key unavailable",
	)

	ErrCredentialKeyUnsafe = errors.New(
		"unsafe connector credential key storage",
	)

	ErrCredentialKeyInitializationBlocked = errors.New(
		"connector credential key initialization blocked",
	)

	ErrCredentialKeyInitializationFailed = errors.New(
		"connector credential key initialization failed",
	)
)

// LoadedCredentialKey contains an initialized
// credential cipher and its key fingerprint.
//
// Raw encryption key material is not returned
// to the caller.
//
// The fingerprint will allow persistent storage
// to verify that the expected appliance key
// was loaded.
type LoadedCredentialKey struct {
	Cipher      *CredentialCipher
	Fingerprint [sha256.Size]byte
}

func loadCredentialKeyMaterial(
	key []byte,
) (LoadedCredentialKey, error) {
	var zero [CredentialKeyBytes]byte

	if len(key) != CredentialKeyBytes ||
		bytes.Equal(key, zero[:]) {
		return LoadedCredentialKey{},
			ErrInvalidCredentialKey
	}

	credentials, err := NewCredentialCipher(key)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	return LoadedCredentialKey{
		Cipher: credentials,

		Fingerprint: sha256.Sum256(key),
	}, nil
}
