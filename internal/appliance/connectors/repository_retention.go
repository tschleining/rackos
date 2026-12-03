package connectors

import (
	"context"
	"database/sql"
)

// pruneCollectionHistoryTx retains the newest
// collection history records while preserving
// the result referenced by the retained snapshot.
//
// The pinned successful result counts toward
// the overall collection history capacity.
func pruneCollectionHistoryTx(
	ctx context.Context,
	tx *sql.Tx,
	connectorID string,
) error {
	var pinnedCount int

	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		connectorID,
	).Scan(&pinnedCount)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	if pinnedCount < 0 || pinnedCount > 1 {
		return ErrInvalidCollectionResult
	}

	remaining := MaxCollectionHistory - pinnedCount

	_, err = tx.ExecContext(ctx, `
		DELETE FROM connector_collection_results
		WHERE connector_id = ?
			AND sequence NOT IN (
				SELECT collection_sequence
				FROM connector_resource_snapshots
				WHERE connector_id = ?
			)
			AND sequence NOT IN (
				SELECT sequence
				FROM connector_collection_results
				WHERE connector_id = ?
					AND sequence NOT IN (
						SELECT collection_sequence
						FROM connector_resource_snapshots
						WHERE connector_id = ?
					)
				ORDER BY sequence DESC
				LIMIT ?
			)
	`,
		connectorID,
		connectorID,
		connectorID,
		connectorID,
		remaining,
	)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	return nil
}
