package connectors

import (
	"context"
	"database/sql"
)

// Delete removes a connector and its dependent
// persistent records.
//
// Appliance key metadata and encryption usage
// accounting remain unchanged.
func (r *Repository) Delete(
	ctx context.Context,
	id string,
	expectedRevision int64,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if !r.available() {
		return ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	if err := r.deleteTx(
		ctx,
		tx,
		id,
		expectedRevision,
	); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return connectorRepositoryError(ctx)
	}

	return nil
}

func (r *Repository) deleteTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
) error {
	if expectedRevision < 1 {
		return ErrInvalidConnectorMutation
	}

	current, err := readConnectorState(
		ctx,
		tx,
		id,
	)
	if err != nil {
		return err
	}

	if current.Connector.Revision != expectedRevision {
		return ErrConnectorRevisionConflict
	}

	result, err := tx.ExecContext(ctx, `
		DELETE FROM connectors
		WHERE id = ?
			AND revision = ?
	`,
		id,
		expectedRevision,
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
