package agentservice

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/enrollment"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const completionRPCAdministratorID = "00000000-0000-4000-8000-000000000001"

func completionRPCTestToken(value byte) string {
	return "rackos_agent_" +
		base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{value}, 32),
		)
}

func seedCompletionRPCAdministrator(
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
		completionRPCAdministratorID,
		now,
		now,
		now,
	)

	if err != nil {
		t.Fatal(err)
	}
}

func assertCompletionRPCDeviceCount(
	t *testing.T,
	db *sql.DB,
	want int,
) {
	t.Helper()

	for _, table := range []string{
		"devices",
		"agent_credentials",
	} {
		var count int

		err := db.QueryRowContext(
			context.Background(),
			"SELECT COUNT(*) FROM "+table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != want {
			t.Fatalf(
				"expected %d records in %s, got %d",
				want,
				table,
				count,
			)
		}
	}
}

func TestCompleteEnrollmentRPC(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	seedCompletionRPCAdministrator(t, db)

	const installationID = "completion-test-appliance"
	const requestID = "00000000000000000000000000000001"

	service := New(db, installationID)

	repository := enrollment.NewPendingRepository(db)

	invitation, err := enrollment.Issue(
		ctx,
		db,
		enrollment.DefaultTTL,
	)

	if err != nil {
		t.Fatal(err)
	}

	pendingToken := pendingRPCTestToken(1)
	agentToken := completionRPCTestToken(1)

	invitationCtx := pendingRPCContext(
		ctx, invitation.Token,
	)

	pendingCtx := pendingRPCContext(
		ctx, pendingToken,
	)

	agentCtx := pendingRPCContext(
		ctx, agentToken,
	)

	submission, err := service.SubmitEnrollment(
		invitationCtx,
		&rackosv1.SubmitEnrollmentRequest{
			RequestId:    requestID,
			PendingToken: pendingToken,
			Device: &rackosv1.DeviceInfo{
				Hostname:     "completion-test-host",
				Os:           "linux",
				Architecture: "amd64",
				AgentVersion: "0.1.0-dev",
			},
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if submission.GetState() !=
		rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING {
		t.Fatal("incorrect initial enrollment state")
	}

	request := &rackosv1.CompleteEnrollmentRequest{
		RequestId:  requestID,
		AgentToken: agentToken,
	}

	t.Run("missing credential", func(t *testing.T) {
		_, err := service.CompleteEnrollment(
			ctx, request,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("incorrect authentication domain", func(t *testing.T) {
		for _, requestCtx := range []context.Context{
			invitationCtx,
			agentCtx,
			pendingRPCContext(
				ctx, pendingRPCTestToken(2),
			),
		} {
			_, err := service.CompleteEnrollment(
				requestCtx, request,
			)

			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("unexpected RPC status: %v", err)
			}
		}
	})

	t.Run("unknown enrollment", func(t *testing.T) {
		unknown := proto.Clone(request).(*rackosv1.CompleteEnrollmentRequest)

		unknown.RequestId =
			"00000000000000000000000000000002"

		_, err := service.CompleteEnrollment(
			pendingCtx, unknown,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("pending enrollment denied", func(t *testing.T) {
		_, err := service.CompleteEnrollment(
			pendingCtx, request,
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("unexpected RPC status: %v", err)
		}

		assertCompletionRPCDeviceCount(t, db, 0)
	})

	_, err = repository.Decide(
		ctx,
		completionRPCAdministratorID,
		requestID,
		enrollment.StateApproved,
	)

	if err != nil {
		t.Fatal(err)
	}

	approved, err := service.GetEnrollmentStatus(
		pendingCtx,
		&rackosv1.GetEnrollmentStatusRequest{
			RequestId: requestID,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if approved.GetState() !=
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED {
		t.Fatal("incorrect approved enrollment state")
	}

	// Approval alone must not create a registration.
	assertCompletionRPCDeviceCount(t, db, 0)

	t.Run("invalid monitoring credential", func(t *testing.T) {
		for _, token := range []string{
			"",
			"invalid",
			pendingToken,
			invitation.Token,
			agentToken + "=",
		} {
			invalid := proto.Clone(request).(*rackosv1.CompleteEnrollmentRequest)

			invalid.AgentToken = token

			_, err := service.CompleteEnrollment(
				pendingCtx, invalid,
			)

			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("unexpected RPC status: %v", err)
			}

			assertCompletionRPCDeviceCount(t, db, 0)
		}
	})

	t.Run("sanitized persistence failure", func(t *testing.T) {
		_, err := db.ExecContext(
			ctx,
			`CREATE TRIGGER completion_rpc_failure
			 BEFORE INSERT ON agent_credentials
			 BEGIN
			     SELECT RAISE(
			         ABORT, 'private database diagnostic'
			     );
			 END`,
		)

		if err != nil {
			t.Fatal(err)
		}

		defer func() {
			_, err := db.ExecContext(
				ctx,
				"DROP TRIGGER completion_rpc_failure",
			)

			if err != nil {
				t.Error(err)
			}
		}()

		_, err = service.CompleteEnrollment(
			pendingCtx, request,
		)

		if status.Code(err) != codes.Internal {
			t.Fatalf("unexpected RPC status: %v", err)
		}

		if status.Convert(err).Message() !=
			"agent operation failed" {
			t.Fatal("internal diagnostic was not sanitized")
		}

		assertCompletionRPCDeviceCount(t, db, 0)

		result, err := service.GetEnrollmentStatus(
			pendingCtx,
			&rackosv1.GetEnrollmentStatusRequest{
				RequestId: requestID,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if result.GetState() !=
			rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED {
			t.Fatal("failed completion modified approval")
		}
	})

	response, err := service.CompleteEnrollment(
		pendingCtx, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	if response.GetRequestId() != requestID ||
		response.GetDeviceId() == "" ||
		response.GetInstallationId() != installationID ||
		response.GetHeartbeatIntervalSeconds() !=
			HeartbeatIntervalSeconds {
		t.Fatal("incorrect completion response")
	}

	assertCompletionRPCDeviceCount(t, db, 1)

	t.Run("idempotent completion retry", func(t *testing.T) {
		retry, err := service.CompleteEnrollment(
			pendingCtx, request,
		)

		if err != nil {
			t.Fatal(err)
		}

		if !proto.Equal(response, retry) {
			t.Fatal("completion retry changed registration")
		}

		assertCompletionRPCDeviceCount(t, db, 1)
	})

	t.Run("conflicting completion retry", func(t *testing.T) {
		conflict := proto.Clone(request).(*rackosv1.CompleteEnrollmentRequest)

		conflict.AgentToken = completionRPCTestToken(2)

		_, err := service.CompleteEnrollment(
			pendingCtx, conflict,
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("unexpected RPC status: %v", err)
		}

		assertCompletionRPCDeviceCount(t, db, 1)
	})

	t.Run("completed enrollment status", func(t *testing.T) {
		result, err := service.GetEnrollmentStatus(
			pendingCtx,
			&rackosv1.GetEnrollmentStatusRequest{
				RequestId: requestID,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if result.GetState() !=
			rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED {
			t.Fatal("incorrect completed enrollment status")
		}
	})

	heartbeat := &rackosv1.HeartbeatRequest{
		DeviceId: response.GetDeviceId(),
	}

	t.Run("activated monitoring credential", func(t *testing.T) {
		if err := credentials.Authenticate(
			ctx,
			db,
			response.GetDeviceId(),
			agentToken,
		); err != nil {
			t.Fatal(err)
		}

		// Enrollment activates the bearer credential,
		// but telemetry additionally requires a
		// registered TLS client certificate.
		_, err := service.Heartbeat(
			agentCtx,
			heartbeat,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf(
				"bearer-only heartbeat accepted: %v",
				err,
			)
		}
	})

	t.Run("pending credential remains isolated", func(t *testing.T) {
		_, err := service.Heartbeat(
			pendingCtx, heartbeat,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	if err := credentials.Revoke(
		ctx,
		db,
		response.GetDeviceId(),
	); err != nil {
		t.Fatal(err)
	}

	t.Run("revoked credential cannot be restored", func(t *testing.T) {
		_, err := service.CompleteEnrollment(
			pendingCtx, request,
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("unexpected RPC status: %v", err)
		}

		_, err = service.Heartbeat(
			agentCtx, heartbeat,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("revoked credential authenticated: %v", err)
		}

		assertCompletionRPCDeviceCount(t, db, 1)
	})

	_, err = db.ExecContext(
		ctx,
		"DELETE FROM devices WHERE id = ?",
		response.GetDeviceId(),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Run("removed device cannot be restored", func(t *testing.T) {
		_, err := service.CompleteEnrollment(
			pendingCtx, request,
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("unexpected RPC status: %v", err)
		}

		assertCompletionRPCDeviceCount(t, db, 0)
	})
}
