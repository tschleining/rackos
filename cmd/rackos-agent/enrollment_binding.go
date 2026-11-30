package main

import (
	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// bindingFromStatus validates the immutable identity
// information carried by an enrollment response.
func bindingFromStatus(
	pending state.PendingState,
	response *rackosv1.EnrollmentStatusResponse,
) (state.EnrollmentBinding, error) {
	if response == nil {
		return state.EnrollmentBinding{}, status.Error(
			codes.DataLoss,
			"missing enrollment status",
		)
	}

	if response.GetRequestId() != pending.RequestID {
		return state.EnrollmentBinding{},
			errEnrollmentIdentityChanged
	}

	switch response.GetState() {
	case rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED:

	default:
		return state.EnrollmentBinding{}, status.Error(
			codes.DataLoss,
			"unknown enrollment state",
		)
	}

	expiresAt := response.GetExpiresAt()

	// Appliance enrollment deadlines are stored
	// with millisecond precision. Reject timestamps
	// that would lose precision during persistence.
	if expiresAt == nil ||
		expiresAt.CheckValid() != nil ||
		expiresAt.GetNanos()%1000000 != 0 {
		return state.EnrollmentBinding{}, status.Error(
			codes.DataLoss,
			"invalid enrollment deadline",
		)
	}

	binding, err := state.NewEnrollmentBinding(
		response.GetRequestId(),
		response.GetInstallationId(),
		expiresAt.AsTime().UnixMilli(),
	)

	if err != nil {
		return state.EnrollmentBinding{}, status.Error(
			codes.DataLoss,
			"invalid enrollment identity binding",
		)
	}

	return binding, nil
}
