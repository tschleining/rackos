package enrollment

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tschleining/rackos/internal/appliance/devices"
)

const (
	PendingTTL = 24 * time.Hour

	pendingTokenPrefix = "rackos_pending_"
)

var (
	ErrInvalidPendingRequest = errors.New(
		"invalid pending enrollment request",
	)

	ErrPendingUnauthenticated = errors.New(
		"invalid pending enrollment credentials",
	)

	pendingIDPattern = regexp.MustCompile(
		`^[0-9a-f]{32}$`,
	)
)

type PendingState string

const (
	StatePending   PendingState = "pending"
	StateApproved  PendingState = "approved"
	StateRejected  PendingState = "rejected"
	StateExpired   PendingState = "expired"
	StateCompleted PendingState = "completed"
)

type PendingEnrollment struct {
	ID           string
	InvitationID string
	Device       devices.DeviceInfo
	State        PendingState
	CreatedAt    time.Time
	ExpiresAt    time.Time

	DecisionBy string
	DecisionAt *time.Time

	CompletedDeviceID string
	CompletedAt       *time.Time
}

type PendingSubmission struct {
	ID              string
	InvitationToken string
	PendingToken    string
	Device          devices.DeviceInfo
}

type PendingRepository struct {
	db  *sql.DB
	now func() time.Time
}

func NewPendingRepository(db *sql.DB) *PendingRepository {
	return &PendingRepository{
		db:  db,
		now: time.Now,
	}
}

type pendingRecord struct {
	enrollment     PendingEnrollment
	pendingHash    []byte
	invitationHash []byte
}

type pendingQueryer interface {
	QueryRowContext(
		context.Context,
		string,
		...any,
	) *sql.Row
}

// Submit consumes an invitation and creates a pending
// enrollment in one transaction.
//
// An authenticated retry of the same submission returns
// the existing enrollment without consuming another
// invitation or creating another request.
func (r *PendingRepository) Submit(
	ctx context.Context,
	request PendingSubmission,
) (PendingEnrollment, error) {
	if !pendingIDPattern.MatchString(request.ID) {
		return PendingEnrollment{}, ErrInvalidPendingRequest
	}

	if err := validatePendingDevice(request.Device); err != nil {
		return PendingEnrollment{}, err
	}

	hash, err := pendingTokenHash(request.PendingToken)
	if err != nil {
		return PendingEnrollment{}, ErrInvalidPendingRequest
	}

	invitationHash, err := tokenHash(
		request.InvitationToken,
	)
	if err != nil {
		return PendingEnrollment{}, err
	}

	return withEnrollmentClock(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock clockObservation,
		) (PendingEnrollment, error) {
			// The clock transaction already holds the writer lock.
			err := consumeInvitationAt(
				ctx,
				tx,
				invitationHash,
				clock,
			)

			if errors.Is(err, ErrInvalidToken) {
				// A consumed invitation may represent an identical
				// submission whose original response was lost.
				existing, lookupErr := loadPendingRecord(
					ctx, tx, request.ID,
				)

				if errors.Is(lookupErr, sql.ErrNoRows) {
					return PendingEnrollment{}, ErrInvalidToken
				}

				if lookupErr != nil {
					return PendingEnrollment{}, lookupErr
				}

				if subtle.ConstantTimeCompare(
					existing.pendingHash, hash[:],
				) != 1 ||
					subtle.ConstantTimeCompare(
						existing.invitationHash, invitationHash[:],
					) != 1 ||
					existing.enrollment.Device != request.Device {
					return PendingEnrollment{}, ErrInvalidToken
				}

				return effectiveState(
					existing.enrollment, clock.effectiveTime(),
				), nil
			}

			if err != nil {
				return PendingEnrollment{}, err
			}

			var invitationID string
			var createdAt int64

			err = tx.QueryRowContext(
				ctx,
				`SELECT id, used_at
			 FROM enrollment_tokens
			 WHERE token_hash = ?`,
				invitationHash[:],
			).Scan(&invitationID, &createdAt)

			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"load consumed invitation: %w", err,
				)
			}

			created := time.UnixMilli(createdAt).UTC()
			expires := created.Add(PendingTTL)

			result, err := tx.ExecContext(
				ctx,
				`INSERT INTO pending_enrollments (
				id,
				invitation_id,
				pending_token_hash,
				hostname,
				os,
				architecture,
				agent_version,
				state,
				created_at,
				expires_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`,
				request.ID,
				invitationID,
				hash[:],
				request.Device.Hostname,
				request.Device.OS,
				request.Device.Architecture,
				request.Device.AgentVersion,
				StatePending,
				created.UnixMilli(),
				expires.UnixMilli(),
			)

			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"create pending enrollment: %w", err,
				)
			}

			affected, err := result.RowsAffected()
			if err != nil {
				return PendingEnrollment{}, fmt.Errorf(
					"read pending enrollment result: %w", err,
				)
			}

			if affected != 1 {
				// The deferred rollback also restores the invitation.
				return PendingEnrollment{}, ErrInvalidPendingRequest
			}

			return effectiveState(
				PendingEnrollment{
					ID:           request.ID,
					InvitationID: invitationID,
					Device:       request.Device,
					State:        StatePending,
					CreatedAt:    created,
					ExpiresAt:    expires,
				},
				clock.effectiveTime(),
			), nil
		},
	)

}

