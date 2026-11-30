package monitoring

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type schedulerLifecycleRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func startSchedulerLifecycleRun(
	t *testing.T,
	s *scheduler,
	parent context.Context,
) *schedulerLifecycleRun {
	t.Helper()

	ctx, cancel := context.WithCancel(parent)

	run := &schedulerLifecycleRun{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	go func() {
		run.err = s.run(ctx)
		close(run.done)
	}()

	t.Cleanup(func() {
		run.cancel()

		select {
		case <-run.done:

		case <-time.After(5 * time.Second):
			t.Error("scheduler lifecycle shutdown timed out")
		}
	})

	return run
}

func awaitSchedulerLifecycleExit(
	t *testing.T,
	run *schedulerLifecycleRun,
	s *scheduler,
	expected error,
) {
	t.Helper()

	select {
	case <-run.done:
		if !errors.Is(run.err, expected) {
			t.Fatalf(
				"expected scheduler exit %v, got %v",
				expected,
				run.err,
			)
		}

	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not finish shutdown")
	}

	if s.running.Load() {
		t.Fatal("scheduler retained running state after shutdown")
	}
}

func TestSchedulerLifecycleShutdownDuringPublication(
	t *testing.T,
) {
	checks := make(
		[]Check,
		0,
		MaxConcurrentExecutions+1,
	)

	for i := 1; i <= MaxConcurrentExecutions+1; i++ {
		checks = append(
			checks,
			testSchedulerCheck(i, true),
		)
	}

	type publication struct {
		id  string
		ctx context.Context
	}

	started := make(
		chan publication,
		MaxConcurrentExecutions+1,
	)

	release := make(chan struct{})

	var releaseOnce sync.Once

	var publicationsStarted atomic.Int32
	var publicationsFinished atomic.Int32

	store := &schedulerPublicationStore{
		publish: func(
			ctx context.Context,
			result ExecutionResult,
		) (Result, error) {
			publicationsStarted.Add(1)
			defer publicationsFinished.Add(1)

			started <- publication{
				id:  result.CheckID,
				ctx: ctx,
			}

			// Deliberately simulate a database
			// operation that cannot immediately
			// return after cancellation.
			<-release

			if err := ctx.Err(); err != nil {
				return Result{}, err
			}

			return Result{
				Sequence:        1,
				ExecutionResult: result,
			}, nil
		},
	}

	store.set(checks, nil)

	executor := schedulerTestExecutorFunc(
		func(
			context.Context,
			Check,
		) (ExecutionResult, error) {
			// Replaced below with the configuration-
			// aware execution function.
			return ExecutionResult{}, nil
		},
	)

	executor = schedulerTestExecutorFunc(
		func(
			ctx context.Context,
			check Check,
		) (ExecutionResult, error) {
			return testSchedulerWorkerResult(check), nil
		},
	)

	s := newScheduler(store, executor)

	s.reconcileInterval = 10 * time.Millisecond

	run := startSchedulerLifecycleRun(
		t,
		s,
		context.Background(),
	)

	// Release simulated blocking operations even
	// when the test fails before normal shutdown.
	defer func() {
		run.cancel()

		releaseOnce.Do(func() {
			close(release)
		})
	}()

	invocations := make(
		[]publication,
		0,
		MaxConcurrentExecutions,
	)

	seen := make(map[string]bool)

	for i := 0; i < MaxConcurrentExecutions; i++ {
		select {
		case invocation := <-started:
			if seen[invocation.id] {
				t.Fatal("duplicate publication")
			}

			seen[invocation.id] = true

			invocations = append(
				invocations,
				invocation,
			)

		case <-time.After(3 * time.Second):
			t.Fatal("publication did not start")
		}
	}

	if seen[checks[MaxConcurrentExecutions].ID] {
		t.Fatal("waiting check dispatched prematurely")
	}

	run.cancel()

	// All outstanding publication contexts must
	// receive cancellation.
	for _, invocation := range invocations {
		select {
		case <-invocation.ctx.Done():
			if !errors.Is(
				invocation.ctx.Err(),
				context.Canceled,
			) {
				t.Fatal("incorrect publication cancellation")
			}

		case <-time.After(3 * time.Second):
			t.Fatal("publication context was not canceled")
		}
	}

	// Cancellation must not be mistaken for
	// completion of a database operation.
	select {
	case <-run.done:
		t.Fatal("scheduler returned before publications finished")

	case <-time.After(50 * time.Millisecond):
	}

	if !s.running.Load() {
		t.Fatal("scheduler released lifecycle ownership early")
	}

	if publicationsFinished.Load() != 0 {
		t.Fatal("blocked publication finished prematurely")
	}

	// A second event loop cannot start while the
	// first event loop is still shutting down.
	secondCtx, cancelSecond := context.WithCancel(
		context.Background(),
	)

	cancelSecond()

	err := s.run(secondCtx)

	if !errors.Is(err, ErrSchedulerAlreadyRunning) {
		t.Fatalf(
			"concurrent shutdown run was accepted: %v",
			err,
		)
	}

	// Release all outstanding database operations
	// simultaneously. Every worker must be able
	// to report completion without deadlocking.
	releaseOnce.Do(func() {
		close(release)
	})

	awaitSchedulerLifecycleExit(
		t,
		run,
		s,
		context.Canceled,
	)

	if publicationsStarted.Load() != MaxConcurrentExecutions ||
		publicationsFinished.Load() != MaxConcurrentExecutions {
		t.Fatal("shutdown lost publication accounting")
	}

	select {
	case <-started:
		t.Fatal("new publication started during shutdown")

	default:
	}
}

type schedulerLifecycleReadStore struct {
	schedulerTestSource

	read func(context.Context) ([]Check, error)
}

func (s *schedulerLifecycleReadStore) List(
	ctx context.Context,
) ([]Check, error) {
	return s.read(ctx)
}

func TestSchedulerLifecycleShutdownDuringRead(
	t *testing.T,
) {
	check := testSchedulerCheck(1, true)

	entered := make(chan context.Context, 1)
	release := make(chan struct{})

	var releaseOnce sync.Once
	var executionCalls atomic.Int32

	store := &schedulerLifecycleReadStore{
		read: func(ctx context.Context) ([]Check, error) {
			entered <- ctx

			// Simulate a repository read that
			// returns after cancellation.
			<-release

			return []Check{check}, nil
		},
	}

	executor := schedulerTestExecutorFunc(
		func(
			context.Context,
			Check,
		) (ExecutionResult, error) {
			executionCalls.Add(1)

			return testSchedulerWorkerResult(check), nil
		},
	)

	s := newScheduler(store, executor)

	run := startSchedulerLifecycleRun(
		t,
		s,
		context.Background(),
	)

	defer func() {
		run.cancel()

		releaseOnce.Do(func() {
			close(release)
		})
	}()

	var readCtx context.Context

	select {
	case readCtx = <-entered:

	case <-time.After(3 * time.Second):
		t.Fatal("configuration read did not start")
	}

	deadline, ok := readCtx.Deadline()

	if !ok ||
		time.Until(deadline) > SchedulerRepositoryTimeout {
		t.Fatal("configuration read deadline was not enforced")
	}

	run.cancel()

	select {
	case <-readCtx.Done():
		if !errors.Is(
			readCtx.Err(),
			context.Canceled,
		) {
			t.Fatal("incorrect configuration read cancellation")
		}

	case <-time.After(3 * time.Second):
		t.Fatal("configuration read was not canceled")
	}

	select {
	case <-run.done:
		t.Fatal("scheduler exited while repository read was active")

	case <-time.After(50 * time.Millisecond):
	}

	// Return a valid, enabled configuration after
	// cancellation has already been observed.
	releaseOnce.Do(func() {
		close(release)
	})

	awaitSchedulerLifecycleExit(
		t,
		run,
		s,
		context.Canceled,
	)

	if executionCalls.Load() != 0 {
		t.Fatal("late configuration snapshot triggered execution")
	}
}
func TestSchedulerLifecycleCanceledBeforeStartup(
	t *testing.T,
) {
	var readCalls atomic.Int32
	var executionCalls atomic.Int32

	store := &schedulerLifecycleReadStore{
		read: func(
			context.Context,
		) ([]Check, error) {
			readCalls.Add(1)

			return []Check{
				testSchedulerCheck(1, true),
			}, nil
		},
	}

	executor := schedulerTestExecutorFunc(
		func(
			context.Context,
			Check,
		) (ExecutionResult, error) {
			executionCalls.Add(1)

			return ExecutionResult{}, nil
		},
	)

	s := newScheduler(store, executor)

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(
			context.Background(),
		)

		cancel()

		err := s.run(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("incorrect startup error: %v", err)
		}

		if s.running.Load() {
			t.Fatal("canceled startup retained running state")
		}
	})

	t.Run("expired deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(
			context.Background(),
			time.Now().Add(-time.Second),
		)

		defer cancel()

		err := s.run(ctx)

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("incorrect startup error: %v", err)
		}

		if s.running.Load() {
			t.Fatal("expired startup retained running state")
		}
	})

	if readCalls.Load() != 0 ||
		executionCalls.Load() != 0 {
		t.Fatal("canceled startup performed work")
	}
}
func TestSchedulerLifecycleRestart(t *testing.T) {
	check := testSchedulerCheck(1, true)

	store := &schedulerTestSource{}

	store.set([]Check{check}, nil)

	started := make(chan context.Context, 2)

	executor := schedulerTestExecutorFunc(
		func(
			ctx context.Context,
			running Check,
		) (ExecutionResult, error) {
			select {
			case started <- ctx:
			case <-ctx.Done():
				return ExecutionResult{}, ctx.Err()
			}

			<-ctx.Done()

			return ExecutionResult{}, ctx.Err()
		},
	)

	s := newScheduler(store, executor)

	var previousCtx context.Context

	for i := 0; i < 2; i++ {
		run := startSchedulerLifecycleRun(
			t,
			s,
			context.Background(),
		)

		var workerCtx context.Context

		select {
		case workerCtx = <-started:

		case <-time.After(3 * time.Second):
			t.Fatal("scheduler worker did not start")
		}

		if workerCtx.Err() != nil {
			t.Fatal("scheduler inherited canceled worker context")
		}

		if previousCtx != nil {
			if !errors.Is(
				previousCtx.Err(),
				context.Canceled,
			) {
				t.Fatal("previous worker remained active")
			}

			if workerCtx == previousCtx {
				t.Fatal("scheduler reused previous worker context")
			}
		}

		if !s.running.Load() {
			t.Fatal("active scheduler was not marked running")
		}

		run.cancel()

		awaitSchedulerLifecycleExit(
			t,
			run,
			s,
			context.Canceled,
		)

		previousCtx = workerCtx
	}
}
