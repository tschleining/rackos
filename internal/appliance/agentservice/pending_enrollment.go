package agentservice

import (
	"context"
	"errors"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/enrollment"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Service) SubmitEnrollment(
	ctx context.Context,
	req *rackosv1.SubmitEnrollmentRequest,
) (*rackosv1.EnrollmentStatusResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	invitationToken, err := bearerToken(ctx)
	if err != nil {
		return nil, err
	}

	info := req.GetDevice()

	if info == nil {
		return nil, status.Error(
			codes.InvalidArgument,
			"device information is required",
		)
	}

	// Preserve the submitted metadata exactly.
	// The pending enrollment repository performs
	// strict validation without normalizing fields.
	request := enrollment.PendingSubmission{
		ID:              req.GetRequestId(),
		InvitationToken: invitationToken,
		PendingToken:    req.GetPendingToken(),
		Device: devices.DeviceInfo{
			Hostname:     info.GetHostname(),
			OS:           info.GetOs(),
			Architecture: info.GetArchitecture(),
			AgentVersion: info.GetAgentVersion(),
		},
	}

	repository := enrollment.NewPendingRepository(s.db)

	result, err := repository.Submit(ctx, request)
	if err != nil {
		return nil, pendingEnrollmentError(ctx, err)
	}

	return s.enrollmentStatusResponse(ctx, result)
}

func (s *Service) GetEnrollmentStatus(
	ctx context.Context,
	req *rackosv1.GetEnrollmentStatusRequest,
) (*rackosv1.EnrollmentStatusResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	token, err := bearerToken(ctx)
	if err != nil {
		return nil, err
	}

	repository := enrollment.NewPendingRepository(s.db)

	result, err := repository.Status(
		ctx,
		req.GetRequestId(),
		token,
	)

	if err != nil {
		return nil, pendingEnrollmentError(ctx, err)
	}

	return s.enrollmentStatusResponse(ctx, result)
}

func (s *Service) enrollmentStatusResponse(
	ctx context.Context,
	result enrollment.PendingEnrollment,
) (*rackosv1.EnrollmentStatusResponse, error) {
	var state rackosv1.EnrollmentState

	switch result.State {
	case enrollment.StatePending:
		state = rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING

	case enrollment.StateApproved:
		state = rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED

	case enrollment.StateRejected:
		state = rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED

	case enrollment.StateExpired:
		state = rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED

	case enrollment.StateCompleted:
		state = rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED

	default:
		return nil, internalError(ctx)
	}

	expiresAt := timestamppb.New(result.ExpiresAt)

	if err := expiresAt.CheckValid(); err != nil {
		return nil, internalError(ctx)
	}

	return &rackosv1.EnrollmentStatusResponse{
		RequestId:      result.ID,
		InstallationId: s.installationID,
		State:          state,
		ExpiresAt:      expiresAt,
	}, nil
}

func pendingEnrollmentError(
	ctx context.Context,
	err error,
) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}

	switch {
	case errors.Is(err, enrollment.ErrInvalidToken):
		return status.Error(
			codes.Unauthenticated,
			"invalid enrollment credential",
		)

	case errors.Is(err, enrollment.ErrPendingUnauthenticated):
		return status.Error(
			codes.Unauthenticated,
			"invalid pending enrollment credentials",
		)

	case errors.Is(err, enrollment.ErrInvalidPendingRequest):
		return status.Error(
			codes.InvalidArgument,
			"invalid pending enrollment request",
		)

	case errors.Is(err, enrollment.ErrInvalidMonitoringCredential):
		return status.Error(
			codes.InvalidArgument,
			"invalid monitoring credential",
		)

	case errors.Is(err, enrollment.ErrCompletionUnavailable):
		return status.Error(
			codes.FailedPrecondition,
			"enrollment completion is unavailable",
		)

	default:
		return internalError(ctx)
	}
}

func (s *Service) CompleteEnrollment(
	ctx context.Context,
	req *rackosv1.CompleteEnrollmentRequest,
) (*rackosv1.CompleteEnrollmentResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	token, err := bearerToken(ctx)
	if err != nil {
		return nil, err
	}

	repository := enrollment.NewPendingRepository(s.db)

	result, err := repository.Complete(
		ctx,
		req.GetRequestId(),
		token,
		req.GetAgentToken(),
	)

	if err != nil {
		return nil, pendingEnrollmentError(ctx, err)
	}

	if result.State != enrollment.StateCompleted ||
		result.CompletedDeviceID == "" ||
		result.CompletedAt == nil {
		return nil, internalError(ctx)
	}

	return &rackosv1.CompleteEnrollmentResponse{
		RequestId:                result.ID,
		DeviceId:                 result.CompletedDeviceID,
		InstallationId:           s.installationID,
		HeartbeatIntervalSeconds: HeartbeatIntervalSeconds,
	}, nil
}
