package connectors

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

var (
	ErrAdministrativeRepositoryUnavailable = errors.New(
		"administrative connector repository unavailable",
	)

	ErrConnectorAuditFailure = errors.New(
		"connector administrative audit recording failed",
	)
)

// AdministrativeRepository provides session-authorized
// and audited connector configuration mutations.
//
// The connector and session repositories must belong
// to the same authoritative appliance database.
//
// Mutations use the existing authenticated write
// transaction rather than opening independent
// repository transactions.
type AdministrativeRepository struct {
	repository *Repository
	sessions   *session.Repository
}

func NewAdministrativeRepository(
	repository *Repository,
	sessions *session.Repository,
) *AdministrativeRepository {
	return &AdministrativeRepository{
		repository: repository,
		sessions:   sessions,
	}
}

func (r *AdministrativeRepository) available() bool {
	return r != nil &&
		r.repository != nil &&
		r.repository.db != nil &&
		r.repository.now != nil &&
		r.sessions != nil
}

type administrativeMutation func(
	context.Context,
	*sql.Tx,
) (ConnectorCredentialState, audit.EventType, error)

// withAuthorizedMutation combines persistent session
// authorization, connector mutation, and audit
// recording inside one database transaction.
//
// An empty audit event represents an authorized
// operation that did not change persistent state.
//
// Successful mutation state is returned only after
// the authenticated transaction commits.
func (r *AdministrativeRepository) withAuthorizedMutation(
	ctx context.Context,
	token string,
	expected session.Session,
	operation administrativeMutation,
) (ConnectorCredentialState, error) {
	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	if !r.available() || operation == nil {
		return ConnectorCredentialState{},
			ErrAdministrativeRepositoryUnavailable
	}

	var state ConnectorCredentialState

	err := r.sessions.WithAuthenticatedWrite(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
			current session.Session,
		) error {
			next, event, err := operation(
				ctx,
				tx,
			)
			if err != nil {
				return err
			}

			if err := next.Validate(); err != nil {
				return err
			}

			if event != "" {
				err := audit.NewTxRepository(tx).
					RecordConnectorChange(
						ctx,
						event,
						current.AdministratorID,
						next.Connector.ID,
					)

				if err != nil {
					if contextErr := ctx.Err(); contextErr != nil {
						return contextErr
					}

					return ErrConnectorAuditFailure
				}
			}

			state = next

			return nil
		},
	)

	if err != nil {
		return ConnectorCredentialState{}, err
	}

	return state, nil
}

// CreateConnector creates a disabled connector
// without provisioning credentials.
//
// Credential provisioning and enablement require
// separate authorized administrative operations.
func (r *AdministrativeRepository) CreateConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	cfg ConnectorConfig,
) (ConnectorCredentialState, error) {
	cfg.Enabled = false

	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			state, err := r.repository.createTx(
				ctx,
				tx,
				cfg,
			)

			return state,
				audit.EventConnectorCreated,
				err
		},
	)
}

// UpdateConnector replaces ordinary connector
// configuration while preserving the persisted
// enabled state.
//
// Credential-sensitive endpoint changes remain
// subject to the existing connector mutation rules.
//
// Configuration replacement cannot provision,
// replace, or remove credentials.
func (r *AdministrativeRepository) UpdateConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
	cfg ConnectorConfig,
) (ConnectorCredentialState, error) {
	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			current, err := readConnectorState(
				ctx,
				tx,
				id,
			)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			// Ordinary configuration updates
			// cannot implicitly enable or disable
			// a connector.
			cfg.Enabled = current.Connector.Config.Enabled

			next, err := r.repository.mutateConfigTx(
				ctx,
				tx,
				id,
				expectedRevision,
				ConnectorMutation{
					Type:   MutationUpdate,
					Config: &cfg,
				},
			)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			if next.Connector.Revision ==
				current.Connector.Revision {
				return next, "", nil
			}

			return next,
				audit.EventConnectorUpdated,
				nil
		},
	)
}

// SetConnectorEnabled changes the persisted enabled
// state of a revision-matched connector.
//
// Enabling requires provisioned credentials.
//
// Repeating the current enabled state is an
// authorized no-op and does not produce an audit
// event.
func (r *AdministrativeRepository) SetConnectorEnabled(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
	enabled bool,
) (ConnectorCredentialState, error) {
	mutation := MutationDisable
	event := audit.EventConnectorDisabled

	if enabled {
		mutation = MutationEnable
		event = audit.EventConnectorEnabled
	}

	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			next, err := r.repository.mutateConfigTx(
				ctx,
				tx,
				id,
				expectedRevision,
				ConnectorMutation{
					Type: mutation,
				},
			)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			if next.Connector.Revision == expectedRevision {
				return next, "", nil
			}

			return next, event, nil
		},
	)
}

// DeleteConnector removes a revision-matched connector
// and its associated persistent records.
//
// Historical administrative audit records remain
// preserved.
//
// Deletion and audit recording must commit together.
func (r *AdministrativeRepository) DeleteConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
) error {
	_, err := r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (ConnectorCredentialState, audit.EventType, error) {
			current, err := readConnectorState(
				ctx,
				tx,
				id,
			)
			if err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			if err := r.repository.deleteTx(
				ctx,
				tx,
				id,
				expectedRevision,
			); err != nil {
				return ConnectorCredentialState{},
					"",
					err
			}

			return current,
				audit.EventConnectorDeleted,
				nil
		},
	)

	return err
}
