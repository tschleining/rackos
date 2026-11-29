package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrInvalidEnrollmentClock = errors.New(
	"invalid enrollment clock",
)

type clockObservation struct {
	wallMillis      int64
	effectiveMillis int64
}

func (c clockObservation) rolledBack() bool {
	return c.wallMillis < c.effectiveMillis
}

func (c clockObservation) wallTime() time.Time {
	return time.UnixMilli(c.wallMillis).UTC()
}

func (c clockObservation) effectiveTime() time.Time {
	return time.UnixMilli(c.effectiveMillis).UTC()
}

// refresh samples the clock again while holding
// the same database writer transaction.
//
// Retain the updated observation even when the
// enclosing operation subsequently fails.
func (c *clockObservation) refresh(
	ctx context.Context,
	tx *sql.Tx,
	now func() time.Time,
) error {
	observed, err := observeEnrollmentClock(
		ctx, tx, now,
	)
	if err != nil {
		return err
	}

	*c = observed

	return nil
}

// observeEnrollmentClock acquires the SQLite writer
// lock before sampling the appliance clock.
//
// All enrollment repository instances share the
// same persistent high-water mark.
func observeEnrollmentClock(
	ctx context.Context,
	tx *sql.Tx,
	now func() time.Time,
) (clockObservation, error) {
	if tx == nil || now == nil {
		return clockObservation{},
			ErrInvalidEnrollmentClock
	}

	result, err := tx.ExecContext(
		ctx,
		`UPDATE enrollment_clock
		 SET high_water = high_water
		 WHERE id = 1`,
	)

	if err != nil {
		return clockObservation{}, fmt.Errorf(
			"lock enrollment clock: %w",
			err,
		)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return clockObservation{}, fmt.Errorf(
			"read enrollment clock update result: %w",
			err,
		)
	}

	if affected != 1 {
		return clockObservation{},
			ErrInvalidEnrollmentClock
	}

	wallMillis := now().UnixMilli()

	if wallMillis <= 0 {
		return clockObservation{},
			ErrInvalidEnrollmentClock
	}

	var effectiveMillis int64

	err = tx.QueryRowContext(
		ctx,
		`UPDATE enrollment_clock
		 SET high_water = MAX(high_water, ?)
		 WHERE id = 1
		 RETURNING high_water`,
		wallMillis,
	).Scan(&effectiveMillis)

	if err != nil {
		return clockObservation{}, fmt.Errorf(
			"observe enrollment clock: %w",
			err,
		)
	}

	if effectiveMillis < wallMillis {
		return clockObservation{},
			ErrInvalidEnrollmentClock
	}

	return clockObservation{
		wallMillis:      wallMillis,
		effectiveMillis: effectiveMillis,
	}, nil
}

// runEnrollmentOperation executes an operation
// within a caller-owned writer transaction.
//
// The second return value is an operation failure
// that has been rolled back successfully.
//
// The third return value is a transaction
// infrastructure failure. The caller must roll
// back the entire transaction in that case.
//
// The operation must use the supplied transaction.
// It must not commit or roll back the transaction,
// modify the clock directly, or perform external
// side effects.
func runEnrollmentOperation[T any](
	ctx context.Context,
	tx *sql.Tx,
	now func() time.Time,
	operation func(
		context.Context,
		*sql.Tx,
		*clockObservation,
	) (T, error),
) (T, error, error) {
	var zero T

	if operation == nil {
		return zero, nil, errors.New(
			"enrollment operation is required",
		)
	}

	clock, err := observeEnrollmentClock(
		ctx, tx, now,
	)

	if err != nil {
		return zero, nil, err
	}

	if _, err := tx.ExecContext(
		ctx,
		"SAVEPOINT enrollment_operation",
	); err != nil {
		return zero, nil, fmt.Errorf(
			"create enrollment operation savepoint: %w",
			err,
		)
	}

	value, operationErr := operation(
		ctx,
		tx,
		&clock,
	)

	if operationErr != nil {
		if _, err := tx.ExecContext(
			ctx,
			"ROLLBACK TO SAVEPOINT enrollment_operation",
		); err != nil {
			return zero, nil, fmt.Errorf(
				"roll back enrollment operation: %w",
				err,
			)
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		"RELEASE SAVEPOINT enrollment_operation",
	); err != nil {
		return zero, nil, fmt.Errorf(
			"release enrollment operation savepoint: %w",
			err,
		)
	}

	if operationErr != nil {
		// A deadline recheck may have advanced
		// the clock inside the savepoint.
		//
		// Restore that observation outside the
		// rolled-back operation without restoring
		// any enrollment changes.
		result, err := tx.ExecContext(
			ctx,
			`UPDATE enrollment_clock
			 SET high_water = MAX(high_water, ?)
			 WHERE id = 1`,
			clock.effectiveMillis,
		)

		if err != nil {
			return zero, nil, fmt.Errorf(
				"preserve enrollment clock observation: %w",
				err,
			)
		}

		affected, err := result.RowsAffected()
		if err != nil {
			return zero, nil, err
		}

		if affected != 1 {
			return zero, nil,
				ErrInvalidEnrollmentClock
		}

		return zero, operationErr, nil
	}

	return value, nil, nil
}

// withEnrollmentMutation owns the outer writer
// transaction and permits additional clock samples
// during the operation.
func withEnrollmentMutation[T any](
	ctx context.Context,
	db *sql.DB,
	now func() time.Time,
	operation func(
		context.Context,
		*sql.Tx,
		*clockObservation,
	) (T, error),
) (T, error) {
	var zero T

	if err := ctx.Err(); err != nil {
		return zero, err
	}

	if db == nil ||
		now == nil ||
		operation == nil {
		return zero, errors.New(
			"invalid enrollment clock operation",
		)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, fmt.Errorf(
			"begin enrollment clock transaction: %w",
			err,
		)
	}

	defer tx.Rollback()

	value, operationErr, transactionErr :=
		runEnrollmentOperation(
			ctx,
			tx,
			now,
			operation,
		)

	if transactionErr != nil {
		return zero, transactionErr
	}

	if err := ctx.Err(); err != nil {
		return zero, err
	}

	if err := tx.Commit(); err != nil {
		return zero, fmt.Errorf(
			"commit enrollment clock transaction: %w",
			err,
		)
	}

	if operationErr != nil {
		return zero, operationErr
	}

	return value, nil
}

// withEnrollmentClock preserves the existing
// single-observation interface used by invitation,
// submission, status and administrative queries.
func withEnrollmentClock[T any](
	ctx context.Context,
	db *sql.DB,
	now func() time.Time,
	operation func(
		context.Context,
		*sql.Tx,
		clockObservation,
	) (T, error),
) (T, error) {
	var zero T

	if operation == nil {
		return zero, errors.New(
			"enrollment operation is required",
		)
	}

	return withEnrollmentMutation(
		ctx,
		db,
		now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock *clockObservation,
		) (T, error) {
			return operation(
				ctx,
				tx,
				*clock,
			)
		},
	)
}
