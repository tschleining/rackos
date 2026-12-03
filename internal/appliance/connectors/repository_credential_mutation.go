package connectors

import (
	"context"
	"database/sql"
	"time"
)

// preparedCredentialReplacement contains an encrypted
// credential replacement that has not yet been
// committed to connector configuration.
//
// It does not retain plaintext credential material.
type preparedCredentialReplacement struct {
	current ConnectorCredentialState
	next    ConnectorCredentialState
	record  ProtectedCredentialRecord
}

// ReplaceCredentials replaces protected credential
// material and leaves the connector disabled.
//
// Encryption reservations are committed independently
// of the configuration transaction.
func (r *Repository) ReplaceCredentials(
	ctx context.Context,
	id string,
	expectedRevision int64,
	cfg ConnectorConfig,
	trust CertificateTrustConfig,
	plaintext []byte,
) (ConnectorCredentialState, error) {
	prepared, err := r.prepareCredentialReplacement(
		ctx,
		id,
		expectedRevision,
		cfg,
		trust,
		plaintext,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := r.replaceCredentialsTx(
		ctx,
		tx,
		prepared,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if err := tx.Commit(); err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	return state, nil
}

// prepareCredentialReplacement validates the proposed
// mutation and performs reserved credential encryption.
//
// No configuration transaction may be held open
// while this operation executes.
func (r *Repository) prepareCredentialReplacement(
	ctx context.Context,
	id string,
	expectedRevision int64,
	cfg ConnectorConfig,
	trust CertificateTrustConfig,
	plaintext []byte,
) (preparedCredentialReplacement, error) {
	current, err := r.Get(ctx, id)
	if err != nil {
		return preparedCredentialReplacement{}, err
	}

	plan, err := PlanConnectorMutation(
		current,
		expectedRevision,
		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},
		r.now().UTC().Truncate(time.Millisecond),
	)
	if err != nil {
		return preparedCredentialReplacement{}, err
	}

	if !plan.Changed ||
		plan.CredentialAction != CredentialActionReplace {
		return preparedCredentialReplacement{},
			ErrInvalidConnectorMutation
	}

	keys := NewCredentialKeyRepository(r.db)

	record, err := keys.Protect(
		ctx,
		plan.Next.Connector,
		plan.Next.Generation,
		trust,
		plaintext,
	)
	if err != nil {
		return preparedCredentialReplacement{}, err
	}

	if err := ctx.Err(); err != nil {
		return preparedCredentialReplacement{}, err
	}

	return preparedCredentialReplacement{
		current: current,
		next:    plan.Next,
		record:  record,
	}, nil
}

// replaceCredentialsTx commits a prepared replacement
// within a caller-owned configuration transaction.
//
// A stale prepared replacement must never overwrite
// a more recent connector revision.
func (r *Repository) replaceCredentialsTx(
	ctx context.Context,
	tx *sql.Tx,
	prepared preparedCredentialReplacement,
) (ConnectorCredentialState, error) {
	current, err := readConnectorState(
		ctx,
		tx,
		prepared.current.Connector.ID,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if current != prepared.current {
		return ConnectorCredentialState{},
			ErrConnectorRevisionConflict
	}

	next := prepared.next
	record := prepared.record

	if !next.Provisioned ||
		next.Connector.Config.Enabled ||
		next.Generation <= current.Generation ||
		next.Generation-current.Generation != 1 ||
		record.ConnectorID != next.Connector.ID ||
		record.Generation != next.Generation {
		return ConnectorCredentialState{},
			ErrInvalidConnectorMutation
	}

	if len(record.Envelope) < credentialEnvelopeOverhead+1 ||
		len(record.Envelope) > MaxCredentialEnvelopeBytes ||
		record.Envelope[0] != credentialEnvelopeVersion {
		return ConnectorCredentialState{},
			ErrInvalidProtectedCredential
	}

	if err := updateConnectorStateTx(
		ctx,
		tx,
		current,
		next,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	var bundle any

	if record.Trust.Mode == TrustModeCustom {
		bundle = record.Trust.CABundle
	}

	result, err := tx.ExecContext(ctx, `
		INSERT INTO connector_credentials (
			connector_id,
			generation,
			key_id,
			trust_mode,
			ca_bundle,
			envelope
		)
		VALUES (?, ?, 1, ?, ?, ?)
		ON CONFLICT(connector_id) DO UPDATE SET
			generation = excluded.generation,
			key_id = excluded.key_id,
			trust_mode = excluded.trust_mode,
			ca_bundle = excluded.ca_bundle,
			envelope = excluded.envelope
	`,
		record.ConnectorID,
		record.Generation,
		string(record.Trust.Mode),
		bundle,
		record.Envelope,
	)

	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	if err := invalidateConnectorSnapshotTx(
		ctx,
		tx,
		next.Connector.ID,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	return next, nil
}

// invalidateConnectorSnapshotTx removes observations
// associated with a previous security configuration.
//
// Historical collection metadata remains available.
func invalidateConnectorSnapshotTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		id,
	)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	return nil
}

// RemoveCredentials disables the connector, removes
// its active protected record, and retains its
// highest committed credential generation.
func (r *Repository) RemoveCredentials(
	ctx context.Context,
	id string,
	expectedRevision int64,
) (ConnectorCredentialState, error) {
	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	if !r.available() {
		return ConnectorCredentialState{},
			ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := r.removeCredentialsTx(
		ctx,
		tx,
		id,
		expectedRevision,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if err := tx.Commit(); err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	return state, nil
}

func (r *Repository) removeCredentialsTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
) (ConnectorCredentialState, error) {
	current, err := readConnectorState(
		ctx,
		tx,
		id,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	plan, err := PlanConnectorMutation(
		current,
		expectedRevision,
		ConnectorMutation{
			Type: MutationRemoveCredentials,
		},
		r.now().UTC().Truncate(time.Millisecond),
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if !plan.Changed {
		return current, nil
	}

	if plan.CredentialAction != CredentialActionRemove {
		return ConnectorCredentialState{},
			ErrInvalidConnectorMutation
	}

	if err := updateConnectorStateTx(
		ctx,
		tx,
		current,
		plan.Next,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	result, err := tx.ExecContext(ctx, `
		DELETE FROM connector_credentials
		WHERE connector_id = ?
			AND generation = ?
	`,
		id,
		current.Generation,
	)

	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	if affected != 1 {
		return ConnectorCredentialState{},
			ErrCredentialRecordInconsistent
	}

	if err := invalidateConnectorSnapshotTx(
		ctx,
		tx,
		id,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	return plan.Next, nil
}
