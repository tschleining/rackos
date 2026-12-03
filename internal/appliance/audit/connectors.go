package audit

import (
	"context"
	"regexp"

	"github.com/tschleining/rackos/internal/appliance/admin"
)

const (
	EventConnectorCreated EventType = "connector.created"

	EventConnectorUpdated EventType = "connector.updated"

	EventConnectorEnabled EventType = "connector.enabled"

	EventConnectorDisabled EventType = "connector.disabled"

	EventConnectorCredentialsProvisioned EventType = "connector.credentials.provisioned"

	EventConnectorCredentialsReplaced EventType = "connector.credentials.replaced"

	EventConnectorCredentialsRemoved EventType = "connector.credentials.removed"

	EventConnectorDeleted EventType = "connector.deleted"
)

// Connector audit identity validation remains
// independent of the connector package to avoid
// a circular package dependency.
var connectorAuditTargetIDPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

// RecordConnectorChange records a successful
// administrator-authorized connector mutation.
//
// The administrator identity must originate from
// transaction-bound session authorization.
//
// Only nonsecret historical identities and bounded
// event classifications are accepted.
//
// This method does not commit the transaction.
func (r *Repository) RecordConnectorChange(
	ctx context.Context,
	event EventType,
	administratorID string,
	connectorID string,
) error {
	switch event {
	case EventConnectorCreated,
		EventConnectorUpdated,
		EventConnectorEnabled,
		EventConnectorDisabled,
		EventConnectorCredentialsProvisioned,
		EventConnectorCredentialsReplaced,
		EventConnectorCredentialsRemoved,
		EventConnectorDeleted:
	default:
		return ErrInvalidEvent
	}

	if !admin.IsValidID(administratorID) ||
		!connectorAuditTargetIDPattern.MatchString(
			connectorID,
		) {
		return ErrInvalidEvent
	}

	if r == nil || r.tx == nil {
		return ErrTransactionRequired
	}

	return r.record(
		ctx,
		event,
		"administrator",
		administratorID,
		"connector",
		connectorID,
	)
}
