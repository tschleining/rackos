package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	DefaultHistoryLimit = 50
	MaxHistoryLimit     = 100

	maxResultDurationMillis int64 = (1<<63 - 1) / int64(time.Millisecond)
)

var ErrInvalidHistoryQuery = errors.New(
	"invalid monitoring history query",
)

const resultColumns = `
	sequence,
	id,
	check_id,
	revision,
	started_at,
	completed_at,
	duration_millis,
	classification,
	http_status
`

// HistoryQuery defines bounded keyset pagination.
//
// A zero limit selects the default page size.
// A zero BeforeSequence starts at the newest result.
type HistoryQuery struct {
	Limit          int
	BeforeSequence int64
}

// HistoryPage contains a page of results across all
// configuration revisions of a single check.
//
// A zero NextCursor indicates the final page.
type HistoryPage struct {
	Results    []Result
	NextCursor int64
}

func normalizeHistoryQuery(
	query HistoryQuery,
) (HistoryQuery, error) {
	if query.Limit == 0 {
		query.Limit = DefaultHistoryLimit
	}

	if query.Limit < 1 ||
		query.Limit > MaxHistoryLimit ||
		query.BeforeSequence < 0 {
		return HistoryQuery{}, ErrInvalidHistoryQuery
	}

	return query, nil
}

// readCheckTx retrieves a validated configuration
// without acquiring a SQLite writer lock.
func readCheckTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
) (Check, error) {
	if !ValidCheckID(id) {
		return Check{}, ErrInvalidCheckID
	}

	check, err := scanCheck(
		tx.QueryRowContext(
			ctx,
			"SELECT "+checkColumns+
				" FROM monitoring_checks WHERE id = ?",
			id,
		),
	)

	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrCheckNotFound
	}

	if err != nil {
		return Check{}, fmt.Errorf(
			"read monitoring configuration: %w", err,
		)
	}

	return check, nil
}

// GetStatus retrieves the current configuration and
// latest result for its current revision.
//
// Both reads use the same SQLite transaction snapshot.
func (r *Repository) GetStatus(
	ctx context.Context,
	id string,
) (CheckStatus, error) {
	if !ValidCheckID(id) {
		return CheckStatus{}, ErrInvalidCheckID
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return CheckStatus{}, fmt.Errorf(
			"begin monitoring status query: %w", err,
		)
	}

	defer tx.Rollback()

	check, err := readCheckTx(ctx, tx, id)

	if err != nil {
		return CheckStatus{}, err
	}

	latest, err := latestResultTx(ctx, tx, check)

	if err != nil {
		return CheckStatus{}, err
	}

	status := CheckStatus{
		Check:        check,
		State:        EffectiveHealth(check, latest, r.now()),
		LatestResult: latest,
	}

	if err := tx.Commit(); err != nil {
		return CheckStatus{}, fmt.Errorf(
			"complete monitoring status query: %w", err,
		)
	}

	return status, nil
}

func latestResultTx(
	ctx context.Context,
	tx *sql.Tx,
	check Check,
) (*Result, error) {
	result, err := scanResult(
		tx.QueryRowContext(
			ctx,
			"SELECT "+resultColumns+
				` FROM monitoring_results
				WHERE check_id = ?
				  AND revision = ?
				ORDER BY sequence DESC
				LIMIT 1`,
			check.ID,
			check.Revision,
		),
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf(
			"read latest monitoring result: %w", err,
		)
	}

	if err := validateStoredResult(
		result, check,
	); err != nil {
		return nil, err
	}

	return &result, nil
}

// ListResults retrieves bounded execution history for
// an existing check across all configuration revisions.
func (r *Repository) ListResults(
	ctx context.Context,
	id string,
	query HistoryQuery,
) (HistoryPage, error) {
	if !ValidCheckID(id) {
		return HistoryPage{}, ErrInvalidCheckID
	}

	query, err := normalizeHistoryQuery(query)

	if err != nil {
		return HistoryPage{}, err
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return HistoryPage{}, fmt.Errorf(
			"begin monitoring history query: %w", err,
		)
	}

	defer tx.Rollback()

	check, err := readCheckTx(ctx, tx, id)

	if err != nil {
		return HistoryPage{}, err
	}

	page, err := listResultsTx(
		ctx, tx, check, query,
	)

	if err != nil {
		return HistoryPage{}, err
	}

	if err := tx.Commit(); err != nil {
		return HistoryPage{}, fmt.Errorf(
			"complete monitoring history query: %w", err,
		)
	}

	return page, nil
}

