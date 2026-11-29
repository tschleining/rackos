package agentservice

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/enrollment"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func pendingRPCContext(
	ctx context.Context,
	token string,
) context.Context {
	return metadata.NewIncomingContext(
		ctx,
		metadata.Pairs(
			"authorization",
			"Bearer "+token,
		),
	)
}

func pendingRPCTestToken(value byte) string {
	return "rackos_pending_" +
		base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{value}, 32),
		)
}

func TestPendingEnrollmentRPC(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const installationID = "pending-test-appliance"

	service := New(db, installationID)

	invitation, err := enrollment.Issue(
		ctx, db, enrollment.DefaultTTL,
	)

	if err != nil {
		t.Fatal(err)
	}

	const requestID = "00000000000000000000000000000001"

	pendingToken := pendingRPCTestToken(1)

	request := &rackosv1.SubmitEnrollmentRequest{
		RequestId:    requestID,
		PendingToken: pendingToken,
		Device: &rackosv1.DeviceInfo{
			Hostname:     "pending-test-host",
			Os:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	}

	invitationCtx := pendingRPCContext(
		ctx, invitation.Token,
	)

	pendingCtx := pendingRPCContext(
		ctx, pendingToken,
	)

	t.Run("missing invitation credential", func(t *testing.T) {
		_, err := service.SubmitEnrollment(ctx, request)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("invalid device metadata", func(t *testing.T) {
		invalid := proto.Clone(request).(*rackosv1.SubmitEnrollmentRequest)

		invalid.Device.Hostname = " invalid-host"

		_, err := service.SubmitEnrollment(
			invitationCtx, invalid,
		)

		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	response, err := service.SubmitEnrollment(
		invitationCtx, request,
	)

	if err != nil {
		t.Fatal(err)
	}

	if response.GetRequestId() != requestID ||
		response.GetInstallationId() != installationID ||
		response.GetState() !=
			rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING {
		t.Fatal("incorrect submission response")
	}

	if response.GetExpiresAt() == nil {
		t.Fatal("missing enrollment expiration")
	}

	if err := response.GetExpiresAt().CheckValid(); err != nil {
		t.Fatal(err)
	}

	if !response.GetExpiresAt().AsTime().After(time.Now()) {
		t.Fatal("incorrect enrollment expiration")
	}

	t.Run("identical submission retry", func(t *testing.T) {
		retry, err := service.SubmitEnrollment(
			invitationCtx, request,
		)

		if err != nil {
			t.Fatal(err)
		}

		if !proto.Equal(response, retry) {
			t.Fatal("submission retry changed response")
		}
	})

	statusRequest := &rackosv1.GetEnrollmentStatusRequest{
		RequestId: requestID,
	}

	t.Run("authenticated status", func(t *testing.T) {
		result, err := service.GetEnrollmentStatus(
			pendingCtx, statusRequest,
		)

		if err != nil {
			t.Fatal(err)
		}

		if !proto.Equal(response, result) {
			t.Fatal("incorrect enrollment status")
		}
	})

	t.Run("missing pending credential", func(t *testing.T) {
		_, err := service.GetEnrollmentStatus(
			ctx, statusRequest,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("invitation cannot retrieve status", func(t *testing.T) {
		_, err := service.GetEnrollmentStatus(
			invitationCtx, statusRequest,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("incorrect pending credential", func(t *testing.T) {
		wrongCtx := pendingRPCContext(
			ctx, pendingRPCTestToken(2),
		)

		_, err := service.GetEnrollmentStatus(
			wrongCtx, statusRequest,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("unknown request identity", func(t *testing.T) {
		_, err := service.GetEnrollmentStatus(
			pendingCtx,
			&rackosv1.GetEnrollmentStatusRequest{
				RequestId: "00000000000000000000000000000002",
			},
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("pending credential cannot submit", func(t *testing.T) {
		_, err := service.SubmitEnrollment(
			pendingCtx, request,
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("pending credential cannot heartbeat", func(t *testing.T) {
		_, err := service.Heartbeat(
			pendingCtx,
			&rackosv1.HeartbeatRequest{
				DeviceId: "00000000-0000-4000-8000-000000000001",
			},
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	t.Run("completion requires approval", func(t *testing.T) {
		_, err := service.CompleteEnrollment(
			pendingCtx,
			&rackosv1.CompleteEnrollmentRequest{
				RequestId: requestID,
				AgentToken: "rackos_agent_" +
					base64.RawURLEncoding.EncodeToString(
						bytes.Repeat([]byte{1}, 32),
					),
			},
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf("unexpected RPC status: %v", err)
		}
	})

	for _, table := range []string{
		"devices",
		"agent_credentials",
	} {
		var count int

		err := db.QueryRowContext(
			ctx,
			"SELECT COUNT(*) FROM "+table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatalf(
				"pending enrollment modified %s",
				table,
			)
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

	if count != 1 {
		t.Fatal("unexpected pending enrollment count")
	}
}

func TestEnrollmentStatusResponseMapping(t *testing.T) {
	ctx := context.Background()

	service := &Service{
		installationID: "test-installation",
	}

	tests := []struct {
		state enrollment.PendingState
		want  rackosv1.EnrollmentState
	}{
		{
			enrollment.StatePending,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
		},
		{
			enrollment.StateApproved,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
		},
		{
			enrollment.StateRejected,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		},
		{
			enrollment.StateExpired,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		},
		{
			enrollment.StateCompleted,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED,
		},
	}

	for _, test := range tests {
		t.Run(string(test.state), func(t *testing.T) {
			response, err := service.enrollmentStatusResponse(
				ctx,
				enrollment.PendingEnrollment{
					ID:        "00000000000000000000000000000001",
					State:     test.state,
					ExpiresAt: time.UnixMilli(1760000000000),
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			if response.GetState() != test.want {
				t.Fatal("incorrect enrollment state mapping")
			}
		})
	}

	_, err := service.enrollmentStatusResponse(
		ctx,
		enrollment.PendingEnrollment{
			State: enrollment.PendingState("unknown"),
		},
	)

	if status.Code(err) != codes.Internal {
		t.Fatal("unknown enrollment state was not rejected")
	}
}
