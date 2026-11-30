package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func prepareAdministrativeEnrollment(
	t *testing.T,
) (
	*sql.DB,
	*AdministrativeRepository,
	*session.Repository,
	session.IssuedSession,
	PendingSubmission,
) {
	t.Helper()

	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	account, err := admin.NewRepository(db).Get(
		ctx,
		pendingTestAdministratorID,
	)
	if err != nil {
		t.Fatal(err)
	}

	sessions := session.NewRepository(db)

	// Session issuance is exercised against a
	// synthetic administrator in a test database.
	issued, err := sessions.Issue(
		ctx,
		account,
	)
	if err != nil {
		t.Fatal(err)
	}

	pending := NewPendingRepository(db)

	request, _ := submitEnrollmentQueryFixture(
		t,
		db,
		pending,
		1,
	)

	administration := NewAdministrativeRepository(
		db,
		sessions,
	)

	return db,
		administration,
		sessions,
		issued,
		request
}

func assertAdministrativeDecisionEvents(
	t *testing.T,
	db *sql.DB,
	requestID string,
	want int,
) {
	t.Helper()

	assertPendingDecisionCount(
		t,
		db,
		want,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'enrollment_request'
		   AND target_id = ?
		   AND event_type IN (
			   'enrollment.approved',
			   'enrollment.rejected'
		   )`,
		requestID,
	)
}

func assertAdministrativeEnrollmentPending(
	t *testing.T,
	repository *AdministrativeRepository,
	id string,
) {
	t.Helper()

	record, err := repository.GetEnrollment(
		context.Background(),
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	if record.State != StatePending ||
		record.DecisionBy != "" ||
		record.DecisionAt != nil {
		t.Fatal("failed decision modified enrollment")
	}
}

func TestAdministrativeEnrollmentDecision(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		decision PendingState
		event    string
	}{
		{
			decision: StateApproved,
			event:    "enrollment.approved",
		},
		{
			decision: StateRejected,
			event:    "enrollment.rejected",
		},
	}

	for _, test := range tests {
		t.Run(string(test.decision), func(t *testing.T) {
			db, repository, sessions, issued, request :=
				prepareAdministrativeEnrollment(t)

			record, err := repository.DecideEnrollment(
				ctx,
				issued.Token(),
				issued.Session,
				request.ID,
				test.decision,
			)
			if err != nil {
				t.Fatal(err)
			}

			if record.ID != request.ID ||
				record.State != test.decision ||
				record.Hostname != request.Device.Hostname ||
				record.DecisionBy !=
					issued.Session.AdministratorID ||
				record.DecisionAt == nil {
				t.Fatal("incorrect administrative decision")
			}

			stored, err := repository.GetEnrollment(
				ctx,
				request.ID,
			)
			if err != nil {
				t.Fatal(err)
			}

			if stored.State != record.State ||
				stored.DecisionBy != record.DecisionBy ||
				stored.DecisionAt == nil ||
				!stored.DecisionAt.Equal(
					*record.DecisionAt,
				) {
				t.Fatal("decision response differs from stored state")
			}

			assertPendingDecisionCount(
				t,
				db,
				1,
				`SELECT COUNT(*)
				 FROM audit_events
				 WHERE event_type = ?
				   AND actor_kind = 'administrator'
				   AND actor_id = ?
				   AND target_kind = 'enrollment_request'
				   AND target_id = ?
				   AND outcome = 'success'`,
				test.event,
				issued.Session.AdministratorID,
				request.ID,
			)

			current, err := sessions.Validate(
				ctx,
				issued.Token(),
			)
			if err != nil {
				t.Fatal(err)
			}

			if current != issued.Session {
				t.Fatal("decision modified administrator session")
			}

			// Decisions alone must not register devices
			// or activate monitoring credentials.
			assertPendingDecisionCount(
				t, db, 0,
				"SELECT COUNT(*) FROM devices",
			)

			assertPendingDecisionCount(
				t, db, 0,
				"SELECT COUNT(*) FROM agent_credentials",
			)

			// Repeating a decision cannot generate
			// another successful audit event.
			_, err = repository.DecideEnrollment(
				ctx,
				issued.Token(),
				issued.Session,
				request.ID,
				test.decision,
			)

			if !errors.Is(err, ErrDecisionUnavailable) {
				t.Fatalf(
					"repeated decision was not rejected: %v",
					err,
				)
			}

			assertAdministrativeDecisionEvents(
				t, db, request.ID, 1,
			)
		})
	}
}

func TestAdministrativeEnrollmentInvalidSession(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name   string
		mutate func(
			*testing.T,
			*sql.DB,
			*session.Repository,
			string,
			*session.Session,
		) string
	}{
		{
			name: "invalid credential",
			mutate: func(
				_ *testing.T,
				_ *sql.DB,
				_ *session.Repository,
				_ string,
				_ *session.Session,
			) string {
				return "invalid-token"
			},
		},
		{
			name: "different session identity",
			mutate: func(
				_ *testing.T,
				_ *sql.DB,
				_ *session.Repository,
				token string,
				expected *session.Session,
			) string {
				expected.ID = strings.Repeat("f", 32)

				return token
			},
		},
		{
			name: "different administrator identity",
			mutate: func(
				_ *testing.T,
				_ *sql.DB,
				_ *session.Repository,
				token string,
				expected *session.Session,
			) string {
				expected.AdministratorID =
					"00000000-0000-4000-8000-000000000002"

				return token
			},
		},
		{
			name: "revoked session",
			mutate: func(
				t *testing.T,
				_ *sql.DB,
				sessions *session.Repository,
				token string,
				_ *session.Session,
			) string {
				revoked, err := sessions.Revoke(
					ctx,
					token,
				)
				if err != nil || !revoked {
					t.Fatal("failed to revoke test session")
				}

				return token
			},
		},
		{
			name: "disabled administrator",
			mutate: func(
				t *testing.T,
				db *sql.DB,
				_ *session.Repository,
				token string,
				expected *session.Session,
			) string {
				_, err := db.ExecContext(
					ctx,
					`UPDATE administrators
					 SET disabled_at = updated_at
					 WHERE id = ?`,
					expected.AdministratorID,
				)
				if err != nil {
					t.Fatal(err)
				}

				return token
			},
		},
		{
			name: "changed password revision",
			mutate: func(
				t *testing.T,
				db *sql.DB,
				_ *session.Repository,
				token string,
				expected *session.Session,
			) string {
				_, err := db.ExecContext(
					ctx,
					`UPDATE administrators
					 SET password_changed_at =
					     password_changed_at + 1,
					     updated_at = MAX(
					         updated_at,
					         password_changed_at + 1
					     )
					 WHERE id = ?`,
					expected.AdministratorID,
				)
				if err != nil {
					t.Fatal(err)
				}

				return token
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, repository, sessions, issued, request :=
				prepareAdministrativeEnrollment(t)

			expected := issued.Session

			token := test.mutate(
				t,
				db,
				sessions,
				issued.Token(),
				&expected,
			)

			result, err := repository.DecideEnrollment(
				ctx,
				token,
				expected,
				request.ID,
				StateApproved,
			)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) {
				t.Fatalf(
					"invalid session was not rejected: %v",
					err,
				)
			}

			if result.ID != "" {
				t.Fatal("unauthorized decision returned enrollment information")
			}

			assertAdministrativeEnrollmentPending(
				t,
				repository,
				request.ID,
			)

			assertAdministrativeDecisionEvents(
				t, db, request.ID, 0,
			)
		})
	}
}

func TestAdministrativeEnrollmentInvalidRequest(t *testing.T) {
	ctx := context.Background()

	db, repository, _, issued, request :=
		prepareAdministrativeEnrollment(t)

	tests := []struct {
		id       string
		decision PendingState
		want     error
	}{
		{
			id:       "invalid",
			decision: StateApproved,
			want:     ErrInvalidEnrollmentQuery,
		},
		{
			id:       strings.Repeat("f", 32),
			decision: StateApproved,
			want:     ErrEnrollmentNotFound,
		},
		{
			id:       request.ID,
			decision: StateCompleted,
			want:     ErrInvalidDecision,
		},
		{
			id:       request.ID,
			decision: StatePending,
			want:     ErrInvalidDecision,
		},
	}

	for _, test := range tests {
		_, err := repository.DecideEnrollment(
			ctx,
			issued.Token(),
			issued.Session,
			test.id,
			test.decision,
		)

		if !errors.Is(err, test.want) {
			t.Fatalf(
				"expected %v, got %v",
				test.want,
				err,
			)
		}
	}

	assertAdministrativeEnrollmentPending(
		t,
		repository,
		request.ID,
	)

	assertAdministrativeDecisionEvents(
		t, db, request.ID, 0,
	)
}

func TestAdministrativeEnrollmentAuditRollback(t *testing.T) {
	ctx := context.Background()

	db, repository, _, issued, request :=
		prepareAdministrativeEnrollment(t)

	_, err := db.ExecContext(
		ctx,
		`CREATE TRIGGER fail_administrative_enrollment_audit
		 BEFORE INSERT ON audit_events
		 WHEN NEW.event_type = 'enrollment.approved'
		 BEGIN
		     SELECT RAISE(ABORT, 'simulated audit failure');
		 END`,
	)
	if err != nil {
		t.Fatal(err)
	}

	result, err := repository.DecideEnrollment(
		ctx,
		issued.Token(),
		issued.Session,
		request.ID,
		StateApproved,
	)

	if err == nil {
		t.Fatal("decision succeeded despite audit failure")
	}

	if result.ID != "" {
		t.Fatal("failed transaction returned a decision")
	}

	assertAdministrativeEnrollmentPending(
		t,
		repository,
		request.ID,
	)

	assertAdministrativeDecisionEvents(
		t, db, request.ID, 0,
	)
}

func TestAdministrativeEnrollmentConcurrentDecisions(t *testing.T) {
	ctx := context.Background()

	db, repository, _, issued, request :=
		prepareAdministrativeEnrollment(t)

	type decisionResult struct {
		record EnrollmentView
		err    error
	}

	start := make(chan struct{})
	results := make(chan decisionResult, 2)

	for _, decision := range []PendingState{
		StateApproved,
		StateRejected,
	} {
		go func(decision PendingState) {
			<-start

			record, err := repository.DecideEnrollment(
				ctx,
				issued.Token(),
				issued.Session,
				request.ID,
				decision,
			)

			results <- decisionResult{
				record: record,
				err:    err,
			}
		}(decision)
	}

	close(start)

	var successes int
	var conflicts int
	var winner PendingState

	for i := 0; i < 2; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++
			winner = result.record.State

		case errors.Is(
			result.err,
			ErrDecisionUnavailable,
		):
			conflicts++

		default:
			t.Fatalf(
				"unexpected decision failure: %v",
				result.err,
			)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatal("concurrent decisions did not produce exactly one winner")
	}

	record, err := repository.GetEnrollment(
		ctx,
		request.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if record.State != winner {
		t.Fatal("winning decision differs from stored state")
	}

	assertAdministrativeDecisionEvents(
		t, db, request.ID, 1,
	)

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}
