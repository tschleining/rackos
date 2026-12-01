package monitoring

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

var ErrAdministrativeRepositoryUnavailable = errors.New(
	"administrative monitoring repository unavailable",
)

// AdministrativeRepository provides session-authorized,
// audited monitoring configuration mutations.
//
// Every mutation uses the transaction supplied by
// the persistent administrator session repository.
//
// The monitoring and session repositories must belong
// to the same appliance database.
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

// CreateCheck creates a disabled monitoring check.
//
// Enabling a check requires a separate authorized
// operation against its current revision.
func (r *AdministrativeRepository) CreateCheck(
	ctx context.Context,
	token string,
	expected session.Session,
	cfg CheckConfig,
) (CheckStatus, error) {
	cfg.Enabled = false

	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (Check, audit.EventType, error) {
			check, err := r.repository.createTx(
				ctx,
				tx,
				cfg,
			)

			return check,
				audit.EventMonitoringCheckCreated,
				err
		},
	)
}

// UpdateCheck replaces the monitoring configuration
// while preserving its persisted enabled state.
//
// The expected revision and enabled state must be
// evaluated while holding the transaction writer lock.
func (r *AdministrativeRepository) UpdateCheck(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
	cfg CheckConfig,
) (CheckStatus, error) {
	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (Check, audit.EventType, error) {
			current, err := lockCheckTx(
				ctx,
				tx,
				id,
				expectedRevision,
			)
			if err != nil {
				return Check{}, "", err
			}

			// Administrative configuration replacement
			// must not implicitly enable or disable checks.
			cfg.Enabled = current.Config.Enabled

			check, err := r.repository.updateLocked(
				ctx,
				tx,
				current,
				cfg,
			)
			if err != nil {
				return Check{}, "", err
			}

			if check.Revision == current.Revision {
				// Identical configuration replacement
				// does not create an audit event.
				return check, "", nil
			}

			return check,
				audit.EventMonitoringCheckUpdated,
				nil
		},
	)
}

// SetCheckEnabled changes only the persisted enabled
// state of a revision-matched monitoring check.
func (r *AdministrativeRepository) SetCheckEnabled(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	expectedRevision int64,
	enabled bool,
) (CheckStatus, error) {
	return r.withAuthorizedMutation(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
		) (Check, audit.EventType, error) {
			check, err := r.repository.setEnabledTx(
				ctx,
				tx,
				id,
				expectedRevision,
				enabled,
			)
			if err != nil {
				return Check{}, "", err
			}

			if check.Revision == expectedRevision {
				return check, "", nil
			}

			event := audit.EventMonitoringCheckDisabled

			if enabled {
				event = audit.EventMonitoringCheckEnabled
			}

			return check, event, nil
		},
	)
}

// DeleteCheck removes a revision-matched monitoring
// configuration and its associated execution history.
//
// Administrative audit records remain preserved.
func (r *AdministrativeRepository) DeleteCheck(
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
		) (Check, audit.EventType, error) {
			check, err := r.repository.deleteTx(
				ctx,
				tx,
				id,
				expectedRevision,
			)

			return check,
				audit.EventMonitoringCheckDeleted,
				err
		},
	)

	return err
}

type administrativeMutation func(
	context.Context,
	*sql.Tx,
) (Check, audit.EventType, error)

// withAuthorizedMutation combines persistent session
// authorization, configuration mutation, audit recording,
// and response construction in one transaction.
//
// An empty event classification represents an authorized
// operation that did not change persisted configuration.
//
// No successful response is returned before commit.
func (r *AdministrativeRepository) withAuthorizedMutation(
	ctx context.Context,
	token string,
	expected session.Session,
	operation administrativeMutation,
) (CheckStatus, error) {
	if r == nil ||
		r.repository == nil ||
		r.repository.db == nil ||
		r.repository.now == nil ||
		r.sessions == nil ||
		operation == nil {
		return CheckStatus{},
			ErrAdministrativeRepositoryUnavailable
	}

	var status CheckStatus

	err := r.sessions.WithAuthenticatedWrite(
		ctx,
		token,
		expected,
		func(
			ctx context.Context,
			tx *sql.Tx,
			current session.Session,
		) error {
			check, event, err := operation(
				ctx,
				tx,
			)
			if err != nil {
				return err
			}

			if event != "" {
				err := audit.NewTxRepository(tx).
					RecordMonitoringChange(
						ctx,
						event,
						current.AdministratorID,
						check.ID,
					)
				if err != nil {
					return err
				}
			}

			// Deleted checks have no current status.
			// Audit recording must still succeed before
			// the deletion transaction can commit.
			if event == audit.EventMonitoringCheckDeleted {
				return nil
			}

			latest, err := latestResultTx(
				ctx,
				tx,
				check,
			)
			if err != nil {
				return err
			}

			status = CheckStatus{
				Check: check,

				State: EffectiveHealth(
					check,
					latest,
					r.repository.now(),
				),

				LatestResult: latest,
			}

			return nil
		},
	)

	if err != nil {
		// Never expose a successful result from a
		// transaction that failed authorization,
		// audit recording, or commit.
		return CheckStatus{}, err
	}

	return status, nil
}
func (r *AdministrativeRepository) ListStatuses(
	ctx context.Context,
) ([]CheckStatus, error) {
	if r == nil || r.repository == nil {
		return nil, ErrAdministrativeRepositoryUnavailable
	}

	return r.repository.ListStatuses(ctx)
}

func (r *AdministrativeRepository) GetStatus(
	ctx context.Context,
	id string,
) (CheckStatus, error) {
	if r == nil || r.repository == nil {
		return CheckStatus{}, ErrAdministrativeRepositoryUnavailable
	}

	return r.repository.GetStatus(ctx, id)
}

func (r *AdministrativeRepository) ListResults(
	ctx context.Context,
	id string,
	query HistoryQuery,
) (HistoryPage, error) {
	if r == nil || r.repository == nil {
		return HistoryPage{}, ErrAdministrativeRepositoryUnavailable
	}

	return r.repository.ListResults(ctx, id, query)
}
