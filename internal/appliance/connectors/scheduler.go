package connectors

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DefaultCollectionWorkers = 4

	DefaultReconciliationInterval = time.Second
)

var (
	ErrSchedulerUnavailable = errors.New(
		"connector scheduler unavailable",
	)

	ErrSchedulerAlreadyRunning = errors.New(
		"connector scheduler already running",
	)
)

type schedulerCompletion struct {
	job        *scheduledCollection
	finishedAt time.Time
	err        error
	canceled   bool
}

// Scheduler coordinates bounded native connector
// collection execution.
//
// Scheduling state is owned exclusively by its
// control loop.
//
// A Scheduler must not be copied after construction.
type Scheduler struct {
	list func(
		context.Context,
	) ([]ConnectorCredentialState, error)

	execute func(
		context.Context,
		string,
		int64,
	) (int64, error)

	logger *slog.Logger

	workers        int
	reconcileEvery time.Duration

	running atomic.Bool
}

func NewScheduler(
	repository *Repository,
	runner *CollectionRunner,
	logger *slog.Logger,
) *Scheduler {
	scheduler := &Scheduler{
		logger:         logger,
		workers:        DefaultCollectionWorkers,
		reconcileEvery: DefaultReconciliationInterval,
	}

	if repository != nil {
		scheduler.list = repository.List
	}

	if runner != nil {
		scheduler.execute = runner.Run
	}

	return scheduler
}

func (s *Scheduler) available() bool {
	return s != nil &&
		s.list != nil &&
		s.execute != nil &&
		s.workers > 0 &&
		s.workers <= MaxStoredConnectors &&
		s.reconcileEvery > 0
}

// Run starts the scheduler control loop and blocks
// until its parent context is canceled.
//
// Shutdown cancels active collection attempts and
// waits for their workers to return.
//
// Only one invocation may run on a Scheduler
// instance at a time.
func (s *Scheduler) Run(ctx context.Context) error {
	if !s.available() {
		return ErrSchedulerUnavailable
	}

	if !s.running.CompareAndSwap(false, true) {
		return ErrSchedulerAlreadyRunning
	}
	defer s.running.Store(false)

	if ctx.Err() != nil {
		return nil
	}

	state := newSchedulerState()

	active := make(
		map[*scheduledCollection]context.CancelFunc,
		s.workers,
	)

	completions := make(
		chan schedulerCompletion,
		s.workers,
	)

	var workers sync.WaitGroup

	// Every outstanding worker has capacity to
	// report completion even if the control loop
	// has stopped receiving notifications.
	defer func() {
		cancelSchedulerWorkers(active)

		workers.Wait()
	}()

	var nextReconciliation time.Time

	healthy := false
	reconciliationFailed := false

	for {
		if ctx.Err() != nil {
			return nil
		}

		now := time.Now()

		if !now.Before(nextReconciliation) {
			states, err := s.list(ctx)

			if ctx.Err() != nil {
				return nil
			}

			if err == nil {
				var cancellations []*scheduledCollection

				cancellations, err = state.reconcile(
					states,
					time.Now(),
				)

				if err == nil {
					for _, job := range cancellations {
						if cancel := active[job]; cancel != nil {
							cancel()
						}
					}
				}
			}

			nextReconciliation = time.Now().Add(
				s.reconcileEvery,
			)

			if err != nil {
				healthy = false

				cancelSchedulerWorkers(active)

				if !reconciliationFailed &&
					s.logger != nil {
					s.logger.Warn(
						"connector scheduler reconciliation failed",
					)
				}

				reconciliationFailed = true
			} else {
				healthy = true

				if reconciliationFailed &&
					s.logger != nil {
					s.logger.Info(
						"connector scheduler reconciliation recovered",
					)
				}

				reconciliationFailed = false
			}
		}

		// Claim work only while the configuration
		// inventory is healthy and capacity exists.
		if healthy {
			for state.activeCount() < s.workers {
				if ctx.Err() != nil {
					return nil
				}

				job := state.claimDue(time.Now())

				if job == nil {
					break
				}

				jobCtx, cancel := context.WithCancel(ctx)

				active[job] = cancel

				s.startWorker(
					jobCtx,
					job,
					completions,
					&workers,
				)
			}
		}

		// Wake for the next configuration
		// reconciliation or eligible collection.
		wakeAt := nextReconciliation

		if healthy &&
			state.activeCount() < s.workers {
			if dueAt, exists := state.nextDue(); exists &&
				dueAt.Before(wakeAt) {
				wakeAt = dueAt
			}
		}

		wait := time.Until(wakeAt)

		if wait < 0 {
			wait = 0
		}

		timer := time.NewTimer(wait)

		select {
		case <-ctx.Done():
			timer.Stop()

			return nil

		case completion := <-completions:
			timer.Stop()

			s.handleCompletion(
				state,
				active,
				completion,
			)

		case <-timer.C:
			// Reevaluate reconciliation and
			// scheduling deadlines.
		}
	}
}

// startWorker executes a claimed collection attempt.
//
// Workers report completion but do not directly
// modify scheduler state.
func (s *Scheduler) startWorker(
	ctx context.Context,
	job *scheduledCollection,
	completions chan<- schedulerCompletion,
	workers *sync.WaitGroup,
) {
	workers.Add(1)

	go func() {
		defer workers.Done()

		_, err := s.execute(
			ctx,
			job.id,
			job.revision,
		)

		completions <- schedulerCompletion{
			job:        job,
			finishedAt: time.Now(),
			err:        err,
			canceled:   ctx.Err() != nil,
		}
	}()
}

// handleCompletion releases the matching execution
// ownership and establishes its next deadline.
func (s *Scheduler) handleCompletion(
	state *schedulerState,
	active map[*scheduledCollection]context.CancelFunc,
	completion schedulerCompletion,
) {
	if !state.complete(
		completion.job,
		completion.finishedAt,
	) {
		return
	}

	if cancel := active[completion.job]; cancel != nil {
		cancel()

		delete(active, completion.job)
	}

	if completion.err == nil ||
		completion.canceled ||
		errors.Is(completion.err, context.Canceled) ||
		errors.Is(
			completion.err,
			ErrCollectionPublicationObsolete,
		) {
		return
	}

	if s.logger != nil {
		// Do not log arbitrary execution error
		// strings or external response contents.
		s.logger.Warn(
			"connector collection execution failed",
			"connector_id", completion.job.id,
			"revision", completion.job.revision,
		)
	}
}

func cancelSchedulerWorkers(
	active map[*scheduledCollection]context.CancelFunc,
) {
	for _, cancel := range active {
		cancel()
	}
}
