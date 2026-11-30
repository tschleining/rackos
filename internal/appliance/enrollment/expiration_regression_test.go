package enrollment

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEnrollmentExpirationSurvivesClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, original :=
		preparePendingDecision(t, db)

	repository.now = func() time.Time {
		return original.ExpiresAt
	}

	expired, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if expired.State != StateExpired {
		t.Fatal("request did not expire")
	}

	// Simulate a new repository instance observing
	// a clock that has moved backward.
	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return original.ExpiresAt.Add(-time.Hour)
	}

	result, err := restarted.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.State != StateExpired {
		t.Fatalf(
			"expired enrollment regained state %q",
			result.State,
		)
	}
}

func TestExpiredEnrollmentCannotBeApprovedAfterClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	seedPendingAdministrator(t, db)

	repository, request, original :=
		preparePendingDecision(t, db)

	repository.now = func() time.Time {
		return original.ExpiresAt
	}

	// Expiration must remain effective even if
	// the first observation is a rejected decision.
	_, err := repository.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf(
			"expected expired decision rejection: %v",
			err,
		)
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return original.ExpiresAt.Add(-time.Hour)
	}

	_, err = restarted.Decide(
		ctx,
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf(
			"expired enrollment became eligible for approval: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t,
		db,
		0,
		"SELECT COUNT(*) FROM audit_events",
	)

	assertNoCompletedDevices(t, db)
}

func TestExpiredApprovalCannotCompleteAfterClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, approved :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	repository.now = func() time.Time {
		return approved.ExpiresAt
	}

	_, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"expected expired completion rejection: %v",
			err,
		)
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return approved.ExpiresAt.Add(-time.Hour)
	}

	_, err = restarted.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"expired approval permitted completion: %v",
			err,
		)
	}

	assertNoCompletedDevices(t, db)
}

func TestAdministrativeExpirationSurvivesClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, original :=
		preparePendingDecision(t, db)

	repository.now = func() time.Time {
		return original.ExpiresAt
	}

	record, err := repository.GetEnrollment(
		ctx,
		request.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if record.State != StateExpired {
		t.Fatal("administrative view did not report expiration")
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return original.ExpiresAt.Add(-time.Hour)
	}

	page, err := restarted.ListEnrollments(
		ctx,
		EnrollmentQuery{
			State: StateExpired,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(page.Items) != 1 ||
		page.Items[0].ID != request.ID ||
		page.Items[0].State != StateExpired {
		t.Fatal("expired enrollment disappeared from expired queue")
	}

	status, err := restarted.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateExpired {
		t.Fatal("agent and administrative expiration states disagree")
	}
}
func TestExpiredInvitationCannotBeConsumedAfterClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	invitation, err := Issue(
		ctx, db, DefaultTTL,
	)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(
		invitation.Token, 1,
	)

	repository := NewPendingRepository(db)

	repository.now = func() time.Time {
		return invitation.ExpiresAt
	}

	_, err = repository.Submit(ctx, request)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf(
			"expected expired invitation rejection: %v",
			err,
		)
	}

	// Even the rejected operation must preserve
	// the clock observation.
	if readTestClock(t, db) <
		invitation.ExpiresAt.UnixMilli() {
		t.Fatal("rejected submission lost clock observation")
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return invitation.ExpiresAt.Add(-time.Minute)
	}

	_, err = restarted.Submit(ctx, request)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf(
			"expired invitation regained eligibility: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM pending_enrollments",
	)

	assertPendingDecisionCount(
		t, db, 1,
		`SELECT COUNT(*)
		 FROM enrollment_tokens
		 WHERE id = ?
		   AND used_at IS NULL`,
		invitation.ID,
	)

	assertNoCompletedDevices(t, db)
}

