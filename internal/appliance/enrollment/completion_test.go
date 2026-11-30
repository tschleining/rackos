package enrollment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/devices"
)

func testMonitoringCredential(value byte) string {
	return "rackos_agent_" +
		base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{value}, 32),
		)
}

func prepareApprovedEnrollment(
	t *testing.T,
	db *sql.DB,
) (*PendingRepository, PendingSubmission, PendingEnrollment) {
	t.Helper()

	seedPendingAdministrator(t, db)

	repository, request, _ :=
		preparePendingDecision(t, db)

	approved, err := repository.Decide(
		context.Background(),
		pendingTestAdministratorID,
		request.ID,
		StateApproved,
	)

	if err != nil {
		t.Fatal(err)
	}

	return repository, request, approved
}

func assertNoCompletedDevices(
	t *testing.T,
	db *sql.DB,
) {
	t.Helper()

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 0,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}

func TestPendingEnrollmentCompletion(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, approved :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	result, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.State != StateCompleted ||
		result.CompletedDeviceID == "" ||
		result.CompletedAt == nil {
		t.Fatal("incorrect completed enrollment")
	}

	if result.DecisionBy != pendingTestAdministratorID ||
		result.DecisionAt == nil ||
		!result.DecisionAt.Equal(*approved.DecisionAt) {
		t.Fatal("completion modified administrator decision")
	}

	if !result.ExpiresAt.Equal(approved.ExpiresAt) {
		t.Fatal("completion modified enrollment deadline")
	}

	device, err := devices.NewRepository(db).Get(
		ctx,
		result.CompletedDeviceID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if device.DeviceInfo != request.Device {
		t.Fatal("incorrect completed device metadata")
	}

	if err := credentials.Authenticate(
		ctx,
		db,
		result.CompletedDeviceID,
		agentToken,
	); err != nil {
		t.Fatalf("monitoring credential is inactive: %v", err)
	}

	var storedHash []byte

	err = db.QueryRowContext(
		ctx,
		`SELECT token_hash
		 FROM agent_credentials
		 WHERE device_id = ?`,
		result.CompletedDeviceID,
	).Scan(&storedHash)

	if err != nil {
		t.Fatal(err)
	}

	expectedHash := sha256.Sum256([]byte(agentToken))

	if !bytes.Equal(storedHash, expectedHash[:]) {
		t.Fatal("incorrect stored monitoring credential hash")
	}

	status, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil ||
		status.State != StateCompleted ||
		status.CompletedDeviceID != result.CompletedDeviceID {
		t.Fatalf("incorrect completed status: %v", err)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}

func TestPendingCompletionRetry(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	first, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	// Simulate a retry after the original enrollment
	// deadline. The registration has already committed.
	repository.now = func() time.Time {
		return first.ExpiresAt.Add(time.Hour)
	}

	second, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if first.CompletedDeviceID != second.CompletedDeviceID ||
		!first.CompletedAt.Equal(*second.CompletedAt) ||
		second.State != StateCompleted {
		t.Fatal("completion retry changed original result")
	}

	_, err = repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		testMonitoringCredential(2),
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf("conflicting retry was accepted: %v", err)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}

func TestPendingCompletionStateRestrictions(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name     string
		decision PendingState
		expired  bool
	}{
		{
			name: "pending",
		},
		{
			name:     "rejected",
			decision: StateRejected,
		},
		{
			name:    "expired pending",
			expired: true,
		},
		{
			name:     "expired approved",
			decision: StateApproved,
			expired:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := testDatabase(t)

			seedPendingAdministrator(t, db)

			repository, request, original :=
				preparePendingDecision(t, db)

			if test.decision != "" {
				_, err := repository.Decide(
					ctx,
					pendingTestAdministratorID,
					request.ID,
					test.decision,
				)

				if err != nil {
					t.Fatal(err)
				}
			}

			if test.expired {
				repository.now = func() time.Time {
					return original.ExpiresAt
				}
			}

			_, err := repository.Complete(
				ctx,
				request.ID,
				request.PendingToken,
				testMonitoringCredential(1),
			)

			if !errors.Is(
				err, ErrCompletionUnavailable,
			) {
				t.Fatalf("unexpected completion result: %v", err)
			}

			assertNoCompletedDevices(t, db)
		})
	}
}

