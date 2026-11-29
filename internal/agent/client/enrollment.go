package client

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var enrollmentDeviceIDPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

// EnrollmentClient binds an immutable pending enrollment
// to the appliance address and trusted CA stored with it.
//
// Enrollment credentials must never be logged.
type EnrollmentClient struct {
	connection *Client
	pending    state.PendingState
}

func NewEnrollmentClient(
	pending state.PendingState,
) (*EnrollmentClient, error) {
	if err := pending.Validate(); err != nil {
		return nil, err
	}

	connection, err := New(
		pending.ApplianceAddress,
		[]byte(pending.CAPEM),
	)

	if err != nil {
		return nil, err
	}

	return &EnrollmentClient{
		connection: connection,
		pending:    pending,
	}, nil
}

func (c *EnrollmentClient) Close() error {
	return c.connection.Close()
}

// SubmitEnrollment submits or recovers the original
// pending enrollment request.
//
// The original invitation, request identity, pending
// credential and device metadata are reused.
func (c *EnrollmentClient) SubmitEnrollment(
	ctx context.Context,
) (*rackosv1.EnrollmentStatusResponse, error) {
	ctx, cancel := context.WithTimeout(
		ctx, requestTimeout,
	)
	defer cancel()

	ctx = enrollmentAuthorization(
		ctx, c.pending.InvitationToken,
	)

	response, err :=
		c.connection.service.SubmitEnrollment(
			ctx,
			&rackosv1.SubmitEnrollmentRequest{
				RequestId:    c.pending.RequestID,
				PendingToken: c.pending.PendingToken,
				Device: &rackosv1.DeviceInfo{
					Hostname:     c.pending.Device.Hostname,
					Os:           c.pending.Device.OS,
					Architecture: c.pending.Device.Architecture,
					AgentVersion: c.pending.Device.AgentVersion,
				},
			},
		)

	if err != nil {
		return nil, sanitizeEnrollmentRPCError(err)
	}

	if err := validateEnrollmentStatusResponse(
		response,
		c.pending.RequestID,
	); err != nil {
		return nil, err
	}

	return response, nil
}

// GetEnrollmentStatus retrieves the effective enrollment
// state using the pending enrollment credential.
func (c *EnrollmentClient) GetEnrollmentStatus(
	ctx context.Context,
) (*rackosv1.EnrollmentStatusResponse, error) {
	ctx, cancel := context.WithTimeout(
		ctx, requestTimeout,
	)
	defer cancel()

	ctx = enrollmentAuthorization(
		ctx, c.pending.PendingToken,
	)

	response, err :=
		c.connection.service.GetEnrollmentStatus(
			ctx,
			&rackosv1.GetEnrollmentStatusRequest{
				RequestId: c.pending.RequestID,
			},
		)

	if err != nil {
		return nil, sanitizeEnrollmentRPCError(err)
	}

	if err := validateEnrollmentStatusResponse(
		response,
		c.pending.RequestID,
	); err != nil {
		return nil, err
	}

	return response, nil
}

// CompleteEnrollment activates the original monitoring
// credential after administrator approval.
//
// The expected installation identity must originate
// from an authenticated enrollment status response.
func (c *EnrollmentClient) CompleteEnrollment(
	ctx context.Context,
	expectedInstallationID string,
) (*rackosv1.CompleteEnrollmentResponse, error) {
	if !validEnrollmentInstallationID(
		expectedInstallationID,
	) {
		return nil, status.Error(
			codes.InvalidArgument,
			"expected appliance identity is required",
		)
	}

	ctx, cancel := context.WithTimeout(
		ctx, requestTimeout,
	)
	defer cancel()

	ctx = enrollmentAuthorization(
		ctx, c.pending.PendingToken,
	)

	response, err :=
		c.connection.service.CompleteEnrollment(
			ctx,
			&rackosv1.CompleteEnrollmentRequest{
				RequestId:  c.pending.RequestID,
				AgentToken: c.pending.AgentToken,
			},
		)

	if err != nil {
		return nil, sanitizeEnrollmentRPCError(err)
	}

	if err := validateEnrollmentCompletionResponse(
		response,
		c.pending.RequestID,
		expectedInstallationID,
	); err != nil {
		return nil, err
	}

	return response, nil
}

// enrollmentAuthorization deliberately replaces outgoing
// metadata so enrollment requests carry exactly one
// authorization credential.
func enrollmentAuthorization(
	ctx context.Context,
	token string,
) context.Context {
	return metadata.NewOutgoingContext(
		ctx,
		metadata.Pairs(
			"authorization",
			"Bearer "+token,
		),
	)
}

func validateEnrollmentStatusResponse(
	response *rackosv1.EnrollmentStatusResponse,
	expectedRequestID string,
) error {
	if response == nil ||
		response.GetRequestId() != expectedRequestID ||
		!validEnrollmentInstallationID(
			response.GetInstallationId(),
		) {
		return invalidEnrollmentResponse()
	}

	switch response.GetState() {
	case rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED:
	default:
		return invalidEnrollmentResponse()
	}

	expiresAt := response.GetExpiresAt()

	if expiresAt == nil ||
		expiresAt.CheckValid() != nil ||
		expiresAt.AsTime().UnixMilli() <= 0 {
		return invalidEnrollmentResponse()
	}

	return nil
}

func validateEnrollmentCompletionResponse(
	response *rackosv1.CompleteEnrollmentResponse,
	expectedRequestID string,
	expectedInstallationID string,
) error {
	if response == nil ||
		response.GetRequestId() != expectedRequestID ||
		!validEnrollmentInstallationID(
			expectedInstallationID,
		) ||
		response.GetInstallationId() != expectedInstallationID {
		return invalidEnrollmentResponse()
	}

	if !enrollmentDeviceIDPattern.MatchString(
		response.GetDeviceId(),
	) {
		return invalidEnrollmentResponse()
	}

	interval := response.GetHeartbeatIntervalSeconds()

	if interval == 0 || interval > 3600 {
		return invalidEnrollmentResponse()
	}

	return nil
}

func validEnrollmentInstallationID(id string) bool {
	if id == "" ||
		len(id) > 128 ||
		!utf8.ValidString(id) ||
		strings.TrimSpace(id) != id {
		return false
	}

	for _, character := range id {
		if unicode.IsControl(character) {
			return false
		}
	}

	return true
}

func invalidEnrollmentResponse() error {
	return status.Error(
		codes.DataLoss,
		"invalid enrollment response",
	)
}

// sanitizeEnrollmentRPCError preserves the status code
// without exposing remote diagnostic messages or details.
func sanitizeEnrollmentRPCError(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(
			codes.Canceled,
			"enrollment request canceled",
		)

	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(
			codes.DeadlineExceeded,
			"enrollment request deadline exceeded",
		)

	default:
		return status.Error(
			status.Code(err),
			"enrollment RPC failed",
		)
	}
}
