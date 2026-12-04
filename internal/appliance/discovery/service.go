package discovery

import (
	"context"
	"errors"
	"sync"

	"github.com/tschleining/rackos/internal/appliance/session"
)

type activeJob struct {
	id     string
	cancel context.CancelFunc
	done   chan struct{}

	stopState JobState
}

// Service owns the discovery job lifecycle.
// Only one service should own an appliance database.
type Service struct {
	repository *Repository
	engine     *Engine

	mu     sync.Mutex
	active *activeJob
	closed bool
	fault  error
}

func NewService(
	ctx context.Context,
	repository *Repository,
	engine *Engine,
) (*Service, error) {
	if repository == nil ||
		repository.db == nil ||
		engine == nil {
		return nil, ErrServiceUnavailable
	}

	if err := repository.RecoverInterrupted(
		ctx,
	); err != nil {
		return nil, err
	}

	return &Service{
		repository: repository,
		engine:     engine,
	}, nil
}

func (s *Service) Start(
	ctx context.Context,
	network string,
) (Job, error) {
	return s.start(
		ctx,
		network,
		s.repository.Create,
	)
}

func (s *Service) start(
	ctx context.Context,
	network string,
	create func(context.Context, string) (Job, error),
) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return Job{}, err
	}

	if s.closed || s.fault != nil {
		return Job{}, ErrServiceUnavailable
	}

	if s.active != nil {
		return Job{}, ErrDiscoveryBusy
	}

	if _, err := s.engine.ValidateNetwork(
		network,
	); err != nil {
		return Job{}, err
	}

	// Once accepted, the job belongs to the
	// appliance rather than the HTTP request.
	storageCtx, storageCancel :=
		context.WithTimeout(
			context.Background(),
			StorageTimeout,
		)

	defer storageCancel()

	job, err := create(
		storageCtx,
		network,
	)

	if err != nil {
		if !errors.Is(err, ErrDiscoveryBusy) &&
			!errors.Is(err, session.ErrInvalidSession) {
			// A storage failure can leave the
			// commit outcome uncertain.
			s.fault = ErrRepositoryFailure
		}

		return Job{}, err
	}

	jobCtx, cancel :=
		context.WithCancel(
			context.Background(),
		)

	active := &activeJob{
		id:     job.ID,
		cancel: cancel,
		done:   make(chan struct{}),
	}

	s.active = active

	go s.run(
		jobCtx,
		active,
		job,
	)

	return job, nil
}

func (s *Service) run(
	ctx context.Context,
	active *activeJob,
	job Job,
) {
	result, scanErr := s.engine.Scan(
		ctx,
		job.Network,
	)

	s.mu.Lock()
	defer s.mu.Unlock()

	defer close(active.done)
	defer active.cancel()

	state := JobCompleted
	reason := FailureNone

	var snapshot *ScanResult

	switch {
	case active.stopState != "":
		state = active.stopState

	case errors.Is(
		scanErr,
		context.DeadlineExceeded,
	):
		state = JobFailed
		reason = FailureTimeout

	case scanErr != nil:
		state = JobFailed
		reason = FailureInternal

	case validateScanResult(
		job.Network,
		&result,
	) != nil:
		state = JobFailed
		reason = FailureInternal

	default:
		snapshot = &result
	}

	// The scan context may already be cancelled.
	// Persist terminal state using an independent
	// bounded context.
	storageCtx, cancel :=
		context.WithTimeout(
			context.Background(),
			StorageTimeout,
		)

	defer cancel()

	err := s.repository.Finish(
		storageCtx,
		job.ID,
		state,
		reason,
		snapshot,
	)

	if err != nil {
		// Fail closed rather than accepting
		// another job with uncertain state.
		s.fault = ErrRepositoryFailure
	}

	s.active = nil
}

func (s *Service) Cancel(
	ctx context.Context,
	id string,
) error {
	return s.requestCancel(
		ctx,
		id,
		func() error {
			return nil
		},
	)
}

func (s *Service) requestCancel(
	ctx context.Context,
	id string,
	authorize func() error,
) error {
	if !IsJobID(id) {
		return ErrInvalidJob
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	if s.closed || s.fault != nil {
		return ErrServiceUnavailable
	}

	if err := authorize(); err != nil {
		return err
	}

	if s.active == nil ||
		s.active.id != id {
		return ErrJobNotRunning
	}

	if s.active.stopState == "" {
		s.active.stopState = JobCancelled
		s.active.cancel()
	}

	return nil
}

func (s *Service) List(
	ctx context.Context,
) ([]Job, error) {
	return s.repository.List(ctx)
}

func (s *Service) Get(
	ctx context.Context,
	id string,
) (JobDetail, error) {
	return s.repository.Get(ctx, id)
}

// Shutdown prevents new jobs and waits for
// any active job to reach a terminal state.
//
// The appliance must keep its database open
// until Shutdown completes successfully.
func (s *Service) Shutdown(
	ctx context.Context,
) error {
	s.mu.Lock()

	s.closed = true

	active := s.active

	if active == nil {
		err := s.fault
		s.mu.Unlock()

		return err
	}

	if active.stopState == "" {
		active.stopState = JobInterrupted
		active.cancel()
	}

	s.mu.Unlock()

	select {
	case <-active.done:
		s.mu.Lock()
		defer s.mu.Unlock()

		return s.fault

	case <-ctx.Done():
		return ctx.Err()
	}
}
