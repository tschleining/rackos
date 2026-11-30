package monitoring

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const SchedulerRepositoryTimeout = 5 * time.Second

var (
	ErrInvalidSchedulerDependencies = errors.New(
		"invalid monitoring scheduler dependencies",
	)

	ErrSchedulerAlreadyRunning = errors.New(
		"monitoring scheduler already running",
	)
)

// schedulerStore provides configuration snapshots
// and transactional result publication.
type schedulerStore interface {
	List(context.Context) ([]Check, error)

	PublishResult(
		context.Context,
		ExecutionResult,
	) (Result, error)
}

var _ schedulerStore = (*Repository)(nil)

// scheduler coordinates configuration reconciliation,
// execution reservation, worker cancellation, result
// publication, and completion processing.
type scheduler struct {
	source   schedulerStore
	executor Executor
	logger   *slog.Logger

	reconcileInterval time.Duration
	running           atomic.Bool
}

func newScheduler(
	source schedulerStore,
	executor Executor,
) *scheduler {
	return &scheduler{
		source:            source,
		executor:          executor,
		logger:            slog.Default(),
		reconcileInterval: SchedulerReconcileInterval,
	}
}

// run owns all scheduler state transitions.
//
// Only one event loop may operate per scheduler
// instance.
//
// The running state remains held until all workers
// have completed and their notifications have been
// processed.
func (s *scheduler) run(ctx context.Context) error {
	if s == nil ||
		s.source == nil ||
		s.executor == nil ||
		s.logger == nil ||
		s.reconcileInterval <= 0 {
		return ErrInvalidSchedulerDependencies
	}

	if !s.running.CompareAndSwap(false, true) {
		return ErrSchedulerAlreadyRunning
	}

	// Registered first so running remains true
	// throughout deferred shutdown processing.
	defer s.running.Store(false)

	runCtx, stopRun := context.WithCancel(ctx)

	state := newSchedulerState()

	completions := make(
		chan schedulerCompletion,
		MaxConcurrentExecutions,
	)

	workers := make(
		map[string]context.CancelFunc,
		MaxConcurrentExecutions,
	)

	var workerGroup sync.WaitGroup

	requestCancellation := func(ids []string) {
		for _, id := range ids {
			if cancel, exists := workers[id]; exists {
				cancel()
			}
		}
	}

	processCompletion := func(
		completion schedulerCompletion,
	) {
		if !state.completeExecution(
			completion.id,
			completion.token,
			time.Now(),
		) {
			return
		}

		if cancel, exists :=
			workers[completion.id]; exists {
			cancel()
			delete(workers, completion.id)
		}

		s.reportCompletion(completion)
	}

	// All exit paths share the same shutdown
	// sequence, including terminal scheduler errors.
	defer func() {
		// Prevent further work and cancel every
		// descendant worker context.
		stopRun()
		requestCancellation(state.suspend())

		// Outstanding operations retain their
		// reservations until their workers finish.
		workerGroup.Wait()

		// No worker can send after the wait returns.
		close(completions)

		// Finalize outstanding completion accounting.
		for completion := range completions {
			processCompletion(completion)
		}
	}()

	var nextReconcile time.Time
	var previousSnapshotFailure string

	for {
		if err := runCtx.Err(); err != nil {
			return err
		}

		now := time.Now()

		if nextReconcile.IsZero() ||
			!now.Before(nextReconcile) {
			readCtx, cancel := context.WithTimeout(
				runCtx,
				SchedulerRepositoryTimeout,
			)

			checks, err := s.source.List(readCtx)

			if err == nil {
				err = readCtx.Err()
			}

			cancel()

			// A repository operation may return a
			// snapshot after shutdown was requested.
			// Do not reconcile or dispatch that data.
			if contextErr := runCtx.Err(); contextErr != nil {
				return contextErr
			}

			now = time.Now()

			var snapshotFailure string

			if err != nil {
				snapshotFailure = "repository_read_failed"

				requestCancellation(
					state.suspend(),
				)
			} else {
				cancellations, reconcileErr :=
					state.reconcile(checks, now)

				requestCancellation(cancellations)

				if reconcileErr != nil {
					snapshotFailure = "invalid_snapshot"
				}
			}

			if snapshotFailure != previousSnapshotFailure {
				if snapshotFailure != "" {
					s.logger.Warn(
						"Monitoring scheduler suspended",
						"category", snapshotFailure,
					)
				} else {
					s.logger.Info(
						"Monitoring scheduler recovered",
					)
				}

				previousSnapshotFailure = snapshotFailure
			}

			nextReconcile = now.Add(
				s.reconcileInterval,
			)

			continue
		}

		running, reserved, err := state.reserveDue(now)

		if err != nil {
			return err
		}

		if reserved {
			// Cancellation may have occurred during
			// reservation. Do not launch a worker
			// when cancellation is already observable.
			if contextErr := runCtx.Err(); contextErr != nil {
				state.completeExecution(
					running.check.ID,
					running.token,
					time.Now(),
				)

				return contextErr
			}

			workerCtx, cancel := context.WithCancel(
				runCtx,
			)

			workers[running.check.ID] = cancel

			workerGroup.Add(1)

			go func(
				execution schedulerExecution,
				workerCtx context.Context,
				cancel context.CancelFunc,
			) {
				defer workerGroup.Done()
				defer cancel()

				completion := s.executeWorker(
					workerCtx,
					execution,
				)

				completions <- completion
			}(running, workerCtx, cancel)

			continue
		}

		wakeAt := nextReconcile

		due := state.nextDueTime()

		if !due.IsZero() && due.Before(wakeAt) {
			wakeAt = due
		}

		timer := time.NewTimer(
			time.Until(wakeAt),
		)

		select {
		case <-runCtx.Done():

		case <-timer.C:

		case completion := <-completions:
			processCompletion(completion)
		}

		timer.Stop()
	}
}
