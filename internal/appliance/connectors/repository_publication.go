package connectors

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const MaxCollectionHistory = 128

var ErrCollectionPublicationObsolete = errors.New(
	"connector collection publication obsolete",
)

// PublishCollection atomically persists a collection
// result and, on success, replaces the retained
// resource snapshot.
//
// The returned sequence identifies the committed
// collection history record.
//
// Failed or obsolete publications return no sequence.
func (r *Repository) PublishCollection(
	ctx context.Context,
	result CollectionResult,
) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if !r.available() {
		return 0, ErrConnectorRepositoryUnavailable
	}

	if err := result.Validate(); err != nil {
		return 0, err
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	sequence, err := r.publishCollectionTx(
		ctx,
		tx,
		result,
	)
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, connectorRepositoryError(ctx)
	}

	return sequence, nil
}

// publishCollectionTx performs collection publication
// within a caller-owned transaction.
func (r *Repository) publishCollectionTx(
	ctx context.Context,
	tx *sql.Tx,
	result CollectionResult,
) (int64, error) {
	if err := result.Validate(); err != nil {
		return 0, err
	}

	current, err := readConnectorState(
		ctx,
		tx,
		result.ConnectorID,
	)

	if errors.Is(err, ErrConnectorNotFound) {
		return 0, ErrCollectionPublicationObsolete
	}

	if err != nil {
		return 0, err
	}

	connector := current.Connector

	if !connector.Config.Enabled ||
		connector.Revision != result.Revision ||
		result.StartedAt.Before(connector.UpdatedAt) {
		return 0, ErrCollectionPublicationObsolete
	}

	if err := result.ValidateForConnector(
		connector,
	); err != nil {
		return 0, err
	}

	if err := validateCollectionOrderingTx(
		ctx,
		tx,
		result,
	); err != nil {
		return 0, err
	}

	sequence, err := insertCollectionResultTx(
		ctx,
		tx,
		result,
	)
	if err != nil {
		return 0, err
	}

	if result.Classification == CollectionSuccess {
		if err := replaceResourceSnapshotTx(
			ctx,
			tx,
			result,
			sequence,
		); err != nil {
			return 0, err
		}
	}

	if err := pruneCollectionHistoryTx(
		ctx,
		tx,
		result.ConnectorID,
	); err != nil {
		return 0, err
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	return sequence, nil
}

// validateCollectionOrderingTx rejects duplicate
// and older observations within the same revision.
//
// Publication sequence remains the authoritative
// ordering of committed collection history.
func validateCollectionOrderingTx(
	ctx context.Context,
	tx *sql.Tx,
	result CollectionResult,
) error {
	var latestStartedAt int64

	err := tx.QueryRowContext(ctx, `
		SELECT started_at
		FROM connector_collection_results
		WHERE connector_id = ?
			AND revision = ?
		ORDER BY sequence DESC
		LIMIT 1
	`,
		result.ConnectorID,
		result.Revision,
	).Scan(&latestStartedAt)

	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	if result.StartedAt.UnixMilli() <= latestStartedAt {
		return ErrCollectionPublicationObsolete
	}

	return nil
}

func insertCollectionResultTx(
	ctx context.Context,
	tx *sql.Tx,
	result CollectionResult,
) (int64, error) {
	var resourceCount any

	if result.Classification == CollectionSuccess {
		resourceCount = len(result.Resources)
	}

	inserted, err := tx.ExecContext(ctx, `
		INSERT INTO connector_collection_results (
			connector_id,
			revision,
			started_at,
			completed_at,
			duration_ms,
			classification,
			resource_count
		)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		result.ConnectorID,
		result.Revision,
		result.StartedAt.UnixMilli(),
		result.CompletedAt.UnixMilli(),
		int64(result.Duration/time.Millisecond),
		string(result.Classification),
		resourceCount,
	)

	if err != nil {
		return 0, connectorRepositoryError(ctx)
	}

	sequence, err := inserted.LastInsertId()

	if err != nil || sequence < 1 {
		return 0, connectorRepositoryError(ctx)
	}

	return sequence, nil
}
