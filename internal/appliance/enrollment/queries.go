package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	DefaultEnrollmentPageSize = 50
	MaxEnrollmentPageSize     = 100
)

var (
	ErrInvalidEnrollmentQuery = errors.New(
		"invalid enrollment query",
	)

	ErrEnrollmentNotFound = errors.New(
		"enrollment request not found",
	)
)

// EnrollmentView contains only nonsecret administrative
// enrollment information.
//
// Device metadata is supplied by the enrolling agent
// and must not be treated as independently verified.
type EnrollmentView struct {
	ID           string       `json:"id"`
	Hostname     string       `json:"hostname"`
	OS           string       `json:"os"`
	Architecture string       `json:"architecture"`
	AgentVersion string       `json:"agent_version"`
	State        PendingState `json:"state"`

	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`

	DecisionBy string     `json:"decision_by,omitempty"`
	DecisionAt *time.Time `json:"decision_at,omitempty"`

	CompletedDeviceID string     `json:"completed_device_id,omitempty"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}

// EnrollmentCursor identifies the last record returned
// by a page, using the stable enrollment ordering.
type EnrollmentCursor struct {
	CreatedAtMillis int64
	ID              string
}

type EnrollmentQuery struct {
	// Empty state includes all enrollment states.
	State PendingState

	// Zero uses DefaultEnrollmentPageSize.
	Limit int

	// After retrieves records following this cursor
	// in descending creation-time and identity order.
	After *EnrollmentCursor
}

type EnrollmentPage struct {
	Items      []EnrollmentView
	NextCursor *EnrollmentCursor
}

// Explicitly exclude all invitation and credential
// information from administrative query results.
//
// Expiration is evaluated using a persistent enrollment
// clock observation shared by all repository instances.
//
// Rejected and completed enrollments remain terminal
// regardless of their original expiration deadline.
const enrollmentViewCTE = `
	WITH enrollment_view AS (
		SELECT
			id,
			hostname,
			os,
			architecture,
			agent_version,
			CASE
				WHEN state IN ('pending', 'approved')
				     AND expires_at <= ?
				THEN 'expired'
				ELSE state
			END AS state,
			created_at,
			expires_at,
			decision_by,
			decision_at,
			completed_device_id,
			completed_at
		FROM pending_enrollments
	)
`

const enrollmentViewColumns = `
	id,
	hostname,
	os,
	architecture,
	agent_version,
	state,
	created_at,
	expires_at,
	decision_by,
	decision_at,
	completed_device_id,
	completed_at
`

// ListEnrollments returns a bounded page of
// administrative enrollment information.
//
// The caller is responsible for administrator
// authentication and authorization.
func (r *PendingRepository) ListEnrollments(
	ctx context.Context,
	query EnrollmentQuery,
) (EnrollmentPage, error) {
	if !validEnrollmentQueryState(query.State) {
		return EnrollmentPage{}, ErrInvalidEnrollmentQuery
	}

	limit := query.Limit

	if limit == 0 {
		limit = DefaultEnrollmentPageSize
	}

	if limit < 1 || limit > MaxEnrollmentPageSize {
		return EnrollmentPage{}, ErrInvalidEnrollmentQuery
	}

	if query.After != nil {
		if query.After.CreatedAtMillis <= 0 ||
			!pendingIDPattern.MatchString(query.After.ID) {
			return EnrollmentPage{}, ErrInvalidEnrollmentQuery
		}
	}

	return withEnrollmentClock(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock clockObservation,
		) (EnrollmentPage, error) {
			statement := enrollmentViewCTE +
				"SELECT " + enrollmentViewColumns +
				" FROM enrollment_view WHERE 1 = 1"

			args := []any{
				clock.effectiveMillis,
			}

			if query.State != "" {
				statement += " AND state = ?"

				args = append(
					args,
					string(query.State),
				)
			}

			if query.After != nil {
				statement += `
				AND (created_at, id) < (?, ?)
			`

				args = append(
					args,
					query.After.CreatedAtMillis,
					query.After.ID,
				)
			}

			statement += `
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		`

			// Fetch one additional record to determine whether
			// another page exists without performing a count.
			args = append(args, limit+1)

			rows, err := tx.QueryContext(
				ctx,
				statement,
				args...,
			)

			if err != nil {
				return EnrollmentPage{}, fmt.Errorf(
					"list enrollment requests: %w", err,
				)
			}
			defer rows.Close()

			items := make(
				[]EnrollmentView,
				0,
				limit+1,
			)

			for rows.Next() {
				record, err := scanEnrollmentView(rows)

				if err != nil {
					return EnrollmentPage{}, fmt.Errorf(
						"read enrollment request: %w", err,
					)
				}

				items = append(items, record)
			}

			if err := rows.Err(); err != nil {
				return EnrollmentPage{}, fmt.Errorf(
					"iterate enrollment requests: %w", err,
				)
			}

			page := EnrollmentPage{
				Items: items,
			}

			if len(items) > limit {
				page.Items = items[:limit]

				last := page.Items[len(page.Items)-1]

				page.NextCursor = &EnrollmentCursor{
					CreatedAtMillis: last.CreatedAt.UnixMilli(),
					ID:              last.ID,
				}
			}

			return page, nil
		},
	)

}

