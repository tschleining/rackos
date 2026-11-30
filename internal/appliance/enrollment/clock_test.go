package enrollment

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func readTestClock(
	t *testing.T,
	db *sql.DB,
) int64 {
	t.Helper()

	var value int64

	err := db.QueryRowContext(
		context.Background(),
		`SELECT high_water
		 FROM enrollment_clock
		 WHERE id = 1`,
	).Scan(&value)

	if err != nil {
		t.Fatal(err)
	}

	return value
}

func captureClock(
	_ context.Context,
	_ *sql.Tx,
	clock clockObservation,
) (clockObservation, error) {
	return clock, nil
}

func TestEnrollmentClockAdvances(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	initial := time.Now().
		UTC().
		Truncate(time.Millisecond)

	first, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return initial
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	if first.rolledBack() {
		t.Fatal("initial clock reported rollback")
	}

	if !first.wallTime().Equal(initial) ||
		!first.effectiveTime().Equal(initial) {
		t.Fatal("incorrect initial clock observation")
	}

	advanced := initial.Add(time.Hour)

	second, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return advanced
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	if second.rolledBack() {
		t.Fatal("advancing clock reported rollback")
	}

	if !second.effectiveTime().Equal(advanced) {
		t.Fatal("clock watermark did not advance")
	}

	if readTestClock(t, db) != advanced.UnixMilli() {
		t.Fatal("advanced clock was not persisted")
	}
}

func TestEnrollmentClockRejectsRollback(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	initial := time.Now().
		UTC().
		Truncate(time.Millisecond)

	_, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return initial
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	earlier := initial.Add(-time.Hour)

	clock, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return earlier
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !clock.rolledBack() {
		t.Fatal("clock rollback was not detected")
	}

	if !clock.wallTime().Equal(earlier) {
		t.Fatal("actual wall time was not preserved")
	}

	if !clock.effectiveTime().Equal(initial) {
		t.Fatal("effective time moved backward")
	}

	if readTestClock(t, db) != initial.UnixMilli() {
		t.Fatal("persisted clock moved backward")
	}
}

func TestEnrollmentClockSurvivesDatabaseRestart(
	t *testing.T,
) {
	ctx := context.Background()
	dir := t.TempDir()

	initial := time.Now().
		UTC().
		Truncate(time.Millisecond)

	db, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	_, observeErr := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return initial
		},
		captureClock,
	)

	closeErr := db.Close()

	if observeErr != nil {
		t.Fatal(observeErr)
	}

	if closeErr != nil {
		t.Fatal(closeErr)
	}

	reopened, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer reopened.Close()

	clock, err := withEnrollmentClock(
		ctx,
		reopened,
		func() time.Time {
			return initial.Add(-time.Hour)
		},
		captureClock,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !clock.rolledBack() {
		t.Fatal("restart lost rollback protection")
	}

	if !clock.effectiveTime().Equal(initial) {
		t.Fatal("restart lost persisted clock")
	}
}

func TestEnrollmentClockSurvivesOperationFailure(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	observed := time.Now().
		UTC().
		Truncate(time.Millisecond)

	expectedErr := errors.New(
		"synthetic operation failure",
	)

	value, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return observed
		},
		func(
			ctx context.Context,
			tx *sql.Tx,
			_ clockObservation,
		) (string, error) {
			_, err := tx.ExecContext(
				ctx,
				`INSERT INTO appliance_metadata (
					key,
					value
				) VALUES (?, ?)`,
				"test.enrollment.rollback",
				"must not persist",
			)

			if err != nil {
				return "", err
			}

			return "must not escape", expectedErr
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf(
			"expected operation error, got %v",
			err,
		)
	}

	if value != "" {
		t.Fatal("failed operation returned a result")
	}

	assertPendingDecisionCount(
		t,
		db,
		0,
		`SELECT COUNT(*)
		 FROM appliance_metadata
		 WHERE key = ?`,
		"test.enrollment.rollback",
	)

	if readTestClock(t, db) != observed.UnixMilli() {
		t.Fatal("operation rollback discarded clock watermark")
	}
}

