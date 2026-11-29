package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
)

var (
	ErrInvalidDecision = errors.New(
		"invalid enrollment decision",
	)

	ErrDecisionUnavailable = errors.New(
		"enrollment decision is unavailable",
	)
)

// Decide applies an administrator decision and commits
// the associated audit event atomically.
func (r *PendingRepository) Decide(
	ctx context.Context,
	administratorID string,
	requestID string,
	decision PendingState,
) (PendingEnrollment, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"begin enrollment decision: %w", err,
		)
	}
	defer tx.Rollback()

	result, err := r.DecideTx(
		ctx,
		tx,
		administratorID,
		requestID,
		decision,
	)

	if err != nil {
		return PendingEnrollment{}, err
	}

	if err := tx.Commit(); err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"commit enrollment decision: %w", err,
		)
	}

	return result, nil
}

// DecideTx applies an enrollment decision within an existing
// transaction.
//
// The caller must authenticate the administrator before
// calling this method and must roll back on any error.
//
// The administrator's current enabled status is independently
// enforced by the state update.
func (r *PendingRepository) DecideTx(
	ctx context.Context,
	tx *sql.Tx,
	administratorID string,
	requestID string,
	decision PendingState,
) (PendingEnrollment, error) {
	if tx == nil ||
		!admin.IsValidID(administratorID) ||
		!pendingIDPattern.MatchString(requestID) {
		return PendingEnrollment{}, ErrInvalidDecision
	}

	var event audit.EventType

	switch decision {
	case StateApproved:
		event = audit.EventEnrollmentApproved

	case StateRejected:
		event = audit.EventEnrollmentRejected

	default:
		return PendingEnrollment{}, ErrInvalidDecision
	}

	// Acquire the SQLite write transaction before evaluating
	// the enrollment deadline. This prevents another writer
	// from changing the record between the check and update.
	_, err := tx.ExecContext(
		ctx,
		`UPDATE pending_enrollments
		 SET state = state
		 WHERE id = ?`,
		requestID,
	)

	if err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"lock enrollment decision: %w", err,
		)
	}

	now := r.now().UnixMilli()

	result, err := tx.ExecContext(
		ctx,
		`UPDATE pending_enrollments
		 SET state = ?,
		     decision_by = ?,
		     decision_at = ?
		 WHERE id = ?
		   AND state = 'pending'
		   AND created_at <= ?
		   AND expires_at > ?
		   AND EXISTS (
		       SELECT 1
		       FROM administrators
		       WHERE id = ?
		         AND role = 'administrator'
		         AND disabled_at IS NULL
		   )`,
		decision,
		administratorID,
		now,
		requestID,
		now,
		now,
		administratorID,
	)

	if err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"apply enrollment decision: %w", err,
		)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"read enrollment decision result: %w", err,
		)
	}

	if affected != 1 {
		return PendingEnrollment{}, ErrDecisionUnavailable
	}

	auditRepository := audit.NewTxRepository(tx)

	if err := auditRepository.RecordEnrollmentDecision(
		ctx,
		event,
		administratorID,
		requestID,
	); err != nil {
		return PendingEnrollment{}, fmt.Errorf(
			"record enrollment decision: %w", err,
		)
	}

	record, err := loadPendingRecord(
		ctx, tx, requestID,
	)

	if err != nil {
		return PendingEnrollment{}, err
	}

	return record.enrollment, nil
}