func TestInvitationCannotBeConsumedBeforeCreation(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	invitation, err := Issue(
		ctx, db, DefaultTTL,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Construct a future-dated invitation without
	// advancing the observed enrollment clock.
	future := invitation.CreatedAt.Add(time.Hour)

	_, err = db.ExecContext(
		ctx,
		`UPDATE enrollment_tokens
		 SET created_at = ?,
		     expires_at = ?
		 WHERE id = ?`,
		future.UnixMilli(),
		future.Add(DefaultTTL).UnixMilli(),
		invitation.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	repository := NewPendingRepository(db)

	repository.now = func() time.Time {
		return invitation.CreatedAt
	}

	request := testPendingSubmission(
		invitation.Token, 1,
	)

	_, err = repository.Submit(ctx, request)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf(
			"future-dated invitation was accepted: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM pending_enrollments",
	)

	assertPendingDecisionCount(
		t, db, 1,
		`SELECT COUNT(*)
		 FROM enrollment_tokens
		 WHERE id = ?
		   AND used_at IS NULL`,
		invitation.ID,
	)
}

func TestInvitationMutationsFailClosedDuringClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	invitation, err := Issue(
		ctx, db, DefaultTTL,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Advance the persistent clock while leaving
	// the actual system clock unchanged.
	future := time.Now().Add(time.Hour)

	_, err = withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return future
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = Issue(ctx, db, DefaultTTL)

	if !errors.Is(
		err,
		ErrInvalidEnrollmentClock,
	) {
		t.Fatalf(
			"issuance succeeded during clock rollback: %v",
			err,
		)
	}

	err = Revoke(ctx, db, invitation.ID)

	if !errors.Is(
		err,
		ErrInvalidEnrollmentClock,
	) {
		t.Fatalf(
			"revocation succeeded during clock rollback: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM enrollment_tokens",
	)

	assertPendingDecisionCount(
		t, db, 1,
		`SELECT COUNT(*)
		 FROM enrollment_tokens
		 WHERE id = ?
		   AND used_at IS NULL
		   AND revoked_at IS NULL`,
		invitation.ID,
	)
}

func TestExpiredSubmissionRetryAfterClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, original :=
		preparePendingDecision(t, db)

	repository.now = func() time.Time {
		return original.ExpiresAt
	}

	expired, err := repository.Status(
		ctx, request.ID, request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if expired.State != StateExpired {
		t.Fatal("request did not expire")
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return original.ExpiresAt.Add(-time.Hour)
	}

	retry, err := restarted.Submit(
		ctx, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	if retry.ID != original.ID ||
		retry.State != StateExpired ||
		!retry.CreatedAt.Equal(original.CreatedAt) ||
		!retry.ExpiresAt.Equal(original.ExpiresAt) {
		t.Fatal("submission retry changed expired enrollment")
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM pending_enrollments",
	)

	assertNoCompletedDevices(t, db)
}
func TestAdministrativeDecisionExpirationSurvivesRollback(
	t *testing.T,
) {
	ctx := context.Background()

	db, repository, sessions, issued, request :=
		prepareAdministrativeEnrollment(t)

	original, err := repository.GetEnrollment(
		ctx, request.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	repository.pending.now = func() time.Time {
		return original.ExpiresAt
	}

	result, err := repository.DecideEnrollment(
		ctx,
		issued.Token(),
		issued.Session,
		request.ID,
		StateApproved,
	)

	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf(
			"expected expired decision rejection: %v",
			err,
		)
	}

	if result.ID != "" {
		t.Fatal("failed decision returned enrollment data")
	}

	if readTestClock(t, db) <
		original.ExpiresAt.UnixMilli() {
		t.Fatal("failed administrative decision lost clock observation")
	}

	restarted := NewAdministrativeRepository(
		db, sessions,
	)

	restarted.pending.now = func() time.Time {
		return original.ExpiresAt.Add(-time.Hour)
	}

	for _, decision := range []PendingState{
		StateApproved,
		StateRejected,
	} {
		_, err := restarted.DecideEnrollment(
			ctx,
			issued.Token(),
			issued.Session,
			request.ID,
			decision,
		)

		if !errors.Is(err, ErrDecisionUnavailable) {
			t.Fatalf(
				"expired request regained decision eligibility: %v",
				err,
			)
		}
	}

	record, err := restarted.GetEnrollment(
		ctx, request.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if record.State != StateExpired ||
		record.DecisionAt != nil ||
		record.DecisionBy != "" {
		t.Fatal("expired request acquired a decision")
	}

	assertAdministrativeDecisionEvents(
		t, db, request.ID, 0,
	)

	assertNoCompletedDevices(t, db)

	current, err := sessions.Validate(
		ctx, issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != issued.Session {
		t.Fatal("failed decision modified administrator session")
	}
}

func TestEnrollmentDecisionExpiresDuringOperation(
	t *testing.T,
) {
	ctx := context.Background()

	for _, decision := range []PendingState{
		StateApproved,
		StateRejected,
	} {
		t.Run(string(decision), func(t *testing.T) {
			db := testDatabase(t)

			seedPendingAdministrator(t, db)

			repository, request, original :=
				preparePendingDecision(t, db)

			samples := 0

			repository.now = func() time.Time {
				samples++

				if samples == 1 {
					return original.ExpiresAt.Add(
						-time.Millisecond,
					)
				}

				return original.ExpiresAt
			}

			// The request is eligible at transaction
			// entry but expires before the decision
			// and audit event can be committed.
			result, err := repository.Decide(
				ctx,
				pendingTestAdministratorID,
				request.ID,
				decision,
			)

			if !errors.Is(
				err,
				ErrDecisionUnavailable,
			) {
				t.Fatalf(
					"decision crossed enrollment deadline: %v",
					err,
				)
			}

			if result.ID != "" {
				t.Fatal("failed decision returned enrollment data")
			}

			if samples < 2 {
				t.Fatal("decision did not recheck clock")
			}

			if readTestClock(t, db) <
				original.ExpiresAt.UnixMilli() {
				t.Fatal("decision rollback lost final clock observation")
			}

			assertPendingDecisionCount(
				t,
				db,
				1,
				`SELECT COUNT(*)
				 FROM pending_enrollments
				 WHERE id = ?
				   AND state = 'pending'
				   AND decision_by IS NULL
				   AND decision_at IS NULL`,
				request.ID,
			)

			assertPendingDecisionCount(
				t, db, 0,
				"SELECT COUNT(*) FROM audit_events",
			)

			assertNoCompletedDevices(t, db)

			// The later observed expiration must
			// survive another backward clock change.
			repository.now = func() time.Time {
				return original.ExpiresAt.Add(
					-time.Hour,
				)
			}

			status, err := repository.Status(
				ctx,
				request.ID,
				request.PendingToken,
			)

			if err != nil ||
				status.State != StateExpired {
				t.Fatalf(
					"expiration did not survive rollback: %v",
					err,
				)
			}
		})
	}
}

func TestEnrollmentCompletionExpiresDuringOperation(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, approved :=
		prepareApprovedEnrollment(t, db)

	samples := 0

	repository.now = func() time.Time {
		samples++

		if samples == 1 {
			return approved.ExpiresAt.Add(
				-time.Millisecond,
			)
		}

		return approved.ExpiresAt
	}

	agentToken := testMonitoringCredential(1)

	result, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"completion crossed enrollment deadline: %v",
			err,
		)
	}

	if result.CompletedDeviceID != "" ||
		result.CompletedAt != nil {
		t.Fatal("failed completion returned registration")
	}

	if samples < 2 {
		t.Fatal("completion did not recheck clock")
	}

	if readTestClock(t, db) <
		approved.ExpiresAt.UnixMilli() {
		t.Fatal("completion rollback lost final clock observation")
	}

	// Device creation and credential activation
	// must both have been rolled back.
	assertNoCompletedDevices(t, db)

	assertPendingDecisionCount(
		t,
		db,
		1,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE id = ?
		   AND state = 'approved'
		   AND completed_device_id IS NULL
		   AND completed_at IS NULL`,
		request.ID,
	)

	// The original administrator approval remains.
	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM audit_events",
	)

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return approved.ExpiresAt.Add(-time.Hour)
	}

	_, err = restarted.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"expired completion regained eligibility: %v",
			err,
		)
	}

	assertNoCompletedDevices(t, db)
}

func TestCompletedEnrollmentRetryDuringClockRollback(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	completed, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)
	if err != nil {
		t.Fatal(err)
	}

	restarted := NewPendingRepository(db)

	restarted.now = func() time.Time {
		return completed.CreatedAt.Add(-time.Hour)
	}

	// Recovery of an already committed registration
	// must remain possible. This operation authenticates
	// the existing credential and activates nothing.
	retry, err := restarted.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)
	if err != nil {
		t.Fatal(err)
	}

	if retry.State != StateCompleted ||
		retry.CompletedDeviceID != completed.CompletedDeviceID ||
		retry.CompletedAt == nil ||
		completed.CompletedAt == nil ||
		!retry.CompletedAt.Equal(*completed.CompletedAt) {
		t.Fatal("completion retry changed registered identity")
	}

	_, err = restarted.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		testMonitoringCredential(2),
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"incorrect monitoring credential accepted: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM audit_events",
	)
}
