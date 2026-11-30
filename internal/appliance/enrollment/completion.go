package enrollment

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/devices"
)

var (
	ErrCompletionUnavailable = errors.New(
		"enrollment completion is unavailable",
	)

	ErrInvalidMonitoringCredential = errors.New(
		"invalid monitoring credential",
	)
)

// Complete activates an approved enrollment.
//
// Device registration, monitoring credential activation,
// and enrollment completion are committed atomically.
//
// Identical authenticated retries return the original
// completed enrollment without creating another device.
func (r *PendingRepository) Complete(
	ctx context.Context,
	requestID string,
	pendingToken string,
	agentToken string,
) (PendingEnrollment, error) {
	if !pendingIDPattern.MatchString(requestID) {
		return PendingEnrollment{}, ErrPendingUnauthenticated
	}

	hash, err := pendingTokenHash(pendingToken)
	if err != nil {
		return PendingEnrollment{}, ErrPendingUnauthenticated
	}

	return withEnrollmentMutation(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock *clockObservation,
		) (PendingEnrollment, error) {
			record, err := loadPendingRecord(
				ctx, tx, requestID,
			)

			if errors.Is(err, sql.ErrNoRows) {
				return PendingEnrollment{}, ErrPendingUnauthenticated
			}

			if err != nil {
				return PendingEnrollment{}, err
			}

			if subtle.ConstantTimeCompare(
				record.pendingHash, hash[:],
			) != 1 {
				return PendingEnrollment{}, ErrPendingUnauthenticated
			}

			result := record.enrollment

			// A completed request is handled separately from
			// first-time credential activation.
			if result.State == StateCompleted {
				if err := credentials.Authenticate(
					ctx,
					tx,
					result.CompletedDeviceID,
					agentToken,
				); err != nil {
					if errors.Is(
						err, credentials.ErrUnauthenticated,
					) {
						return PendingEnrollment{},
							ErrCompletionUnavailable
					}

					return PendingEnrollment{}, fmt.Errorf(
						"authenticate completed enrollment: %w", err,
					)
				}

				return result, nil
			}

			now := clock.wallTime()

			result = effectiveState(
				result,
				clock.effectiveTime(),
			)

			if clock.rolledBack() ||
				result.State != StateApproved ||
				result.DecisionAt == nil ||
				now.UnixMilli() < result.DecisionAt.UnixMilli() {
				return PendingEnrollment{}, ErrCompletionUnavailable
			}

			deviceID, err := newCompletionDeviceID()
			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"generate completed device identity: %w", err,
				)
			}

			deviceRepository := devices.NewRepository(r.db).
				WithTx(tx)

			_, err = deviceRepository.Create(
				ctx,
				deviceID,
				result.Device,
			)

			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"register approved device: %w", err,
				)
			}

			err = credentials.Activate(
				ctx,
				tx,
				deviceID,
				agentToken,
			)

			if err != nil {
				if errors.Is(
					err, credentials.ErrUnauthenticated,
				) || errors.Is(
					err, credentials.ErrCredentialConflict,
				) {
					return PendingEnrollment{},
						ErrInvalidMonitoringCredential
				}

				return PendingEnrollment{}, fmt.Errorf(
					"activate approved agent credential: %w", err,
				)
			}

			// Device and credential writes may take time.
			// Sample the clock again before completing
			// enrollment and publishing the registration.
			if err := clock.refresh(ctx, tx, r.now); err != nil {
				return PendingEnrollment{}, err
			}

			if clock.rolledBack() ||
				clock.effectiveMillis >= result.ExpiresAt.UnixMilli() {
				return PendingEnrollment{}, ErrCompletionUnavailable
			}

			now = clock.wallTime()

			update, err := tx.ExecContext(
				ctx,
				`UPDATE pending_enrollments
				 SET state = 'completed',
				     completed_device_id = ?,
				     completed_at = ?
				 WHERE id = ?
				   AND state = 'approved'
				   AND decision_at <= ?
				   AND expires_at > ?`,
				deviceID,
				now.UnixMilli(),
				requestID,
				now.UnixMilli(),
				now.UnixMilli(),
			)

			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"mark enrollment completed: %w", err,
				)
			}

			affected, err := update.RowsAffected()
			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"read enrollment completion result: %w", err,
				)
			}

			if affected != 1 {
				return PendingEnrollment{}, ErrCompletionUnavailable
			}

			completed, err := loadPendingRecord(
				ctx, tx, requestID,
			)

			if err != nil {
				return PendingEnrollment{}, err
			}

			return completed.enrollment, nil
		},
	)

}

func newCompletionDeviceID() (string, error) {
	var value [16]byte

	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}

	// RFC UUID version 4 and variant bits.
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80

	return fmt.Sprintf(
		"%x-%x-%x-%x-%x",
		value[0:4],
		value[4:6],
		value[6:8],
		value[8:10],
		value[10:16],
	), nil
}
