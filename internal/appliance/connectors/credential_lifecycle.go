package connectors

import (
	"crypto/sha256"
	"errors"
	"math"
)

const MaxCredentialEncryptionReservations int64 = 1 << 20

var (
	ErrInvalidCredentialKeyMetadata = errors.New(
		"invalid connector credential key metadata",
	)

	ErrCredentialKeyStateInconsistent = errors.New(
		"inconsistent connector credential key state",
	)

	ErrCredentialEncryptionBudgetExhausted = errors.New(
		"connector credential encryption budget exhausted",
	)

	ErrInvalidCredentialGeneration = errors.New(
		"invalid connector credential generation",
	)

	ErrCredentialGenerationExhausted = errors.New(
		"connector credential generation exhausted",
	)
)

// CredentialKeyMetadata represents authoritative
// persistent appliance encryption key metadata.
//
// EncryptionReservations counts reserved encryption
// operations, including operations that subsequently
// fail or are abandoned.
//
// The counter must never decrease while the same
// encryption key remains active.
type CredentialKeyMetadata struct {
	Fingerprint [sha256.Size]byte

	EncryptionReservations int64
}

func (metadata CredentialKeyMetadata) Validate() error {
	if metadata.Fingerprint == ([sha256.Size]byte{}) {
		return ErrInvalidCredentialKeyMetadata
	}

	if metadata.EncryptionReservations < 0 ||
		metadata.EncryptionReservations >
			MaxCredentialEncryptionReservations {
		return ErrInvalidCredentialKeyMetadata
	}

	return nil
}

// NewCredentialKeyMetadata constructs metadata for
// a newly initialized appliance encryption key.
//
// This must only be called following explicitly
// authorized key initialization.
//
// It must never be used to reset existing usage
// accounting or adopt an unassociated key.
func NewCredentialKeyMetadata(
	key LoadedCredentialKey,
) (CredentialKeyMetadata, error) {
	if _, err := NewCredentialProtector(
		key,
		key.Fingerprint,
	); err != nil {
		return CredentialKeyMetadata{}, err
	}

	return CredentialKeyMetadata{
		Fingerprint: key.Fingerprint,

		EncryptionReservations: 0,
	}, nil
}

// Protector verifies the loaded encryption key
// against authoritative persistent metadata.
//
// Exhausting the encryption budget does not prevent
// authenticated decryption of existing records.
func (metadata CredentialKeyMetadata) Protector(
	key LoadedCredentialKey,
) (*CredentialProtector, error) {
	if err := metadata.Validate(); err != nil {
		return nil, err
	}

	return NewCredentialProtector(
		key,
		metadata.Fingerprint,
	)
}

// ReserveEncryption calculates the next encryption
// usage accounting state.
//
// This function does not perform encryption or
// persist a reservation.
//
// The repository must atomically persist and commit
// the returned accounting state before encryption.
//
// A reservation must never be refunded.
func (metadata CredentialKeyMetadata) ReserveEncryption() (
	CredentialKeyMetadata,
	error,
) {
	if err := metadata.Validate(); err != nil {
		return CredentialKeyMetadata{}, err
	}

	if metadata.EncryptionReservations >=
		MaxCredentialEncryptionReservations {
		return CredentialKeyMetadata{},
			ErrCredentialEncryptionBudgetExhausted
	}

	metadata.EncryptionReservations++

	return metadata, nil
}

// RemainingEncryptionReservations returns the
// remaining encryption operation budget.
func (metadata CredentialKeyMetadata) RemainingEncryptionReservations() (
	int64,
	error,
) {
	if err := metadata.Validate(); err != nil {
		return 0, err
	}

	return MaxCredentialEncryptionReservations -
		metadata.EncryptionReservations, nil
}

// CredentialKeyStorageState describes whether
// the designated key directory exists.
//
// An existing directory is not necessarily usable.
// Loading must independently validate its contents,
// ownership, permissions, and key fingerprint.
type CredentialKeyStorageState uint8

const (
	CredentialKeyStorageUnknown CredentialKeyStorageState = iota

	CredentialKeyStorageAbsent

	CredentialKeyStoragePresent
)

// CredentialKeyAction identifies the permissible
// next key lifecycle operation.
//
// Initialization eligibility is not authorization
// to create key material automatically.
type CredentialKeyAction uint8

const (
	CredentialKeyActionBlocked CredentialKeyAction = iota

	CredentialKeyActionInitializationEligible

	CredentialKeyActionLoadRequired
)

// PlanCredentialKeyStartup evaluates persistent
// metadata and observed filesystem state.
//
// credentialHistoryCount counts persistent connector
// identities with a positive credential generation,
// including identities whose credential material
// may no longer be available.
//
// Inputs must originate from authoritative database
// state and trusted filesystem inspection.
//
// This function performs no filesystem or database
// operations.
func PlanCredentialKeyStartup(
	metadata *CredentialKeyMetadata,
	credentialHistoryCount int64,
	storage CredentialKeyStorageState,
) (CredentialKeyAction, error) {
	if credentialHistoryCount < 0 {
		return CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent
	}

	switch storage {
	case CredentialKeyStorageAbsent,
		CredentialKeyStoragePresent:

	default:
		return CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable
	}

	if metadata == nil {
		if credentialHistoryCount != 0 ||
			storage != CredentialKeyStorageAbsent {
			return CredentialKeyActionBlocked,
				ErrCredentialKeyStateInconsistent
		}

		return CredentialKeyActionInitializationEligible,
			nil
	}

	if err := metadata.Validate(); err != nil {
		return CredentialKeyActionBlocked, err
	}

	if storage != CredentialKeyStoragePresent {
		return CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable
	}

	if credentialHistoryCount >
		metadata.EncryptionReservations {
		return CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent
	}

	return CredentialKeyActionLoadRequired, nil
}

// NextCredentialGeneration calculates the next
// credential material generation.
//
// Zero represents an identity that has never
// been provisioned with credential material.
//
// Positive generations must never be reset when
// credentials are removed or replaced.
//
// Persistent generation advancement must be
// enforced transactionally.
func NextCredentialGeneration(
	current int64,
) (int64, error) {
	if current < 0 {
		return 0, ErrInvalidCredentialGeneration
	}

	if current == math.MaxInt64 {
		return 0, ErrCredentialGenerationExhausted
	}

	return current + 1, nil
}