func TestPendingCompletionAuthentication(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	for _, token := range []string{
		"",
		request.InvitationToken,
		testPendingCredential(2),
		agentToken,
	} {
		_, err := repository.Complete(
			ctx,
			request.ID,
			token,
			agentToken,
		)

		if !errors.Is(
			err, ErrPendingUnauthenticated,
		) {
			t.Fatalf("incorrect credential accepted: %v", err)
		}
	}

	_, err := repository.Complete(
		ctx,
		"00000000000000000000000000000002",
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrPendingUnauthenticated) {
		t.Fatalf("unknown request accepted: %v", err)
	}

	assertNoCompletedDevices(t, db)
}

func TestPendingInvalidMonitoringCredential(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	for _, token := range []string{
		"",
		"invalid",
		request.InvitationToken,
		request.PendingToken,
		"rackos_agent_invalid",
		testMonitoringCredential(1) + "=",
	} {
		_, err := repository.Complete(
			ctx,
			request.ID,
			request.PendingToken,
			token,
		)

		if !errors.Is(
			err, ErrInvalidMonitoringCredential,
		) {
			t.Fatalf("invalid monitoring credential accepted: %v", err)
		}

		assertNoCompletedDevices(t, db)

		status, err := repository.Status(
			ctx,
			request.ID,
			request.PendingToken,
		)

		if err != nil || status.State != StateApproved {
			t.Fatalf("failed completion modified approval: %v", err)
		}
	}

	// A subsequent valid completion must still succeed.
	_, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		testMonitoringCredential(1),
	)

	if err != nil {
		t.Fatal(err)
	}
}

