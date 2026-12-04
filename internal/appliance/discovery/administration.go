package discovery

import (
	"context"
	"database/sql"

	"github.com/tschleining/rackos/internal/appliance/session"
)

type AdministrativeService struct {
	service  *Service
	sessions *session.Repository
}

func NewAdministrativeService(
	service *Service,
	sessions *session.Repository,
) *AdministrativeService {
	return &AdministrativeService{
		service:  service,
		sessions: sessions,
	}
}

func (a *AdministrativeService) Start(
	ctx context.Context,
	token string,
	expected session.Session,
	network string,
) (Job, error) {
	return a.service.start(
		ctx,
		network,
		func(
			ctx context.Context,
			network string,
		) (Job, error) {
			var job Job

			err := a.sessions.WithAuthenticatedWrite(
				ctx,
				token,
				expected,
				func(
					ctx context.Context,
					tx *sql.Tx,
					_ session.Session,
				) error {
					var err error

					job, err = a.service.repository.createTx(
						ctx,
						tx,
						network,
					)

					return err
				},
			)

			if err != nil {
				return Job{}, err
			}

			return job, nil
		},
	)
}

func (a *AdministrativeService) Cancel(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
) error {
	return a.service.requestCancel(
		ctx,
		id,
		func() error {
			return a.sessions.WithAuthenticatedWrite(
				ctx,
				token,
				expected,
				func(
					context.Context,
					*sql.Tx,
					session.Session,
				) error {
					return nil
				},
			)
		},
	)
}

func (a *AdministrativeService) List(
	ctx context.Context,
) ([]Job, error) {
	return a.service.List(ctx)
}

func (a *AdministrativeService) Get(
	ctx context.Context,
	id string,
) (JobDetail, error) {
	return a.service.Get(ctx, id)
}
