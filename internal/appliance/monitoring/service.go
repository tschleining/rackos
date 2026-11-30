package monitoring

import (
	"context"
	"errors"
	"log/slog"
)

var ErrInvalidServiceDependencies = errors.New(
	"invalid monitoring service dependencies",
)

// Service provides the production lifecycle entry
// point for appliance-native monitoring.
//
// Scheduling, execution, reconciliation, and result
// publication remain internal to the monitoring
// subsystem.
//
// The service does not own the database connection.
type Service struct {
	scheduler *scheduler
}

// NewService constructs a monitoring service using
// the production repository and network executor.
//
// An empty destination policy is valid and denies
// all outbound monitoring connections.
//
// The service does not start background operations
// until Run is called.
func NewService(
	repository *Repository,
	policy DestinationPolicy,
	logger *slog.Logger,
) (*Service, error) {
	if repository == nil ||
		repository.db == nil ||
		repository.now == nil ||
		logger == nil {
		return nil, ErrInvalidServiceDependencies
	}

	executor := NewNetworkExecutor(policy)

	scheduler := newScheduler(
		repository,
		executor,
	)

	scheduler.logger = logger

	return &Service{
		scheduler: scheduler,
	}, nil
}

// Run operates the monitoring service until the
// supplied context is canceled or a terminal
// scheduler error occurs.
//
// Run blocks until all outstanding monitoring
// operations have completed.
//
// Concurrent calls are rejected. The service may
// be restarted after a previous run has returned.
//
// The caller must keep the repository and its
// database available until Run returns.
func (s *Service) Run(ctx context.Context) error {
	if s == nil || s.scheduler == nil {
		return ErrInvalidServiceDependencies
	}

	return s.scheduler.run(ctx)
}
