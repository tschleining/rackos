package enrollment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/devices"
)

func testPendingCredential(value byte) string {
	return pendingTokenPrefix +
		base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{value}, 32),
		)
}

func testPendingSubmission(
	invitation string,
	value byte,
) PendingSubmission {
	return PendingSubmission{
		ID:              fmt.Sprintf("%032x", value),
		InvitationToken: invitation,
		PendingToken:    testPendingCredential(value),
		Device: devices.DeviceInfo{
			Hostname:     "rackos-test-host",
			OS:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	}
}

func TestPendingSubmission(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(invitation.Token, 1)

	result, err := repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	if result.ID != request.ID ||
		result.InvitationID != invitation.ID ||
		result.State != StatePending ||
		result.Device != request.Device {
		t.Fatal("incorrect pending enrollment")
	}

	if result.ExpiresAt.Sub(result.CreatedAt) != PendingTTL {
		t.Fatal("incorrect pending enrollment lifetime")
	}

	if result.DecisionAt != nil ||
		result.CompletedAt != nil ||
		result.CompletedDeviceID != "" {
		t.Fatal("new enrollment contains completion information")
	}

	var storedHash []byte

	err = db.QueryRowContext(
		ctx,
		`SELECT pending_token_hash
		 FROM pending_enrollments
		 WHERE id = ?`,
		request.ID,
	).Scan(&storedHash)

	if err != nil {
		t.Fatal(err)
	}

	expectedHash := sha256.Sum256(
		[]byte(request.PendingToken),
	)

	if !bytes.Equal(storedHash, expectedHash[:]) {
		t.Fatal("incorrect stored pending credential hash")
	}

	var consumedAt int64

	err = db.QueryRowContext(
		ctx,
		`SELECT used_at
		 FROM enrollment_tokens
		 WHERE id = ?`,
		invitation.ID,
	).Scan(&consumedAt)

	if err != nil {
		t.Fatal(err)
	}

	if consumedAt != result.CreatedAt.UnixMilli() {
		t.Fatal("invitation consumption timestamp mismatch")
	}

	for _, table := range []string{
		"devices",
		"agent_credentials",
	} {
		var count int

		err := db.QueryRowContext(
			ctx, "SELECT COUNT(*) FROM "+table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatalf("pending enrollment modified %s", table)
		}
	}
}

func TestPendingSubmissionRetry(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(invitation.Token, 1)

	first, err := repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	second, err := repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	if first.ID != second.ID ||
		!first.CreatedAt.Equal(second.CreatedAt) ||
		!first.ExpiresAt.Equal(second.ExpiresAt) {
		t.Fatal("retry did not preserve original enrollment")
	}

	var count int

	err = db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM pending_enrollments",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("retry created duplicate enrollment")
	}

	t.Run("different pending credential", func(t *testing.T) {
		conflict := request
		conflict.PendingToken = testPendingCredential(2)

		_, err := repository.Submit(ctx, conflict)
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("expected invalid token, got %v", err)
		}
	})

	t.Run("different metadata", func(t *testing.T) {
		conflict := request
		conflict.Device.Hostname = "different-host"

		_, err := repository.Submit(ctx, conflict)
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("expected invalid token, got %v", err)
		}
	})

	t.Run("different request identity", func(t *testing.T) {
		conflict := testPendingSubmission(invitation.Token, 3)

		_, err := repository.Submit(ctx, conflict)
		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("expected invalid token, got %v", err)
		}
	})
}

