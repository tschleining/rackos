package audit

import (
	"context"

	"github.com/tschleining/rackos/internal/appliance/admin"
)

const (
	EventEnrollmentApproved EventType = "enrollment.approved"

	EventEnrollmentRejected EventType = "enrollment.rejected"
)

// RecordEnrollmentDecision records a successful administrator
// decision within the caller's existing transaction.
//
// The request identity is a nonsecret identifier.
func (r *Repository) RecordEnrollmentDecision(
	ctx context.Context,
	event EventType,
	administratorID string,
	requestID string,
) error {
	switch event {
	case EventEnrollmentApproved,
		EventEnrollmentRejected:
	default:
		return ErrInvalidEvent
	}

	if !admin.IsValidID(administratorID) ||
		!isSessionID(requestID) {
		return ErrInvalidEvent
	}

	return r.record(
		ctx,
		event,
		"administrator",
		administratorID,
		"enrollment_request",
		requestID,
	)
}
