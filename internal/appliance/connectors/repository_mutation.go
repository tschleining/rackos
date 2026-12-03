package connectors

import (
	"context"
	"database/sql"
	"time"
)

// MutateConfig applies an ordinary connector
// configuration mutation.
//
// Credential replacement and removal require
// their dedicated transactional workflows.
func (r *Repository) MutateConfig(
	ctx context.Context,
	id string,
	expectedRevision int64,
	mutation ConnectorMutation,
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

	state, err := r.mutateConfigTx(
		ctx,
		tx,
		id,
		expectedRevision,
		mutation,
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

// mutateConfigTx applies a configuration mutation
// within a caller-owned transaction.
//
// The caller remains responsible for authorization,
// audit recording, and transaction completion.
func (r *Repository) mutateConfigTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
	mutation ConnectorMutation,
) (ConnectorCredentialState, error) {
	switch mutation.Type {
	case MutationUpdate, MutationEnable, MutationDisable:

	default:
		return ConnectorCredentialState{},
			ErrInvalidConnectorMutation
	}

	current, err := readConnectorState(
		ctx,
		tx,
		id,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	now := r.now().UTC().Truncate(time.Millisecond)

	plan, err := PlanConnectorMutation(
		current,
		expectedRevision,
		mutation,
		now,
	)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if plan.CredentialAction != CredentialActionPreserve {
		return ConnectorCredentialState{},
			ErrInvalidConnectorMutation
	}

	if !plan.Changed {
		return current, nil
	}

	if err := updateConnectorStateTx(
		ctx,
		tx,
		current,
		plan.Next,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	return plan.Next, nil
}

// updateConnectorStateTx persists a previously
// validated connector lifecycle transition.
//
// Configuration revision ownership is checked
// again within the update statement.
func updateConnectorStateTx(
	ctx context.Context,
	tx *sql.Tx,
	current ConnectorCredentialState,
	next ConnectorCredentialState,
) error {
	if err := current.Validate(); err != nil {
		return ErrInvalidStoredConnector
	}

	if err := next.Validate(); err != nil {
		return err
	}

	before := current.Connector
	after := next.Connector

	if after.ID != before.ID ||
		after.Config.Type != before.Config.Type ||
		!after.CreatedAt.Equal(before.CreatedAt) ||
		after.Revision <= before.Revision ||
		after.Revision-before.Revision != 1 ||
		next.Generation < current.Generation ||
		after.UpdatedAt.Before(before.UpdatedAt) {
		return ErrInvalidConnectorMutation
	}

	cfg := after.Config

	var activeGeneration any

	if next.Provisioned {
		activeGeneration = next.Generation
	}

	enabled := 0

	if cfg.Enabled {
		enabled = 1
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE connectors
		SET
			revision = ?,
			name = ?,
			address = ?,
			port = ?,
			server_name = ?,
			interval_seconds = ?,
			timeout_seconds = ?,
			enabled = ?,
			credential_generation = ?,
			active_credential_generation = ?,
			updated_at = ?
		WHERE id = ?
			AND revision = ?
	`,
		after.Revision,
		cfg.Name,
		cfg.Address.String(),
		int64(cfg.Port),
		cfg.ServerName,
		int64(cfg.Interval/time.Second),
		int64(cfg.Timeout/time.Second),
		enabled,
		next.Generation,
		activeGeneration,
		after.UpdatedAt.UnixMilli(),
		before.ID,
		before.Revision,
	)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return connectorRepositoryError(ctx)
	}

	switch affected {
	case 0:
		return ErrConnectorRevisionConflict

	case 1:
		return nil

	default:
		return ErrConnectorRepositoryFailure
	}
}
