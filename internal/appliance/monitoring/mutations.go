package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const maxCheckRevision int64 = 1<<63 - 1

var (
	ErrInvalidRevision = errors.New(
		"invalid monitoring check revision",
	)

	ErrRevisionConflict = errors.New(
		"monitoring check revision conflict",
	)

	ErrRevisionExhausted = errors.New(
		"monitoring check revision exhausted",
	)
)

// withCheckMutation owns the transaction for a trusted
// internal configuration mutation.
//
// Management-facing operations will instead use the
// transaction-scoped methods with session authorization
// and audit recording.
func (r *Repository) withCheckMutation(
	ctx context.Context,
	operation func(*sql.Tx) (Check, error),
) (Check, error) {
	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return Check{}, fmt.Errorf(
			"begin monitoring mutation: %w", err,
		)
	}

	defer tx.Rollback()

	check, err := operation(tx)

	if err != nil {
		return Check{}, err
	}

	if err := tx.Commit(); err != nil {
		return Check{}, fmt.Errorf(
			"commit monitoring mutation: %w", err,
		)
	}

	return check, nil
}

// Update replaces the configuration when the supplied
// revision matches the current persisted revision.
func (r *Repository) Update(
	ctx context.Context,
	id string,
	expectedRevision int64,
	cfg CheckConfig,
) (Check, error) {
	return r.withCheckMutation(
		ctx,
		func(tx *sql.Tx) (Check, error) {
			return r.updateTx(
				ctx, tx, id, expectedRevision, cfg,
			)
		},
	)
}

// SetEnabled changes the enabled status without
// modifying unrelated configuration fields.
func (r *Repository) SetEnabled(
	ctx context.Context,
	id string,
	expectedRevision int64,
	enabled bool,
) (Check, error) {
	return r.withCheckMutation(
		ctx,
		func(tx *sql.Tx) (Check, error) {
			return r.setEnabledTx(
				ctx, tx, id, expectedRevision, enabled,
			)
		},
	)
}

// Delete permanently removes the configuration and its
// associated execution history.
func (r *Repository) Delete(
	ctx context.Context,
	id string,
	expectedRevision int64,
) error {
	_, err := r.withCheckMutation(
		ctx,
		func(tx *sql.Tx) (Check, error) {
			return r.deleteTx(
				ctx, tx, id, expectedRevision,
			)
		},
	)

	return err
}

// lockCheckTx acquires SQLite's writer lock before
// reading the current configuration.
//
// The initial no-op UPDATE does not change the
// configuration revision or timestamps.
//
// Reading before acquiring the writer lock could
// otherwise produce a stale transaction snapshot.
func lockCheckTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
) (Check, error) {
	if !ValidCheckID(id) {
		return Check{}, ErrInvalidCheckID
	}

	if expectedRevision < 1 {
		return Check{}, ErrInvalidRevision
	}

	result, err := tx.ExecContext(
		ctx,
		`UPDATE monitoring_checks
		 SET revision = revision
		 WHERE id = ?`,
		id,
	)

	if err != nil {
		return Check{}, fmt.Errorf(
			"lock monitoring check: %w", err,
		)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		return Check{}, fmt.Errorf(
			"read monitoring lock result: %w", err,
		)
	}

	if affected == 0 {
		return Check{}, ErrCheckNotFound
	}

	if affected != 1 {
		return Check{}, ErrInvalidStoredCheck
	}

	current, err := scanCheck(
		tx.QueryRowContext(
			ctx,
			"SELECT "+checkColumns+
				" FROM monitoring_checks WHERE id = ?",
			id,
		),
	)

	if err != nil {
		return Check{}, fmt.Errorf(
			"read locked monitoring check: %w", err,
		)
	}

	if current.Revision != expectedRevision {
		return Check{}, ErrRevisionConflict
	}

	return current, nil
}

