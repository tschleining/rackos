package connectors

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrInvalidStoredCollection = errors.New(
	"invalid stored connector collection",
)

// scanCollectionSummary reconstructs validated
// collection metadata from persistent history.
func scanCollectionSummary(
	row connectorStateScanner,
) (CollectionSummary, error) {
	var summary CollectionSummary

	var startedAt int64
	var completedAt int64
	var durationMS int64
	var classification string
	var count sql.NullInt64

	err := row.Scan(
		&summary.Sequence,
		&summary.ConnectorID,
		&summary.Revision,
		&startedAt,
		&completedAt,
		&durationMS,
		&classification,
		&count,
	)
	if err != nil {
		return CollectionSummary{}, err
	}

	if summary.Sequence < 1 ||
		startedAt < 0 ||
		startedAt > 253402300799999 ||
		completedAt < startedAt ||
		completedAt > 253402300799999 ||
		durationMS < 0 ||
		durationMS > 9223372036854 {
		return CollectionSummary{},
			ErrInvalidStoredCollection
	}

	summary.StartedAt = time.UnixMilli(startedAt).UTC()
	summary.CompletedAt = time.UnixMilli(completedAt).UTC()

	summary.Duration = time.Duration(durationMS) *
		time.Millisecond

	summary.Classification =
		CollectionClassification(classification)

	// Reuse shared collection validation for
	// identity, timestamps and classification.
	//
	// Historical summaries do not contain
	// their original resource payloads.
	validation := CollectionResult{
		ConnectorID:    summary.ConnectorID,
		Revision:       summary.Revision,
		StartedAt:      summary.StartedAt,
		CompletedAt:    summary.CompletedAt,
		Duration:       summary.Duration,
		Classification: summary.Classification,
	}

	if summary.Classification == CollectionSuccess {
		if !count.Valid ||
			count.Int64 < 0 ||
			count.Int64 > MaxResourcesPerCollection {
			return CollectionSummary{},
				ErrInvalidStoredCollection
		}

		value := int(count.Int64)
		summary.ResourceCount = &value

		validation.Resources = []Resource{}
	} else if count.Valid {
		return CollectionSummary{},
			ErrInvalidStoredCollection
	}

	if err := validation.Validate(); err != nil {
		return CollectionSummary{},
			ErrInvalidStoredCollection
	}

	return summary, nil
}
func readCollectionHistoryTx(
	ctx context.Context,
	tx *sql.Tx,
	state ConnectorCredentialState,
) ([]CollectionSummary, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT
			sequence,
			connector_id,
			revision,
			started_at,
			completed_at,
			duration_ms,
			classification,
			resource_count
		FROM connector_collection_results
		WHERE connector_id = ?
		ORDER BY sequence DESC
		LIMIT ?
	`,
		state.Connector.ID,
		MaxCollectionHistory+1,
	)

	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}
	defer rows.Close()

	history := make([]CollectionSummary, 0)

	for rows.Next() {
		if len(history) >= MaxCollectionHistory {
			return nil, ErrInvalidStoredCollection
		}

		summary, err := scanCollectionSummary(rows)

		if errors.Is(err, ErrInvalidStoredCollection) {
			return nil, err
		}

		if err != nil {
			return nil, connectorRepositoryError(ctx)
		}

		if summary.ConnectorID != state.Connector.ID ||
			summary.Revision > state.Connector.Revision {
			return nil, ErrInvalidStoredCollection
		}

		if len(history) > 0 &&
			summary.Sequence >= history[len(history)-1].Sequence {
			return nil, ErrInvalidStoredCollection
		}

		history = append(history, summary)
	}

	if err := rows.Err(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := rows.Close(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return history, nil
}

// CollectionHistory returns validated collection
// metadata in descending publication order.
func (r *Repository) CollectionHistory(
	ctx context.Context,
	id string,
) ([]CollectionSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if !r.available() {
		return nil, ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := readConnectorState(ctx, tx, id)
	if err != nil {
		return nil, err
	}

	history, err := readCollectionHistoryTx(
		ctx,
		tx,
		state,
	)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return history, nil
}