func TestPendingStatusAuthentication(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(invitation.Token, 1)

	_, err = repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	result, err := repository.Status(
		ctx, request.ID, request.PendingToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.ID != request.ID ||
		result.State != StatePending {
		t.Fatal("incorrect authenticated enrollment status")
	}

	for _, token := range []string{
		"",
		"invalid",
		invitation.Token,
		testPendingCredential(2),
		request.PendingToken + "=",
	} {
		_, err := repository.Status(
			ctx, request.ID, token,
		)

		if !errors.Is(err, ErrPendingUnauthenticated) {
			t.Fatalf("expected authentication rejection, got %v", err)
		}
	}

	_, err = repository.Status(
		ctx,
		fmt.Sprintf("%032x", 99),
		request.PendingToken,
	)

	if !errors.Is(err, ErrPendingUnauthenticated) {
		t.Fatalf("expected unknown request rejection, got %v", err)
	}

	err = credentials.Authenticate(
		ctx,
		db,
		"00000000-0000-4000-8000-000000000001",
		request.PendingToken,
	)

	if !errors.Is(err, credentials.ErrUnauthenticated) {
		t.Fatal("pending credential was not rejected")
	}
}

func TestPendingExpiration(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(invitation.Token, 1)

	result, err := repository.Submit(ctx, request)
	if err != nil {
		t.Fatal(err)
	}

	repository.now = func() time.Time {
		return result.ExpiresAt.Add(-time.Millisecond)
	}

	status, err := repository.Status(
		ctx, request.ID, request.PendingToken,
	)

	if err != nil || status.State != StatePending {
		t.Fatalf("request expired prematurely: %v", err)
	}

	repository.now = func() time.Time {
		return result.ExpiresAt
	}

	status, err = repository.Status(
		ctx, request.ID, request.PendingToken,
	)

	if err != nil || status.State != StateExpired {
		t.Fatalf("request did not expire at deadline: %v", err)
	}

	retry, err := repository.Submit(ctx, request)
	if err != nil || retry.State != StateExpired {
		t.Fatalf("expired submission retry changed state: %v", err)
	}

	if !retry.ExpiresAt.Equal(result.ExpiresAt) {
		t.Fatal("retry extended enrollment expiration")
	}

	var storedState string

	err = db.QueryRowContext(
		ctx,
		`SELECT state
		 FROM pending_enrollments
		 WHERE id = ?`,
		request.ID,
	).Scan(&storedState)

	if err != nil {
		t.Fatal(err)
	}

	if storedState != string(StatePending) {
		t.Fatal("status lookup unexpectedly modified database")
	}
}

func TestPendingSubmissionRollback(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	first, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	second, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(first.Token, 1)

	if _, err := repository.Submit(ctx, request); err != nil {
		t.Fatal(err)
	}

	conflict := testPendingSubmission(second.Token, 2)
	conflict.ID = request.ID

	_, err = repository.Submit(ctx, conflict)

	if !errors.Is(err, ErrInvalidPendingRequest) {
		t.Fatalf("expected request conflict, got %v", err)
	}

	// The second invitation must remain usable after
	// the failed insertion.
	valid := testPendingSubmission(second.Token, 2)

	if _, err := repository.Submit(ctx, valid); err != nil {
		t.Fatalf("invitation lost after rollback: %v", err)
	}
}

func TestPendingConcurrentSubmission(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)

	for _, value := range []byte{1, 2} {
		request := testPendingSubmission(
			invitation.Token, value,
		)

		go func(request PendingSubmission) {
			<-start

			_, err := repository.Submit(ctx, request)

			results <- err
		}(request)
	}

	close(start)

	var successes int
	var rejections int

	for i := 0; i < 2; i++ {
		err := <-results

		switch {
		case err == nil:
			successes++

		case errors.Is(err, ErrInvalidToken):
			rejections++

		default:
			t.Fatalf("unexpected submission error: %v", err)
		}
	}

	if successes != 1 || rejections != 1 {
		t.Fatalf(
			"expected one success and one rejection, got %d and %d",
			successes,
			rejections,
		)
	}

	var count int

	err = db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM pending_enrollments",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("concurrent submission created duplicate requests")
	}
}

func TestPendingInvalidDeviceInformation(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	invitation, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	request := testPendingSubmission(invitation.Token, 1)

	for _, hostname := range []string{
		"",
		" host",
		"host ",
		"host\nname",
		"host\x00name",
		string([]byte{0xff}),
		string(bytes.Repeat([]byte{'a'}, 256)),
	} {
		invalid := request
		invalid.Device.Hostname = hostname

		_, err := repository.Submit(ctx, invalid)

		if !errors.Is(err, ErrInvalidPendingRequest) {
			t.Fatalf("expected metadata rejection, got %v", err)
		}
	}

	if _, err := repository.Submit(ctx, request); err != nil {
		t.Fatalf("invalid metadata consumed invitation: %v", err)
	}
}

func TestPendingInvalidInvitations(t *testing.T) {
	ctx := context.Background()
	db := testDatabase(t)
	repository := NewPendingRepository(db)

	expired, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()

	_, err = db.ExecContext(
		ctx,
		`UPDATE enrollment_tokens
		 SET created_at = ?, expires_at = ?
		 WHERE id = ?`,
		now-60000,
		now-1000,
		expired.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	revoked, err := Issue(ctx, db, DefaultTTL)
	if err != nil {
		t.Fatal(err)
	}

	if err := Revoke(ctx, db, revoked.ID); err != nil {
		t.Fatal(err)
	}

	for _, token := range []string{
		"invalid-token",
		expired.Token,
		revoked.Token,
	} {
		request := testPendingSubmission(token, 1)

		_, err := repository.Submit(ctx, request)

		if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("expected invitation rejection, got %v", err)
		}
	}

	var count int

	err = db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM pending_enrollments",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("invalid invitations created pending requests")
	}
}