// GetEnrollment retrieves one administrative enrollment
// record without accessing credential hashes.
//
// The caller is responsible for administrator
// authentication and authorization.
func (r *PendingRepository) GetEnrollment(
	ctx context.Context,
	id string,
) (EnrollmentView, error) {
	if !pendingIDPattern.MatchString(id) {
		return EnrollmentView{}, ErrInvalidEnrollmentQuery
	}

	return withEnrollmentClock(
		ctx,
		r.db,
		r.now,
		func(
			ctx context.Context,
			tx *sql.Tx,
			clock clockObservation,
		) (EnrollmentView, error) {
			row := tx.QueryRowContext(
				ctx,
				enrollmentViewCTE+
					"SELECT "+enrollmentViewColumns+
					" FROM enrollment_view WHERE id = ?",
				clock.effectiveMillis,
				id,
			)

			record, err := scanEnrollmentView(row)

			if errors.Is(err, sql.ErrNoRows) {
				return EnrollmentView{}, ErrEnrollmentNotFound
			}

			if err != nil {
				return EnrollmentView{}, fmt.Errorf(
					"get enrollment request: %w", err,
				)
			}

			return record, nil
		},
	)

}

func validEnrollmentQueryState(value PendingState) bool {
	switch value {
	case "",
		StatePending,
		StateApproved,
		StateRejected,
		StateExpired,
		StateCompleted:
		return true

	default:
		return false
	}
}

type enrollmentViewScanner interface {
	Scan(...any) error
}

func scanEnrollmentView(
	row enrollmentViewScanner,
) (EnrollmentView, error) {
	var record EnrollmentView

	var createdAt int64
	var expiresAt int64

	var decisionBy sql.NullString
	var decisionAt sql.NullInt64

	var completedDeviceID sql.NullString
	var completedAt sql.NullInt64

	err := row.Scan(
		&record.ID,
		&record.Hostname,
		&record.OS,
		&record.Architecture,
		&record.AgentVersion,
		&record.State,
		&createdAt,
		&expiresAt,
		&decisionBy,
		&decisionAt,
		&completedDeviceID,
		&completedAt,
	)

	if err != nil {
		return EnrollmentView{}, err
	}

	switch record.State {
	case StatePending,
		StateApproved,
		StateRejected,
		StateExpired,
		StateCompleted:
	default:
		return EnrollmentView{}, errors.New(
			"invalid stored enrollment state",
		)
	}

	record.CreatedAt =
		time.UnixMilli(createdAt).UTC()

	record.ExpiresAt =
		time.UnixMilli(expiresAt).UTC()

	record.DecisionBy = decisionBy.String

	record.DecisionAt =
		nullablePendingTime(decisionAt)

	record.CompletedDeviceID =
		completedDeviceID.String

	record.CompletedAt =
		nullablePendingTime(completedAt)

	return record, nil
}
