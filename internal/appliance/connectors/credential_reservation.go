package connectors

import (
	"context"
	"crypto/sha256"
)

// LoadProtector loads the existing filesystem key
// and verifies its authoritative database association.
//
// Loading never initializes or repairs key storage.
//
// Encryption budget exhaustion does not prevent
// loading a protector for authenticated decryption.
func (repository *CredentialKeyRepository) LoadProtector(
	ctx context.Context,
) (*CredentialProtector, error) {
	_, protector, err := repository.load(ctx)

	return protector, err
}

func (repository *CredentialKeyRepository) load(
	ctx context.Context,
) (CredentialKeyMetadata, *CredentialProtector, error) {
	if err := ctx.Err(); err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	if repository == nil || repository.db == nil {
		return CredentialKeyMetadata{}, nil,
			ErrCredentialKeyRepositoryUnavailable
	}

	state, err := readPersistedCredentialKeyState(
		ctx,
		repository.db,
	)

	if err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	if !state.started {
		return CredentialKeyMetadata{}, nil,
			ErrCredentialKeyUnavailable
	}

	if state.metadata == nil {
		return CredentialKeyMetadata{}, nil,
			ErrCredentialKeyInitializationBlocked
	}

	storage, err := InspectCredentialKeyStorage(
		state.dataDir,
	)

	if err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	action, err := PlanCredentialKeyStartup(
		state.metadata,
		state.historyCount,
		storage,
	)

	if err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	if action != CredentialKeyActionLoadRequired {
		return CredentialKeyMetadata{}, nil,
			ErrCredentialKeyStateInconsistent
	}

	key, err := LoadCredentialKey(state.dataDir)

	if err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	protector, err := state.metadata.Protector(key)

	if err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	if err := ctx.Err(); err != nil {
		return CredentialKeyMetadata{}, nil, err
	}

	return *state.metadata, protector, nil
}

// reserveEncryption durably consumes one encryption
// operation for the expected appliance key.
//
// No encryption may occur unless this operation
// returns successfully.
//
// Reservations are never refunded.
func (repository *CredentialKeyRepository) reserveEncryption(
	ctx context.Context,
	expectedFingerprint [sha256.Size]byte,
) error {
	tx, err := repository.beginDurableTransaction(ctx)

	if err != nil {
		return err
	}

	defer tx.Rollback()

	state, err := readPersistedCredentialKeyState(
		ctx,
		tx,
	)

	if err != nil {
		return err
	}

	if !state.started || state.metadata == nil {
		return ErrCredentialKeyUnavailable
	}

	if state.metadata.Fingerprint != expectedFingerprint {
		return ErrCredentialKeyMismatch
	}

	next, err := state.metadata.ReserveEncryption()

	if err != nil {
		return err
	}

	// Compare-and-update against the observed
	// fingerprint and reservation high-water mark.
	result, err := tx.ExecContext(ctx, `
		UPDATE connector_key_metadata
		SET encryption_reservations = ?
		WHERE id = 1
			AND fingerprint = ?
			AND encryption_reservations = ?
			AND encryption_reservations < ?
	`,
		next.EncryptionReservations,
		expectedFingerprint[:],
		state.metadata.EncryptionReservations,
		MaxCredentialEncryptionReservations,
	)

	if err := requireCredentialRepositoryWrite(
		ctx,
		result,
		err,
	); err != nil {
		return err
	}

	// An ambiguous or failed commit does not
	// authorize encryption.
	if err := tx.Commit(); err != nil {
		return credentialRepositoryError(ctx)
	}

	// A canceled operation may consume a
	// reservation without performing encryption.
	return ctx.Err()
}

// Protect creates a protected credential record
// after verifying the appliance key association
// and durably reserving one encryption operation.
//
// The caller remains responsible for administrative
// authorization, connector revision ownership, and
// authoritative credential generation assignment.
//
// This operation must run outside the eventual
// credential replacement database transaction.
func (repository *CredentialKeyRepository) Protect(
	ctx context.Context,
	connector Connector,
	generation int64,
	trust CertificateTrustConfig,
	plaintext []byte,
) (ProtectedCredentialRecord, error) {
	if err := ctx.Err(); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	// Reject structurally invalid requests before
	// consuming the appliance encryption budget.
	if err := connector.Validate(); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	if generation < 1 ||
		len(plaintext) == 0 ||
		len(plaintext) > MaxCredentialPlaintextBytes {
		return ProtectedCredentialRecord{},
			ErrInvalidProtectedCredential
	}

	if err := trust.Validate(); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	metadata, protector, err := repository.load(ctx)

	if err != nil {
		return ProtectedCredentialRecord{}, err
	}

	if err := repository.reserveEncryption(
		ctx,
		metadata.Fingerprint,
	); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	if err := ctx.Err(); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	record, err := protector.Protect(
		connector,
		generation,
		trust,
		plaintext,
	)

	if err != nil {
		return ProtectedCredentialRecord{}, err
	}

	if err := ctx.Err(); err != nil {
		return ProtectedCredentialRecord{}, err
	}

	return record, nil
}
