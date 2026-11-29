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
	return withEnrollmentMutation(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock *clockObservation,
		) (PendingEnrollment, error) {
			return r.decideAt(
				ctx,
				tx,
				clock,
				administratorID,
				requestID,
				decision,
			)
		},
	)
}

// decideAt applies a decision within an existing
// clock-observing operation savepoint.
//
// The caller must authenticate the administrator.
// The state update independently enforces the
// administrator's current enabled status.
func (r *PendingRepository) decideAt(
	ctx context.Context,
	tx *sql.Tx,
	clock *clockObservation,
	administratorID string,
	requestID string,
	decision PendingState,
) (PendingEnrollment, error) {
	if tx == nil ||
		clock == nil ||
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

	// The enrollment clock helper already holds
	// the SQLite writer lock.
	if clock.rolledBack() {
		return PendingEnrollment{}, ErrDecisionUnavailable
	}

	now := clock.wallMillis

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

	// Recheck after the state update and audit write.
	// If the deadline elapsed, the operation
	// savepoint rolls back both changes.
	if err := clock.refresh(ctx, tx, r.now); err != nil {
		return PendingEnrollment{}, err
	}

	if clock.rolledBack() ||
		clock.effectiveMillis >= record.enrollment.ExpiresAt.UnixMilli() {
		return PendingEnrollment{}, ErrDecisionUnavailable
	}

	return record.enrollment, nil
}
