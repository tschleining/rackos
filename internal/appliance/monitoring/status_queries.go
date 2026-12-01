package monitoring

import (
	"context"
	"database/sql"
	"fmt"
)

// ListStatuses retrieves every configured monitoring
// check and its latest applicable execution result.
//
// Configuration and execution results are retrieved
// within a single SQLite transaction snapshot.
//
// All effective health states are evaluated using
// the same appliance wall-clock timestamp.
//
// Results preserve deterministic configuration
// creation order.
//
// Invalid stored configuration or execution results
// prevent publication of a partial status response.
func (r *Repository) ListStatuses(
	ctx context.Context,
) ([]CheckStatus, error) {
	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return nil, fmt.Errorf(
			"begin monitoring status list: %w", err,
		)
	}

	defer tx.Rollback()

	checks, err := listStoredChecks(ctx, tx)

	if err != nil {
		return nil, err
	}

	// Capture one evaluation timestamp after
	// establishing the configuration snapshot.
	now := r.now()

	statuses := make(
		[]CheckStatus,
		len(checks),
	)

	positions := make(
		map[string]int,
		len(checks),
	)

	for i, check := range checks {
		statuses[i].Check = check
		positions[check.ID] = i
	}

	if len(checks) != 0 {
		if err := populateLatestStatuses(
			ctx,
			tx,
			statuses,
			positions,
		); err != nil {
			return nil, err
		}
	}

	for i := range statuses {
		status := &statuses[i]

		status.State = EffectiveHealth(
			status.Check,
			status.LatestResult,
			now,
		)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf(
			"complete monitoring status list: %w",
			err,
		)
	}

	return statuses, nil
}

// populateLatestStatuses retrieves at most one
// current-revision execution result per configured
// monitoring check.
//
// The revision-specific result index supports the
// latest-result selection.
//
// The caller owns the transaction and configuration
// snapshot.
func populateLatestStatuses(
	ctx context.Context,
	tx *sql.Tx,
	statuses []CheckStatus,
	positions map[string]int,
) error {
	rows, err := tx.QueryContext(
		ctx,
		"SELECT "+resultColumns+
			` FROM monitoring_results
			WHERE sequence IN (
				SELECT (
					SELECT sequence
					FROM monitoring_results
					WHERE check_id = c.id
					  AND revision = c.revision
					ORDER BY sequence DESC
					LIMIT 1
				)
				FROM monitoring_checks AS c
			)
			LIMIT ?`,
		MaxChecks+1,
	)

	if err != nil {
		return fmt.Errorf(
			"query latest monitoring results: %w",
			err,
		)
	}

	defer rows.Close()

	count := 0

	for rows.Next() {
		count++

		if count > len(statuses) ||
			count > MaxChecks {
			return ErrInvalidStoredResult
		}

		result, err := scanResult(rows)

		if err != nil {
			return fmt.Errorf(
				"scan latest monitoring result: %w",
				err,
			)
		}

		position, exists :=
			positions[result.CheckID]

		if !exists {
			return ErrInvalidStoredResult
		}

		status := &statuses[position]

		if status.LatestResult != nil ||
			result.Revision != status.Check.Revision {
			return ErrInvalidStoredResult
		}

		if err := validateStoredResult(
			result,
			status.Check,
		); err != nil {
			return err
		}

		status.LatestResult = &result
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf(
			"iterate latest monitoring results: %w",
			err,
		)
	}

	if err := rows.Close(); err != nil {
		return fmt.Errorf(
			"close latest monitoring result query: %w",
			err,
		)
	}

	return nil
}
