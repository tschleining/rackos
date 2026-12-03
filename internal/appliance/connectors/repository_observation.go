package connectors

import (
	"context"
	"database/sql"
	"errors"
)

// readResourceSnapshotTx retrieves the retained
// successful observation from the same database
// transaction as configuration and history.
func readResourceSnapshotTx(
	ctx context.Context,
	tx *sql.Tx,
	state ConnectorCredentialState,
	history []CollectionSummary,
) (*ResourceSnapshot, error) {
	var sequence int64

	err := tx.QueryRowContext(ctx, `
		SELECT collection_sequence
		FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	).Scan(&sequence)

	if errors.Is(err, sql.ErrNoRows) {
		// A successful collection for current
		// configuration must have a snapshot.
		for _, summary := range history {
			if summary.Revision == state.Connector.Revision &&
				summary.Classification == CollectionSuccess {
				return nil, ErrInvalidStoredCollection
			}
		}

		return nil, nil
	}

	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	// A retained snapshot must correspond to
	// the newest retained successful result.
	for _, summary := range history {
		if summary.Classification != CollectionSuccess {
			continue
		}

		if summary.Sequence != sequence ||
			summary.ResourceCount == nil ||
			!state.Provisioned {
			return nil, ErrInvalidStoredCollection
		}

		resources, err := readSnapshotResourcesTx(
			ctx,
			tx,
			state.Connector.ID,
			sequence,
			*summary.ResourceCount,
		)
		if err != nil {
			return nil, err
		}

		return &ResourceSnapshot{
			Collection: copyCollectionSummary(summary),
			Resources:  resources,
		}, nil
	}

	return nil, ErrInvalidStoredCollection
}

// Observation retrieves connector configuration,
// collection history metadata, and retained
// normalized resources consistently.
//
// No protected credential material is retrieved.
func (r *Repository) Observation(
	ctx context.Context,
	id string,
) (ConnectorObservation, error) {
	if err := ctx.Err(); err != nil {
		return ConnectorObservation{}, err
	}

	if !r.available() {
		return ConnectorObservation{},
			ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorObservation{},
			connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := readConnectorState(
		ctx,
		tx,
		id,
	)
	if err != nil {
		return ConnectorObservation{}, err
	}

	history, err := readCollectionHistoryTx(
		ctx,
		tx,
		state,
	)
	if err != nil {
		return ConnectorObservation{}, err
	}

	snapshot, err := readResourceSnapshotTx(
		ctx,
		tx,
		state,
		history,
	)
	if err != nil {
		return ConnectorObservation{}, err
	}

	observation := ConnectorObservation{
		State:    state,
		Snapshot: snapshot,
	}

	if len(history) > 0 {
		latest := copyCollectionSummary(history[0])
		observation.Latest = &latest
	}

	if err := tx.Commit(); err != nil {
		return ConnectorObservation{},
			connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return ConnectorObservation{}, err
	}

	now := r.now().UTC()

	observation.Availability =
		deriveCollectionAvailability(
			state,
			observation.Latest,
		)

	observation.Freshness =
		deriveSnapshotFreshness(
			state,
			observation.Latest,
			snapshot,
			now,
		)

	return observation, nil
}