func TestEnrollmentClockCommitsSuccessfulOperation(
	t *testing.T,
) {
	ctx := context.Background()
	db := testDatabase(t)

	observed := time.Now().
		UTC().
		Truncate(time.Millisecond)

	value, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return observed
		},
		func(
			ctx context.Context,
			tx *sql.Tx,
			_ clockObservation,
		) (string, error) {
			_, err := tx.ExecContext(
				ctx,
				`INSERT INTO appliance_metadata (
					key,
					value
				) VALUES (?, ?)`,
				"test.enrollment.commit",
				"committed",
			)

			if err != nil {
				return "", err
			}

			return "success", nil
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if value != "success" {
		t.Fatal("successful operation lost its result")
	}

	assertPendingDecisionCount(
		t,
		db,
		1,
		`SELECT COUNT(*)
		 FROM appliance_metadata
		 WHERE key = ?`,
		"test.enrollment.commit",
	)

	if readTestClock(t, db) != observed.UnixMilli() {
		t.Fatal("successful operation lost clock watermark")
	}
}

func TestEnrollmentClockInvalidTime(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	executed := false

	_, err := withEnrollmentClock(
		ctx,
		db,
		func() time.Time {
			return time.UnixMilli(0)
		},
		func(
			_ context.Context,
			_ *sql.Tx,
			_ clockObservation,
		) (struct{}, error) {
			executed = true

			return struct{}{}, nil
		},
	)

	if !errors.Is(
		err,
		ErrInvalidEnrollmentClock,
	) {
		t.Fatalf(
			"expected invalid clock error, got %v",
			err,
		)
	}

	if executed {
		t.Fatal("invalid clock permitted operation")
	}

	if readTestClock(t, db) != 0 {
		t.Fatal("invalid clock modified watermark")
	}
}
func TestEnrollmentExpirationSurvivesDatabaseRestart(
	t *testing.T,
) {
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository, request, approved :=
		prepareApprovedEnrollment(t, db)

	// Create another unused invitation before
	// advancing the clock.
	invitation, err := Issue(
		ctx, db, DefaultTTL,
	)
	if err != nil {
		t.Fatal(err)
	}

	unusedRequest := testPendingSubmission(
		invitation.Token, 2,
	)

	agentToken := testMonitoringCredential(1)

	repository.now = func() time.Time {
		return approved.ExpiresAt
	}

	// The first observation of expiration occurs
	// during a failed completion attempt.
	_, err = repository.Complete(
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

	if readTestClock(t, db) !=
		approved.ExpiresAt.UnixMilli() {
		t.Fatal("expiration observation was not persisted")
	}

	assertNoCompletedDevices(t, db)

	// Close all connections before reopening the
	// same database through the production opener.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	restarted := NewPendingRepository(reopened)

	// Simulate clock rollback across restart.
	restarted.now = func() time.Time {
		return approved.CreatedAt.Add(time.Second)
	}

	if readTestClock(t, reopened) !=
		approved.ExpiresAt.UnixMilli() {
		t.Fatal("database restart lost enrollment clock")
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
		t.Fatal("expired approval regained eligibility after restart")
	}

	view, err := restarted.GetEnrollment(
		ctx, request.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if view.State != StateExpired ||
		view.DecisionAt == nil ||
		view.CompletedAt != nil {
		t.Fatal("administrative expiration state changed after restart")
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
		page.Items[0].ID != request.ID {
		t.Fatal("expired approval disappeared from administrative queue")
	}

	// Completion must remain unavailable.
	_, err = restarted.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf(
			"restart permitted expired completion: %v",
			err,
		)
	}

	// The unused invitation must not regain
	// eligibility after the clock rollback.
	_, err = restarted.Submit(
		ctx,
		unusedRequest,
	)

	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf(
			"restart restored expired invitation: %v",
			err,
		)
	}

	assertPendingDecisionCount(
		t,
		reopened,
		1,
		`SELECT COUNT(*)
		 FROM enrollment_tokens
		 WHERE id = ?
		   AND used_at IS NULL`,
		invitation.ID,
	)

	assertPendingDecisionCount(
		t, reopened, 1,
		"SELECT COUNT(*) FROM pending_enrollments",
	)

	assertPendingDecisionCount(
		t, reopened, 1,
		"SELECT COUNT(*) FROM audit_events",
	)

	assertNoCompletedDevices(t, reopened)
}
