package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var (
	ErrCheckDisabled = errors.New(
		"monitoring check is disabled",
	)

	ErrResultOutOfOrder = errors.New(
		"monitoring result is out of order",
	)

	ErrInvalidStoredResult = errors.New(
		"invalid stored monitoring result",
	)
)

// PublishResult persists a completed monitoring
// execution and prunes its associated history.
//
// Result publication and retention enforcement occur
// within the same SQLite transaction.
//
// Network execution must be completed before calling
// this method.
func (r *Repository) PublishResult(
	ctx context.Context,
	result ExecutionResult,
) (Result, error) {
	result.StartedAt = result.StartedAt.UTC()
	result.CompletedAt = result.CompletedAt.UTC()

	if err := result.Validate(); err != nil {
		return Result{}, err
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return Result{}, fmt.Errorf(
			"begin monitoring result publication: %w", err,
		)
	}

	defer tx.Rollback()

	stored, err := r.publishResultTx(
		ctx, tx, result,
	)

	if err != nil {
		return Result{}, err
	}

	if err := tx.Commit(); err != nil {
		return Result{}, fmt.Errorf(
			"commit monitoring result: %w", err,
		)
	}

	return stored, nil
}

// publishResultTx publishes a result within a
// caller-owned transaction.
func (r *Repository) publishResultTx(
	ctx context.Context,
	tx *sql.Tx,
	result ExecutionResult,
) (Result, error) {
	if err := result.Validate(); err != nil {
		return Result{}, err
	}

	// Acquire the writer lock before reading the
	// current configuration or existing results.
	current, err := lockCheckTx(
		ctx,
		tx,
		result.CheckID,
		result.Revision,
	)

	if err != nil {
		return Result{}, err
	}

	if !current.Config.Enabled {
		return Result{}, ErrCheckDisabled
	}

	if err := result.validateForCheck(current); err != nil {
		return Result{}, err
	}

	startedAt := result.StartedAt.UnixMilli()
	completedAt := result.CompletedAt.UnixMilli()

	if startedAt < current.UpdatedAt.UnixMilli() {
		return Result{}, ErrResultOutOfOrder
	}

	wallTime := r.now().UTC()

	if wallTime.Year() < 1970 ||
		wallTime.Year() > 9999 {
		return Result{}, ErrInvalidClock
	}

	now := wallTime.UnixMilli()

	if !validTimestamp(now) ||
		completedAt > now {
		return Result{}, ErrInvalidClock
	}

	if err := validateResultOrdering(
		ctx, tx, result,
	); err != nil {
		return Result{}, err
	}

	var httpStatus any

	if result.HTTPStatus != 0 {
		httpStatus = int64(result.HTTPStatus)
	}

	inserted, err := tx.ExecContext(
		ctx,
		`INSERT INTO monitoring_results (
			id,
			check_id,
			revision,
			started_at,
			completed_at,
			duration_millis,
			classification,
			http_status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		result.ID,
		result.CheckID,
		result.Revision,
		startedAt,
		completedAt,
		result.Duration.Milliseconds(),
		string(result.Classification),
		httpStatus,
	)

	if err != nil {
		return Result{}, fmt.Errorf(
			"insert monitoring result: %w", err,
		)
	}

	sequence, err := inserted.LastInsertId()

	if err != nil {
		return Result{}, fmt.Errorf(
			"read monitoring result sequence: %w", err,
		)
	}

	if sequence < 1 {
		return Result{}, ErrInvalidStoredResult
	}

	if err := pruneResultHistory(
		ctx, tx, current.ID,
	); err != nil {
		return Result{}, err
	}

	return Result{
		Sequence:        sequence,
		ExecutionResult: result,
	}, nil
}

// validateResultOrdering prevents delayed or overlapping
// executions from replacing newer results belonging to
// the same configuration revision.
func validateResultOrdering(
	ctx context.Context,
	tx *sql.Tx,
	result ExecutionResult,
) error {
	var previousStart int64
	var previousCompletion int64

	err := tx.QueryRowContext(
		ctx,
		`SELECT started_at, completed_at
		 FROM monitoring_results
		 WHERE check_id = ?
		   AND revision = ?
		 ORDER BY sequence DESC
		 LIMIT 1`,
		result.CheckID,
		result.Revision,
	).Scan(
		&previousStart,
		&previousCompletion,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf(
			"read latest monitoring execution: %w", err,
		)
	}

	if !validTimestamp(previousStart) ||
		!validTimestamp(previousCompletion) ||
		previousCompletion < previousStart {
		return ErrInvalidStoredResult
	}

	startedAt := result.StartedAt.UnixMilli()

	if startedAt <= previousStart ||
		startedAt < previousCompletion {
		return ErrResultOutOfOrder
	}

	return nil
}

// pruneResultHistory retains the most recent results
// for a check across all its configuration revisions.
//
// The existing history index supports the bounded
// lookup of the retention cutoff.
func pruneResultHistory(
	ctx context.Context,
	tx *sql.Tx,
	checkID string,
) error {
	_, err := tx.ExecContext(
		ctx,
		`DELETE FROM monitoring_results
		 WHERE check_id = ?
		   AND sequence < (
			SELECT sequence
			FROM monitoring_results
			WHERE check_id = ?
			ORDER BY sequence DESC
			LIMIT 1 OFFSET ?
		   )`,
		checkID,
		checkID,
		MaxResultsPerCheck-1,
	)

	if err != nil {
		return fmt.Errorf(
			"prune monitoring result history: %w", err,
		)
	}

	return nil
}
