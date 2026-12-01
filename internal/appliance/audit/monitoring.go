package audit

import (
	"context"
	"regexp"

	"github.com/tschleining/rackos/internal/appliance/admin"
)

const (
	EventMonitoringCheckCreated EventType = "monitoring.check.created"

	EventMonitoringCheckUpdated EventType = "monitoring.check.updated"

	EventMonitoringCheckEnabled EventType = "monitoring.check.enabled"

	EventMonitoringCheckDisabled EventType = "monitoring.check.disabled"

	EventMonitoringCheckDeleted EventType = "monitoring.check.deleted"
)

// Monitoring audit targets use canonical lowercase
// UUID version 4 identities.
//
// Validation remains independent of the monitoring
// package to avoid a dependency cycle when monitoring
// administration begins using the audit repository.
var monitoringAuditTargetIDPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

// RecordMonitoringChange records a successful
// administrative monitoring configuration change.
//
// The caller must supply the existing authorized
// database transaction.
//
// The administrator identity must originate from
// transaction-bound session authorization.
//
// Audit events retain only nonsecret historical
// identities and the bounded event classification.
//
// This method does not commit the transaction.
func (r *Repository) RecordMonitoringChange(
	ctx context.Context,
	event EventType,
	administratorID string,
	checkID string,
) error {
	switch event {
	case EventMonitoringCheckCreated,
		EventMonitoringCheckUpdated,
		EventMonitoringCheckEnabled,
		EventMonitoringCheckDisabled,
		EventMonitoringCheckDeleted:

	default:
		return ErrInvalidEvent
	}

	if !admin.IsValidID(administratorID) ||
		!monitoringAuditTargetIDPattern.MatchString(
			checkID,
		) {
		return ErrInvalidEvent
	}

	return r.record(
		ctx,
		event,
		"administrator",
		administratorID,
		"monitoring_check",
		checkID,
	)
}
