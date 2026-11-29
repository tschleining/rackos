package client

import (
	"context"
	"strings"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	clientEnrollmentRequestID = "00000000000000000000000000000001"

	clientEnrollmentDeviceID = "00000000-0000-4000-8000-000000000001"

	clientEnrollmentInstallationID = "test-installation"
)

func testEnrollmentStatusResponse() *rackosv1.EnrollmentStatusResponse {
	return &rackosv1.EnrollmentStatusResponse{
		RequestId:      clientEnrollmentRequestID,
		InstallationId: clientEnrollmentInstallationID,
		State: rackosv1.
			EnrollmentState_ENROLLMENT_STATE_PENDING,
		ExpiresAt: timestamppb.New(
			time.UnixMilli(1800000000000),
		),
	}
}

func testEnrollmentCompletionResponse() *rackosv1.CompleteEnrollmentResponse {
	return &rackosv1.CompleteEnrollmentResponse{
		RequestId:                clientEnrollmentRequestID,
		DeviceId:                 clientEnrollmentDeviceID,
		InstallationId:           clientEnrollmentInstallationID,
		HeartbeatIntervalSeconds: 30,
	}
}

func TestEnrollmentClientRejectInvalidState(t *testing.T) {
	connection, err := NewEnrollmentClient(
		state.PendingState{},
	)

	if err == nil || connection != nil {
		t.Fatal("invalid pending enrollment state accepted")
	}
}

func TestEnrollmentStatusResponseValidation(t *testing.T) {
	for _, enrollmentState := range []rackosv1.EnrollmentState{
		rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED,
	} {
		response := testEnrollmentStatusResponse()
		response.State = enrollmentState

		err := validateEnrollmentStatusResponse(
			response,
			clientEnrollmentRequestID,
		)

		if err != nil {
			t.Fatalf(
				"valid state %v rejected: %v",
				enrollmentState,
				err,
			)
		}
	}

	tests := []struct {
		name   string
		mutate func(*rackosv1.EnrollmentStatusResponse)
	}{
		{
			"missing request identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.RequestId = ""
			},
		},
		{
			"incorrect request identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.RequestId =
					"00000000000000000000000000000002"
			},
		},
		{
			"missing installation identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.InstallationId = ""
			},
		},
		{
			"oversized installation identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.InstallationId = strings.Repeat(
					"a", 129,
				)
			},
		},
		{
			"control character in installation identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.InstallationId = "test\ninstallation"
			},
		},
		{
			"unspecified enrollment state",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.State = rackosv1.
					EnrollmentState_ENROLLMENT_STATE_UNSPECIFIED
			},
		},
		{
			"unknown enrollment state",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.State = rackosv1.EnrollmentState(999)
			},
		},
		{
			"missing expiration",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.ExpiresAt = nil
			},
		},
		{
			"invalid expiration",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.ExpiresAt = &timestamppb.Timestamp{
					Seconds: 1800000000,
					Nanos:   1000000000,
				}
			},
		},
		{
			"zero expiration",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.ExpiresAt = &timestamppb.Timestamp{}
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := testEnrollmentStatusResponse()

			test.mutate(response)

			err := validateEnrollmentStatusResponse(
				response,
				clientEnrollmentRequestID,
			)

			if status.Code(err) != codes.DataLoss {
				t.Fatalf(
					"invalid enrollment status accepted: %v",
					err,
				)
			}
		})
	}

	err := validateEnrollmentStatusResponse(
		nil,
		clientEnrollmentRequestID,
	)

	if status.Code(err) != codes.DataLoss {
		t.Fatal("missing enrollment status response accepted")
	}
}

func TestEnrollmentCompletionResponseValidation(t *testing.T) {
	original := testEnrollmentCompletionResponse()

	if err := validateEnrollmentCompletionResponse(
		original,
		clientEnrollmentRequestID,
		clientEnrollmentInstallationID,
	); err != nil {
		t.Fatalf("valid completion rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*rackosv1.CompleteEnrollmentResponse)
	}{
		{
			"incorrect request identity",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.RequestId = "different-request"
			},
		},
		{
			"missing device identity",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.DeviceId = ""
			},
		},
		{
			"invalid device identity",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.DeviceId = "invalid-device"
			},
		},
		{
			"incorrect UUID version",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.DeviceId =
					"00000000-0000-1000-8000-000000000001"
			},
		},
		{
			"missing installation identity",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.InstallationId = ""
			},
		},
		{
			"mismatched installation identity",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.InstallationId = "different-appliance"
			},
		},
		{
			"zero heartbeat interval",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.HeartbeatIntervalSeconds = 0
			},
		},
		{
			"excessive heartbeat interval",
			func(r *rackosv1.CompleteEnrollmentResponse) {
				r.HeartbeatIntervalSeconds = 3601
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := proto.Clone(original).(*rackosv1.CompleteEnrollmentResponse)

			test.mutate(response)

			err := validateEnrollmentCompletionResponse(
				response,
				clientEnrollmentRequestID,
				clientEnrollmentInstallationID,
			)

			if status.Code(err) != codes.DataLoss {
				t.Fatalf(
					"invalid completion response accepted: %v",
					err,
				)
			}
		})
	}

	err := validateEnrollmentCompletionResponse(
		nil,
		clientEnrollmentRequestID,
		clientEnrollmentInstallationID,
	)

	if status.Code(err) != codes.DataLoss {
		t.Fatal("missing completion response accepted")
	}
}

func TestEnrollmentAuthorizationIsolation(t *testing.T) {
	ctx := metadata.NewOutgoingContext(
		context.Background(),
		metadata.Pairs(
			"authorization", "Bearer old-credential",
			"authorization", "Bearer another-credential",
			"private-header", "private-value",
		),
	)

	ctx = enrollmentAuthorization(
		ctx, "test-enrollment-credential",
	)

	md, ok := metadata.FromOutgoingContext(ctx)

	if !ok {
		t.Fatal("missing enrollment authorization metadata")
	}

	values := md.Get("authorization")

	if len(values) != 1 ||
		values[0] != "Bearer test-enrollment-credential" {
		t.Fatal("incorrect authorization metadata")
	}

	if len(md.Get("private-header")) != 0 {
		t.Fatal("unrelated metadata was forwarded")
	}
}

func TestEnrollmentRPCErrorSanitization(t *testing.T) {
	for _, code := range []codes.Code{
		codes.Unauthenticated,
		codes.PermissionDenied,
		codes.InvalidArgument,
		codes.FailedPrecondition,
		codes.Unimplemented,
		codes.Unavailable,
		codes.Internal,
		codes.Canceled,
		codes.DeadlineExceeded,
	} {
		original := status.Error(
			code,
			"private-server-diagnostic",
		)

		result := sanitizeEnrollmentRPCError(original)

		if status.Code(result) != code {
			t.Fatal("RPC status code was not preserved")
		}

		if strings.Contains(
			result.Error(),
			"private-server-diagnostic",
		) {
			t.Fatal("private RPC diagnostic was exposed")
		}
	}

	if status.Code(
		sanitizeEnrollmentRPCError(context.Canceled),
	) != codes.Canceled {
		t.Fatal("context cancellation code was not preserved")
	}

	if status.Code(
		sanitizeEnrollmentRPCError(context.DeadlineExceeded),
	) != codes.DeadlineExceeded {
		t.Fatal("context deadline code was not preserved")
	}

	if sanitizeEnrollmentRPCError(nil) != nil {
		t.Fatal("successful operation became an error")
	}
}
