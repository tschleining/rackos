package connectors

import (
	"context"
	"database/sql"

	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// RemoveCredentials removes the active protected
// credential record from a revision-matched connector.
//
// Credential removal disables the connector and
// invalidates its resource snapshot.
//
// Historical collection metadata, credential generation,
// and durable encryption reservations remain preserved.
//
// Removal and administrative audit recording must
// commit within the same authenticated transaction.
func (r *AdministrativeRepository) RemoveCredentials(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
) (ConnectorCredentialState, error) {
	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			next, err := r.repository.removeCredentialsTx(
				ctx,
				tx,
				id,
				expectedRevision,
			)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			// Removing credentials from an already
			// unprovisioned connector is a no-op.
			if next.Connector.Revision == expectedRevision {
				return next, "", nil
			}

			return next,
				audit.EventConnectorCredentialsRemoved,
				nil
		},
	)
}

// authorizeCredentialPreparation verifies persistent
// session authorization before credential preparation
// can consume a durable encryption reservation.
//
// This authorization does not authorize the final
// credential mutation.
//
// The final authenticated write transaction must
// independently revalidate the session.
func (r *AdministrativeRepository) authorizeCredentialPreparation(
	ctx context.Context,
	token string,
	expected session.Session,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if !r.available() {
		return ErrAdministrativeRepositoryUnavailable
	}

	return r.sessions.WithAuthenticatedWrite(
		ctx,
		token,
		expected,
		func(
			context.Context,
			*sql.Tx,
			session.Session,
		) error {
			// Authorization only. Credential preparation
			// must occur outside this transaction.
			return nil
		},
	)
}

// ReplaceCredentials provisions or replaces protected
// credentials for a revision-matched connector.
//
// Credential preparation requires preliminary
// persistent session authorization.
//
// Durable encryption reservations occur outside the
// final authenticated write transaction and are not
// refunded if the final mutation fails.
//
// Credential replacement always leaves the connector
// disabled and invalidates its resource snapshot.
//
// The final connector mutation and administrative
// audit event commit atomically.
func (r *AdministrativeRepository) ReplaceCredentials(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
	cfg ConnectorConfig,
	trust CertificateTrustConfig,
	plaintext []byte,
) (ConnectorCredentialState, error) {
	if err := r.authorizeCredentialPreparation(
		ctx,
		token,
		expected,
	); err != nil {
		return ConnectorCredentialState{}, err
	}

	// Provisioning and replacement must never
	// implicitly activate a connector.
	cfg.Enabled = false

	prepared, err :=
		r.repository.prepareCredentialReplacement(
			ctx,
			id,
			expectedRevision,
			cfg,
			trust,
			plaintext,
		)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			next, err :=
				r.repository.replaceCredentialsTx(
					ctx,
					tx,
					prepared,
				)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			event := audit.EventConnectorCredentialsProvisioned

			if prepared.current.Provisioned {
				event =
					audit.EventConnectorCredentialsReplaced
			}

			return next, event, nil
		},
	)
}