func listResultsTx(
	ctx context.Context,
	tx *sql.Tx,
	check Check,
	query HistoryQuery,
) (HistoryPage, error) {
	statement := "SELECT " + resultColumns +
		" FROM monitoring_results WHERE check_id = ?"

	args := []any{check.ID}

	if query.BeforeSequence > 0 {
		statement += " AND sequence < ?"
		args = append(
			args,
			query.BeforeSequence,
		)
	}

	statement += " ORDER BY sequence DESC LIMIT ?"

	args = append(
		args,
		query.Limit+1,
	)

	rows, err := tx.QueryContext(
		ctx,
		statement,
		args...,
	)

	if err != nil {
		return HistoryPage{}, fmt.Errorf(
			"query monitoring result history: %w", err,
		)
	}

	defer rows.Close()

	page := HistoryPage{
		Results: make(
			[]Result,
			0,
			query.Limit,
		),
	}

	for rows.Next() {
		result, err := scanResult(rows)

		if err != nil {
			return HistoryPage{}, fmt.Errorf(
				"scan monitoring result: %w", err,
			)
		}

		if err := validateStoredResult(
			result, check,
		); err != nil {
			return HistoryPage{}, err
		}

		// Retrieve one extra record to determine
		// whether another page exists.
		if len(page.Results) == query.Limit {
			page.NextCursor =
				page.Results[len(page.Results)-1].Sequence
			break
		}

		page.Results = append(
			page.Results,
			result,
		)
	}

	if err := rows.Err(); err != nil {
		return HistoryPage{}, fmt.Errorf(
			"iterate monitoring history: %w", err,
		)
	}

	if err := rows.Close(); err != nil {
		return HistoryPage{}, fmt.Errorf(
			"close monitoring history: %w", err,
		)
	}

	return page, nil
}

// validateStoredResult checks the relationship between
// persisted results and the retrieved configuration.
//
// Only results from the current revision can be
// validated against the current protocol settings.
func validateStoredResult(
	result Result,
	check Check,
) error {
	if result.CheckID != check.ID ||
		result.Revision > check.Revision ||
		result.StartedAt.Before(check.CreatedAt) {
		return ErrInvalidStoredResult
	}

	if result.Revision == check.Revision {
		if result.StartedAt.Before(check.UpdatedAt) ||
			result.validateForCheck(check) != nil {
			return ErrInvalidStoredResult
		}
	}

	return nil
}

func scanResult(row scanner) (Result, error) {
	var result Result

	var startedAt int64
	var completedAt int64
	var durationMillis int64
	var classification string
	var httpStatus sql.NullInt64

	err := row.Scan(
		&result.Sequence,
		&result.ID,
		&result.CheckID,
		&result.Revision,
		&startedAt,
		&completedAt,
		&durationMillis,
		&classification,
		&httpStatus,
	)

	if err != nil {
		return Result{}, err
	}

	// Check ranges before converting database values
	// into Go timestamp and duration representations.
	if result.Sequence < 1 ||
		!validTimestamp(startedAt) ||
		!validTimestamp(completedAt) ||
		durationMillis < 0 ||
		durationMillis > maxResultDurationMillis {
		return Result{}, ErrInvalidStoredResult
	}

	if httpStatus.Valid {
		if httpStatus.Int64 < 100 ||
			httpStatus.Int64 > 599 {
			return Result{}, ErrInvalidStoredResult
		}

		result.HTTPStatus = int(httpStatus.Int64)
	}

	result.StartedAt = time.UnixMilli(startedAt).UTC()
	result.CompletedAt = time.UnixMilli(completedAt).UTC()
	result.Duration = time.Duration(durationMillis) *
		time.Millisecond

	result.Classification =
		ResultClassification(classification)

	if err := result.Validate(); err != nil {
		return Result{}, ErrInvalidStoredResult
	}

	return result, nil
}
