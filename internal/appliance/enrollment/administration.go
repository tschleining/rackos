package enrollment

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tschleining/rackos/internal/appliance/session"
)

// AdministrativeRepository provides management-facing
// enrollment operations.
//
// Reads require authenticated callers. Decisions also
// require persistent session authorization inside the
// same transaction as the decision and audit event.
type AdministrativeRepository struct {
	pending  *PendingRepository
	sessions *session.Repository
}

// NewAdministrativeRepository constructs the
// administrative enrollment repository.
//
// The session repository must use the same database
// and must be the shared appliance session repository.
func NewAdministrativeRepository(
	db *sql.DB,
	sessions *session.Repository,
) *AdministrativeRepository {
	return &AdministrativeRepository{
		pending:  NewPendingRepository(db),
		sessions: sessions,
	}
}

func (r *AdministrativeRepository) ListEnrollments(
	ctx context.Context,
	query EnrollmentQuery,
) (EnrollmentPage, error) {
	return r.pending.ListEnrollments(ctx, query)
}

func (r *AdministrativeRepository) GetEnrollment(
	ctx context.Context,
	id string,
) (EnrollmentView, error) {
	return r.pending.GetEnrollment(ctx, id)
}

// DecideEnrollment applies an administrator decision
// using a valid persistent session.
//
// Neither the administrator identity nor the session
// identity may originate from the mutation payload.
func (r *AdministrativeRepository) DecideEnrollment(
	ctx context.Context,
	token string,
	expected session.Session,
	requestID string,
	decision PendingState,
) (EnrollmentView, error) {
	if r == nil ||
		r.pending == nil ||
		r.sessions == nil {
		return EnrollmentView{}, errors.New(
			"administrative enrollment repository unavailable",
		)
	}

	if !pendingIDPattern.MatchString(requestID) {
		return EnrollmentView{}, ErrInvalidEnrollmentQuery
	}

	switch decision {
	case StateApproved, StateRejected:
	default:
		return EnrollmentView{}, ErrInvalidDecision
	}

	var result EnrollmentView
	var decisionErr error

	err := r.sessions.WithAuthenticatedWrite(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
			current session.Session,
		) error {
			// Check existence within the same writer
			// transaction used for authorization.
			var exists bool

			err := tx.QueryRowContext(
				ctx,
				`SELECT EXISTS (
					SELECT 1
					FROM pending_enrollments
					WHERE id = ?
				)`,
				requestID,
			).Scan(&exists)

			if err != nil {
				return err
			}

			if !exists {
				return ErrEnrollmentNotFound
			}

			// Observe the enrollment clock inside the
			// existing session-authorized transaction.
			//
			// A successfully rolled-back decision failure
			// must not discard the clock observation.
			record, operationErr, transactionErr :=
				runEnrollmentOperation(
					ctx,
					tx,
					r.pending.now,
					func(
						ctx context.Context,
						tx *sql.Tx,
						clock *clockObservation,
					) (PendingEnrollment, error) {
						return r.pending.decideAt(
							ctx,
							tx,
							clock,
							current.AdministratorID,
							requestID,
							decision,
						)
					},
				)

			if transactionErr != nil {
				return transactionErr
			}

			if operationErr != nil {
				// No decision or audit changes remain.
				// Allow the session wrapper to revalidate
				// authorization and commit the watermark.
				decisionErr = operationErr

				return nil
			}

			// Return only the management-safe fields.
			result = EnrollmentView{
				ID:           record.ID,
				Hostname:     record.Device.Hostname,
				OS:           record.Device.OS,
				Architecture: record.Device.Architecture,
				AgentVersion: record.Device.AgentVersion,
				State:        record.State,

				CreatedAt: record.CreatedAt,
				ExpiresAt: record.ExpiresAt,

				DecisionBy: record.DecisionBy,
				DecisionAt: record.DecisionAt,

				CompletedDeviceID: record.CompletedDeviceID,
				CompletedAt:       record.CompletedAt,
			}

			return nil
		},
	)

	if err != nil {
		// Never return a successful decision result
		// when the transaction failed to commit.
		return EnrollmentView{}, err
	}

	// Return the decision failure only after the
	// enclosing session transaction has completed.
	if decisionErr != nil {
		return EnrollmentView{}, decisionErr
	}

	return result, nil
}