// updateTx performs a configuration update within a
// caller-owned transaction.
func (r *Repository) updateTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
	cfg CheckConfig,
) (Check, error) {
	if err := cfg.Validate(); err != nil {
		return Check{}, err
	}

	current, err := lockCheckTx(
		ctx, tx, id, expectedRevision,
	)

	if err != nil {
		return Check{}, err
	}

	return r.updateLocked(
		ctx, tx, current, cfg,
	)
}

// setEnabledTx preserves every configuration field
// except the requested enabled status.
func (r *Repository) setEnabledTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
	enabled bool,
) (Check, error) {
	current, err := lockCheckTx(
		ctx, tx, id, expectedRevision,
	)

	if err != nil {
		return Check{}, err
	}

	cfg := current.Config
	cfg.Enabled = enabled

	return r.updateLocked(
		ctx, tx, current, cfg,
	)
}

// updateLocked requires a validated current check
// obtained while holding the database writer lock.
func (r *Repository) updateLocked(
	ctx context.Context,
	tx *sql.Tx,
	current Check,
	cfg CheckConfig,
) (Check, error) {
	if err := cfg.Validate(); err != nil {
		return Check{}, err
	}

	// Identical configuration updates do not invalidate
	// existing results or consume another revision.
	if current.Config == cfg {
		return current, nil
	}

	if current.Revision == maxCheckRevision {
		return Check{}, ErrRevisionExhausted
	}

	wallTime := r.now()

	if wallTime.Year() < 1970 ||
		wallTime.Year() > 9999 {
		return Check{}, ErrInvalidClock
	}

	now := wallTime.UnixMilli()

	if !validTimestamp(now) ||
		now < current.UpdatedAt.UnixMilli() {
		return Check{}, ErrInvalidClock
	}

	enabled := 0

	if cfg.Enabled {
		enabled = 1
	}

	revision := current.Revision + 1

	result, err := tx.ExecContext(
		ctx,
		`UPDATE monitoring_checks
		 SET revision = ?,
		     name = ?,
		     type = ?,
		     address = ?,
		     port = ?,
		     path = ?,
		     server_name = ?,
		     interval_seconds = ?,
		     timeout_seconds = ?,
		     enabled = ?,
		     updated_at = ?
		 WHERE id = ?
		   AND revision = ?`,
		revision,
		cfg.Name,
		string(cfg.Type),
		cfg.Address.String(),
		int64(cfg.Port),
		cfg.Path,
		cfg.ServerName,
		int64(cfg.Interval/time.Second),
		int64(cfg.Timeout/time.Second),
		enabled,
		now,
		current.ID,
		current.Revision,
	)

	if err != nil {
		return Check{}, fmt.Errorf(
			"update monitoring check: %w", err,
		)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		return Check{}, fmt.Errorf(
			"read monitoring update result: %w", err,
		)
	}

	if affected != 1 {
		return Check{}, ErrRevisionConflict
	}

	current.Revision = revision
	current.Config = cfg
	current.UpdatedAt = time.UnixMilli(now).UTC()

	return current, nil
}

// deleteTx removes a revision-matched configuration.
//
// It returns the deleted configuration to support
// future transactional administrator audit recording.
func (r *Repository) deleteTx(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	expectedRevision int64,
) (Check, error) {
	current, err := lockCheckTx(
		ctx, tx, id, expectedRevision,
	)

	if err != nil {
		return Check{}, err
	}

	result, err := tx.ExecContext(
		ctx,
		`DELETE FROM monitoring_checks
		 WHERE id = ?
		   AND revision = ?`,
		id,
		expectedRevision,
	)

	if err != nil {
		return Check{}, fmt.Errorf(
			"delete monitoring check: %w", err,
		)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		return Check{}, fmt.Errorf(
			"read monitoring delete result: %w", err,
		)
	}

	if affected != 1 {
		return Check{}, ErrRevisionConflict
	}

	return current, nil
}
