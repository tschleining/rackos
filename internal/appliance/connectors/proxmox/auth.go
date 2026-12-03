package proxmox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	MaxUsernameBytes  = 128
	MaxRealmBytes     = 64
	MaxTokenNameBytes = 64

	MaxTokenIDBytes = MaxUsernameBytes +
		MaxRealmBytes +
		MaxTokenNameBytes + 2

	TokenSecretBytes = 36

	credentialVersion = byte(1)

	MaxEncodedCredentialBytes = 1 + MaxTokenIDBytes + 1 + TokenSecretBytes

	authorizationPrefix = "PVEAPIToken="
)

var (
	ErrInvalidCredential = errors.New(
		"invalid Proxmox API token credential",
	)

	ErrInvalidCredentialEncoding = errors.New(
		"invalid Proxmox credential encoding",
	)

	ErrCredentialSerializationProhibited = errors.New(
		"Proxmox credential serialization prohibited",
	)
)

// Credential represents a validated Proxmox API token.
//
// Credential fields remain private to prevent accidental
// exposure through ordinary field access or serialization.
//
// Credentials must not be logged or returned through
// management API responses.
//
// The zero value is invalid.
type Credential struct {
	tokenID string
	secret  string
}

// NewCredential validates a complete Proxmox token ID
// and its corresponding token secret.
//
// Inputs are not trimmed, normalized, or otherwise
// modified.
//
// Successful construction validates credential syntax,
// not remote authentication or effective permissions.
func NewCredential(
	tokenID string,
	secret string,
) (Credential, error) {
	if !validTokenID(tokenID) ||
		!validTokenSecret(secret) {
		return Credential{}, ErrInvalidCredential
	}

	return Credential{
		tokenID: tokenID,
		secret:  secret,
	}, nil
}

func validTokenID(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxTokenIDBytes {
		return false
	}

	userRealm, tokenName, found :=
		strings.Cut(value, "!")

	if !found {
		return false
	}

	username, realm, found :=
		strings.Cut(userRealm, "@")

	if !found {
		return false
	}

	return validIdentifier(username, MaxUsernameBytes) &&
		validIdentifier(realm, MaxRealmBytes) &&
		validIdentifier(tokenName, MaxTokenNameBytes)
}

// validIdentifier implements the initial restricted
// RackOS identifier policy.
//
// Delimiters, whitespace, control characters, and
// non-ASCII characters are prohibited.
func validIdentifier(
	value string,
	maximum int,
) bool {
	if len(value) == 0 ||
		len(value) > maximum {
		return false
	}

	for index := 0; index < len(value); index++ {
		character := value[index]

		switch {
		case character >= 'a' && character <= 'z':
		case character >= 'A' && character <= 'Z':
		case character >= '0' && character <= '9':
		case character == '-':
		case character == '_':
		case character == '.':
		default:
			return false
		}
	}

	return true
}

// validTokenSecret accepts a canonical lowercase
// UUID-shaped token secret.
//
// The nil UUID is prohibited.
//
// RackOS does not infer token permissions or
// cryptographic strength from UUID syntax.
func validTokenSecret(value string) bool {
	if len(value) != TokenSecretBytes {
		return false
	}

	nonzero := false

	for index := 0; index < len(value); index++ {
		character := value[index]

		switch index {
		case 8, 13, 18, 23:
			if character != '-' {
				return false
			}

		default:
			switch {
			case character >= '0' && character <= '9':
			case character >= 'a' && character <= 'f':
			default:
				return false
			}

			if character != '0' {
				nonzero = true
			}
		}
	}

	return nonzero
}

// Validate checks the credential's structural
// integrity without contacting Proxmox.
func (credential Credential) Validate() error {
	if !validTokenID(credential.tokenID) ||
		!validTokenSecret(credential.secret) {
		return ErrInvalidCredential
	}

	return nil
}

// authorizationValue constructs the Proxmox
// authorization header value.
//
// Only the platform-specific API client should
// consume this representation.
func (credential Credential) authorizationValue() (
	string,
	error,
) {
	if err := credential.Validate(); err != nil {
		return "", err
	}

	return authorizationPrefix +
		credential.tokenID +
		"=" +
		credential.secret, nil
}

// EncodeCredential serializes credential material
// for authenticated encryption.
//
// Binary format:
//
//	version || token ID || '=' || token secret
//
// The returned bytes contain plaintext credential
// material and must never be persisted directly.
//
// The caller owns the returned buffer and should
// clear it when no longer required.
func EncodeCredential(
	credential Credential,
) ([]byte, error) {
	if err := credential.Validate(); err != nil {
		return nil, err
	}

	encoded := make(
		[]byte,
		0,
		1+len(credential.tokenID)+1+
			len(credential.secret),
	)

	encoded = append(
		encoded,
		credentialVersion,
	)

	encoded = append(
		encoded,
		credential.tokenID...,
	)

	encoded = append(encoded, '=')

	encoded = append(
		encoded,
		credential.secret...,
	)

	return encoded, nil
}

// DecodeCredential reconstructs a credential from
// authenticated decrypted credential material.
//
// Unsupported versions, malformed fields, and
// oversized encodings are rejected.
//
// Decoding does not independently authenticate
// encrypted credential envelopes.
func DecodeCredential(
	encoded []byte,
) (Credential, error) {
	if len(encoded) < 2 ||
		len(encoded) > MaxEncodedCredentialBytes {
		return Credential{},
			ErrInvalidCredentialEncoding
	}

	if encoded[0] != credentialVersion {
		return Credential{},
			ErrInvalidCredentialEncoding
	}

	tokenID, secret, found :=
		bytes.Cut(encoded[1:], []byte("="))

	if !found {
		return Credential{},
			ErrInvalidCredentialEncoding
	}

	credential, err := NewCredential(
		string(tokenID),
		string(secret),
	)

	if err != nil {
		return Credential{},
			ErrInvalidCredentialEncoding
	}

	return credential, nil
}

// Format redacts credentials from ordinary fmt-based
// diagnostic formatting.
//
// This is defense in depth, not permission to log
// credential objects.
func (credential Credential) Format(
	state fmt.State,
	verb rune,
) {
	_, _ = io.WriteString(
		state,
		"[REDACTED PROXMOX CREDENTIAL]",
	)
}

// MarshalJSON deliberately prohibits JSON serialization
// of credential objects.
//
// EncodeCredential is the explicit serialization
// boundary for authenticated encryption.
func (credential Credential) MarshalJSON() (
	[]byte,
	error,
) {
	return nil,
		ErrCredentialSerializationProhibited
}
