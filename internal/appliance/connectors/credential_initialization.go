package connectors

import "context"

// Initialize explicitly initializes the credential
// encryption subsystem for the first time.
//
// This operation must only be invoked by a trusted
// appliance initialization workflow.
//
// It never repairs, replaces, or adopts existing
// unassociated key material.
func (repository *CredentialKeyRepository) Initialize(
	ctx context.Context,
) error {
	dataDir, err := repository.beginInitialization(ctx)

	if err != nil {
		return err
	}

	// The initialization marker has already been
	// committed before filesystem key creation.
	if err := ctx.Err(); err != nil {
		return err
	}

	key, err := InitializeCredentialKey(dataDir)

	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return repository.finishInitialization(
		ctx,
		dataDir,
		key,
	)
}

// beginInitialization establishes exclusive
// persistent ownership of the first initialization
// attempt.
//
// Once committed, this marker is never reset,
// including after subsequent initialization failure.
func (repository *CredentialKeyRepository) beginInitialization(
	ctx context.Context,
) (string, error) {
	tx, err := repository.beginDurableTransaction(ctx)

	if err != nil {
		return "", err
	}

	defer tx.Rollback()

	state, err := readPersistedCredentialKeyState(
		ctx,
		tx,
	)

	if err != nil {
		return "", err
	}

	if state.started {
		return "", ErrCredentialKeyInitializationBlocked
	}

	storage, err := InspectCredentialKeyStorage(
		state.dataDir,
	)

	if err != nil {
		return "", err
	}

	action, err := PlanCredentialKeyStartup(
		state.metadata,
		state.historyCount,
		storage,
	)

	if err != nil {
		return "", err
	}

	if action != CredentialKeyActionInitializationEligible {
		return "", ErrCredentialKeyInitializationBlocked
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE connector_key_initialization
		SET started = 1
		WHERE id = 1
			AND started = 0
			AND NOT EXISTS (
				SELECT 1 FROM connector_key_metadata
			)
			AND NOT EXISTS (
				SELECT 1 FROM connectors
				WHERE credential_generation > 0
			)
	`)

	if err := requireCredentialRepositoryWrite(
		ctx,
		result,
		err,
	); err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", credentialRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	return state.dataDir, nil
}

// finishInitialization associates the newly created
// key with the database initialization attempt.
//
// The caller must own the successfully committed
// initialization marker transition.
//
// This operation is intentionally private and
// must not be exposed as a key adoption workflow.
func (repository *CredentialKeyRepository) finishInitialization(
	ctx context.Context,
	dataDir string,
	key LoadedCredentialKey,
) error {
	metadata, err := NewCredentialKeyMetadata(key)

	if err != nil {
		return err
	}

	// Independently load the published key before
	// establishing its persistent association.
	published, err := LoadCredentialKey(dataDir)

	if err != nil {
		return err
	}

	if _, err := metadata.Protector(published); err != nil {
		return err
	}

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

	if !state.started ||
		state.metadata != nil ||
		state.historyCount != 0 ||
		state.dataDir != dataDir {
		return ErrCredentialKeyStateInconsistent
	}

	result, err := tx.ExecContext(ctx, `
		INSERT INTO connector_key_metadata (
			id,
			fingerprint,
			encryption_reservations
		)
		VALUES (1, ?, 0)
	`,
		metadata.Fingerprint[:],
	)

	if err := requireCredentialRepositoryWrite(
		ctx,
		result,
		err,
	); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return credentialRepositoryError(ctx)
	}

	return ctx.Err()
}
