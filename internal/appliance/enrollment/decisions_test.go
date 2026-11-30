package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

const pendingTestAdministratorID = "00000000-0000-4000-8000-000000000001"

func seedPendingAdministrator(
	t *testing.T,
	db *sql.DB,
) {
	t.Helper()

	now := time.Now().UnixMilli()

	_, err := db.ExecContext(
		context.Background(),
		`INSERT INTO administrators (
			id,
			username,
			password_scheme,
			password_salt,
			password_hash,
			role,
			created_at,
			updated_at,
			password_changed_at
		) VALUES (
			?,
			'admin',
			'argon2id-v1',
			zeroblob(16),
			zeroblob(32),
			'administrator',
			?,
			?,
			?
		)`,
		pendingTestAdministratorID,
		now,
		now,
		now,
	)

	if err != nil {
		t.Fatal(err)
	}
}

func preparePendingDecision(
	t *testing.T,
	db *sql.DB,
) (*PendingRepository, PendingSubmission, PendingEnrollment) {
	t.Helper()

	ctx := context.Background()

	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(
		invitation.Token, 1,
	)

	result, err := repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	return repository, request, result
}

func assertPendingDecisionCount(
	t *testing.T,
	db *sql.DB,
	want int,
	query string,
	args ...any,
) {
	t.Helper()

	var count int

	err := db.QueryRowContext(
		context.Background(),
		query,
		args...,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != want {
		t.Fatalf(
			"expected %d matching records, got %d",
			want,
			count,
		)
	}
}

func TestPendingAdministratorDecision(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		decision PendingState
		event    string
	}{
		{
			StateApproved,
			"enrollment.approved",
		},
		{
			StateRejected,
			"enrollment.rejected",
		},
	}

	for _, test := range tests {
		t.Run(string(test.decision), func(t *testing.T) {
			db := testDatabase(t)

			seedPendingAdministrator(t, db)

			repository, request, original :=
				preparePendingDecision(t, db)

			result, err := repository.Decide(
				ctx,
				pendingTestAdministratorID,
				request.ID,
				test.decision,
			)

			if err != nil {
				t.Fatal(err)
			}

			if result.State != test.decision ||
				result.DecisionBy != pendingTestAdministratorID ||
				result.DecisionAt == nil {
				t.Fatal("incorrect enrollment decision")
			}

			if !result.ExpiresAt.Equal(
				original.ExpiresAt,
			) {
				t.Fatal("decision modified expiration")
			}

			if result.CompletedDeviceID != "" ||
				result.CompletedAt != nil {
				t.Fatal("decision unexpectedly completed enrollment")
			}

			status, err := repository.Status(
				ctx,
				request.ID,
				request.PendingToken,
			)

			if err != nil {
				t.Fatal(err)
			}

			if status.State != test.decision {
				t.Fatal("decision was not persisted")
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
				pendingTestAdministratorID,
				request.ID,
			)

			assertPendingDecisionCount(
				t, db, 0,
				"SELECT COUNT(*) FROM devices",
			)

			assertPendingDecisionCount(
				t, db, 0,
				"SELECT COUNT(*) FROM agent_credentials",
			)

			// Neither repeated nor conflicting decisions
			// may change an already decided request.
			for _, decision := range []PendingState{
				StateApproved,
				StateRejected,
			} {
				_, err := repository.Decide(
					ctx,
					pendingTestAdministratorID,
					request.ID,
					decision,
				)

				if !errors.Is(
					err, ErrDecisionUnavailable,
				) {
					t.Fatalf(
						"expected decision rejection: %v",
						err,
					)
				}
			}

			assertPendingDecisionCount(
				t, db, 1,
				"SELECT COUNT(*) FROM audit_events",
			)
		})
	}
}

func TestPendingDecisionExpiration(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository, request, original :=
		preparePendingDecision(t, db)

	repository.now = func() time.Time {
		return original.ExpiresAt
	}

	for _, decision := range []PendingState{
		StateApproved,
		StateRejected,
	} {
		_, err := repository.Decide(
			ctx,
			pendingTestAdministratorID,
			request.ID,
			decision,
		)

		if !errors.Is(err, ErrDecisionUnavailable) {
			t.Fatalf(
				"expired decision was not rejected: %v",
				err,
			)
		}
	}

	result, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil || result.State != StateExpired {
		t.Fatalf("incorrect expired status: %v", err)
	}

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM audit_events",
	)
}

func TestPendingDecisionAdministratorValidation(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository, request, _ :=
		preparePendingDecision(t, db)

	_, err := repository.Decide(
		ctx,
		"invalid-administrator",
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("expected invalid administrator: %v", err)
	}

	_, err = repository.Decide(
		ctx,
		"00000000-0000-4000-8000-000000000002",
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf("unknown administrator accepted: %v", err)
	}

	_, err = repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateCompleted,
	)

	if !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("invalid transition accepted: %v", err)
	}

	_, err = db.ExecContext(
		ctx,
		`UPDATE administrators
		 SET disabled_at = updated_at
		 WHERE id = ?`,
		pendingTestAdministratorID,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf("disabled administrator accepted: %v", err)
	}

	result, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil || result.State != StatePending {
		t.Fatalf("invalid decision modified request: %v", err)
	}

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM audit_events",
	)
}

func TestPendingDecisionAuditRollback(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository, request, _ :=
		preparePendingDecision(t, db)

	// Force audit persistence to fail after the
	// enrollment state has been updated.
	_, err := db.ExecContext(
		ctx,
		`CREATE TRIGGER reject_enrollment_audit
		 BEFORE INSERT ON audit_events
		 WHEN NEW.target_kind = 'enrollment_request'
		 BEGIN
		     SELECT RAISE(ABORT, 'test audit failure');
		 END`,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if err == nil {
		t.Fatal("expected audit failure")
	}

	result, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.State != StatePending ||
		result.DecisionAt != nil ||
		result.DecisionBy != "" {
		t.Fatal("failed audit did not roll back decision")
	}

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM audit_events",
	)

	_, err = db.ExecContext(
		ctx,
		"DROP TRIGGER reject_enrollment_audit",
	)

	if err != nil {
		t.Fatal(err)
	}

	// A failed transaction must not prevent a later
	// legitimate administrator decision.
	approved, err := repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if err != nil || approved.State != StateApproved {
		t.Fatalf("decision retry failed: %v", err)
	}
}

func TestPendingConcurrentDecisions(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository, request, _ :=
		preparePendingDecision(t, db)

	start := make(chan struct{})
	results := make(chan error, 2)

	for _, decision := range []PendingState{
		StateApproved,
		StateRejected,
	} {
		go func(decision PendingState) {
			<-start

			_, err := repository.Decide(
				ctx,
				pendingTestAdministratorID,
				request.ID,
				decision,
			)

			results <- err
		}(decision)
	}

	close(start)

	var successes int
	var rejections int

	for i := 0; i < 2; i++ {
		err := <-results

		switch {
		case err == nil:
			successes++

		case errors.Is(err, ErrDecisionUnavailable):
			rejections++

		default:
			t.Fatalf("unexpected decision error: %v", err)
		}
	}

	if successes != 1 || rejections != 1 {
		t.Fatalf(
			"expected one success and one rejection, got %d and %d",
			successes,
			rejections,
		)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM audit_events",
	)

	result, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.State != StateApproved &&
		result.State != StateRejected {
		t.Fatal("unexpected final enrollment state")
	}
}