// Status authenticates a pending credential independently
// of invitation and monitoring credentials.
func (r *PendingRepository) Status(
	ctx context.Context,
	id string,
	token string,
) (PendingEnrollment, error) {
	if !pendingIDPattern.MatchString(id) {
		return PendingEnrollment{}, ErrPendingUnauthenticated
	}

	hash, err := pendingTokenHash(token)
	if err != nil {
		return PendingEnrollment{}, ErrPendingUnauthenticated
	}

	return withEnrollmentClock(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock clockObservation,
		) (PendingEnrollment, error) {
			record, err := loadPendingRecord(ctx, tx, id)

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

			return effectiveState(
				record.enrollment, clock.effectiveTime(),
			), nil
		},
	)

}

func effectiveState(
	enrollment PendingEnrollment,
	now time.Time,
) PendingEnrollment {
	switch enrollment.State {
	case StatePending, StateApproved:
		if now.UnixMilli() >= enrollment.ExpiresAt.UnixMilli() {
			enrollment.State = StateExpired
		}
	}

	return enrollment
}

func loadPendingRecord(
	ctx context.Context,
	db pendingQueryer,
	id string,
) (pendingRecord, error) {
	var record pendingRecord

	var createdAt int64
	var expiresAt int64
	var decisionBy sql.NullString
	var decisionAt sql.NullInt64
	var completedDeviceID sql.NullString
	var completedAt sql.NullInt64

	enrollment := &record.enrollment

	err := db.QueryRowContext(
		ctx,
		`SELECT
			p.id,
			p.invitation_id,
			p.pending_token_hash,
			t.token_hash,
			p.hostname,
			p.os,
			p.architecture,
			p.agent_version,
			p.state,
			p.created_at,
			p.expires_at,
			p.decision_by,
			p.decision_at,
			p.completed_device_id,
			p.completed_at
		 FROM pending_enrollments AS p
		 JOIN enrollment_tokens AS t
		   ON t.id = p.invitation_id
		 WHERE p.id = ?`,
		id,
	).Scan(
		&enrollment.ID,
		&enrollment.InvitationID,
		&record.pendingHash,
		&record.invitationHash,
		&enrollment.Device.Hostname,
		&enrollment.Device.OS,
		&enrollment.Device.Architecture,
		&enrollment.Device.AgentVersion,
		&enrollment.State,
		&createdAt,
		&expiresAt,
		&decisionBy,
		&decisionAt,
		&completedDeviceID,
		&completedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return pendingRecord{}, sql.ErrNoRows
	}

	if err != nil {
		return pendingRecord{}, fmt.Errorf(
			"load pending enrollment: %w", err,
		)
	}

	enrollment.CreatedAt = time.UnixMilli(createdAt).UTC()
	enrollment.ExpiresAt = time.UnixMilli(expiresAt).UTC()

	enrollment.DecisionBy = decisionBy.String
	enrollment.DecisionAt = nullablePendingTime(decisionAt)

	enrollment.CompletedDeviceID = completedDeviceID.String
	enrollment.CompletedAt = nullablePendingTime(completedAt)

	return record, nil
}

func nullablePendingTime(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}

	timestamp := time.UnixMilli(value.Int64).UTC()

	return &timestamp
}

func pendingTokenHash(token string) ([32]byte, error) {
	encoded, ok := strings.CutPrefix(
		token, pendingTokenPrefix,
	)

	if !ok || len(encoded) != 43 {
		return [32]byte{}, ErrPendingUnauthenticated
	}

	decoded, err := base64.RawURLEncoding.
		Strict().DecodeString(encoded)

	if err != nil ||
		len(decoded) != 32 ||
		base64.RawURLEncoding.EncodeToString(decoded) != encoded {
		return [32]byte{}, ErrPendingUnauthenticated
	}

	return sha256.Sum256([]byte(token)), nil
}

func validatePendingDevice(info devices.DeviceInfo) error {
	fields := []struct {
		value string
		max   int
	}{
		{info.Hostname, 255},
		{info.OS, 64},
		{info.Architecture, 64},
		{info.AgentVersion, 64},
	}

	for _, field := range fields {
		if field.value == "" ||
			len(field.value) > field.max ||
			!utf8.ValidString(field.value) ||
			strings.TrimSpace(field.value) != field.value {
			return ErrInvalidPendingRequest
		}

		for _, character := range field.value {
			if unicode.IsControl(character) {
				return ErrInvalidPendingRequest
			}
		}
	}

	return nil
}