func TestPendingCompletionCredentialConflict(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, firstRequest, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	first, err := repository.Complete(
		ctx,
		firstRequest.ID,
		firstRequest.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	secondRequest := testPendingSubmission(
		invitation.Token, 2,
	)

	if _, err := repository.Submit(
		ctx, secondRequest,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := repository.Decide(
		ctx,
		pendingTestAdministratorID,
		secondRequest.ID,
		StateApproved,
	); err != nil {
		t.Fatal(err)
	}

	_, err = repository.Complete(
		ctx,
		secondRequest.ID,
		secondRequest.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrInvalidMonitoringCredential) {
		t.Fatalf("duplicate monitoring credential accepted: %v", err)
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	// The original device must retain its credential.
	if err := credentials.Authenticate(
		ctx,
		db,
		first.CompletedDeviceID,
		agentToken,
	); err != nil {
		t.Fatal(err)
	}

	second, err := repository.Complete(
		ctx,
		secondRequest.ID,
		secondRequest.PendingToken,
		testMonitoringCredential(2),
	)

	if err != nil {
		t.Fatal(err)
	}

	if first.CompletedDeviceID == second.CompletedDeviceID {
		t.Fatal("independent enrollments share a device identity")
	}

	assertPendingDecisionCount(
		t, db, 2,
		"SELECT COUNT(*) FROM devices",
	)
}

func TestPendingCompletionRevokedCredential(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	result, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := credentials.Revoke(
		ctx,
		db,
		result.CompletedDeviceID,
	); err != nil {
		t.Fatal(err)
	}

	for _, token := range []string{
		agentToken,
		testMonitoringCredential(2),
	} {
		_, err := repository.Complete(
			ctx,
			request.ID,
			request.PendingToken,
			token,
		)

		if !errors.Is(err, ErrCompletionUnavailable) {
			t.Fatalf("revoked enrollment was reactivated: %v", err)
		}
	}

	assertPendingDecisionCount(
		t, db, 1,
		`SELECT COUNT(*)
		 FROM agent_credentials
		 WHERE device_id = ?
		   AND revoked_at IS NOT NULL`,
		result.CompletedDeviceID,
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)
}

func TestPendingCompletionRemovedDevice(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	result, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = db.ExecContext(
		ctx,
		"DELETE FROM devices WHERE id = ?",
		result.CompletedDeviceID,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertNoCompletedDevices(t, db)

	_, err = repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if !errors.Is(err, ErrCompletionUnavailable) {
		t.Fatalf("removed device was recreated: %v", err)
	}

	assertNoCompletedDevices(t, db)

	status, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil ||
		status.State != StateCompleted ||
		status.CompletedDeviceID != result.CompletedDeviceID {
		t.Fatal("historical completion identity was lost")
	}
}

func TestPendingCompletionRollback(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	// Fail the final enrollment state update after device
	// registration and credential activation have executed.
	_, err := db.ExecContext(
		ctx,
		`CREATE TRIGGER reject_enrollment_completion
		 BEFORE UPDATE ON pending_enrollments
		 WHEN NEW.state = 'completed'
		 BEGIN
		     SELECT RAISE(ABORT, 'test completion failure');
		 END`,
	)

	if err != nil {
		t.Fatal(err)
	}

	agentToken := testMonitoringCredential(1)

	_, err = repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err == nil {
		t.Fatal("expected enrollment completion failure")
	}

	assertNoCompletedDevices(t, db)

	status, err := repository.Status(
		ctx,
		request.ID,
		request.PendingToken,
	)

	if err != nil ||
		status.State != StateApproved ||
		status.CompletedDeviceID != "" ||
		status.CompletedAt != nil {
		t.Fatal("failed completion modified enrollment state")
	}

	_, err = db.ExecContext(
		ctx,
		"DROP TRIGGER reject_enrollment_completion",
	)

	if err != nil {
		t.Fatal(err)
	}

	result, err := repository.Complete(
		ctx,
		request.ID,
		request.PendingToken,
		agentToken,
	)

	if err != nil || result.State != StateCompleted {
		t.Fatalf("completion retry failed: %v", err)
	}
}

func TestPendingConcurrentCompletion(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	agentToken := testMonitoringCredential(1)

	type completionResult struct {
		enrollment PendingEnrollment
		err        error
	}

	start := make(chan struct{})
	results := make(chan completionResult, 2)

	for i := 0; i < 2; i++ {
		go func() {
			<-start

			result, err := repository.Complete(
				ctx,
				request.ID,
				request.PendingToken,
				agentToken,
			)

			results <- completionResult{
				enrollment: result,
				err:        err,
			}
		}()
	}

	close(start)

	first := <-results
	second := <-results

	if first.err != nil || second.err != nil {
		t.Fatalf(
			"concurrent completion failed: %v, %v",
			first.err,
			second.err,
		)
	}

	if first.enrollment.State != StateCompleted ||
		second.enrollment.State != StateCompleted ||
		first.enrollment.CompletedDeviceID == "" ||
		first.enrollment.CompletedDeviceID !=
			second.enrollment.CompletedDeviceID {
		t.Fatal("concurrent completions returned different identities")
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}
func TestPendingConcurrentConflictingCompletion(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)

	repository, request, _ :=
		prepareApprovedEnrollment(t, db)

	type completionResult struct {
		enrollment PendingEnrollment
		token      string
		err        error
	}

	start := make(chan struct{})
	results := make(chan completionResult, 2)

	for _, value := range []byte{1, 2} {
		token := testMonitoringCredential(value)

		go func(token string) {
			<-start

			result, err := repository.Complete(
				ctx,
				request.ID,
				request.PendingToken,
				token,
			)

			results <- completionResult{
				enrollment: result,
				token:      token,
				err:        err,
			}
		}(token)
	}

	close(start)

	var winner completionResult
	var rejectedToken string
	var successes int
	var rejections int

	for i := 0; i < 2; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++
			winner = result

		case errors.Is(
			result.err, ErrCompletionUnavailable,
		):
			rejections++
			rejectedToken = result.token

		default:
			t.Fatalf(
				"unexpected completion error: %v",
				result.err,
			)
		}
	}

	if successes != 1 || rejections != 1 {
		t.Fatalf(
			"expected one success and one rejection, got %d and %d",
			successes,
			rejections,
		)
	}

	if winner.enrollment.State != StateCompleted ||
		winner.enrollment.CompletedDeviceID == "" {
		t.Fatal("successful completion did not register device")
	}

	deviceID := winner.enrollment.CompletedDeviceID

	if err := credentials.Authenticate(
		ctx,
		db,
		deviceID,
		winner.token,
	); err != nil {
		t.Fatalf("winning credential was not activated: %v", err)
	}

	err := credentials.Authenticate(
		ctx,
		db,
		deviceID,
		rejectedToken,
	)

	if !errors.Is(err, credentials.ErrUnauthenticated) {
		t.Fatal("conflicting credential was activated")
	}

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertPendingDecisionCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)
}
