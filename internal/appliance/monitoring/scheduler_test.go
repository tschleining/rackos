package monitoring

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type schedulerTestSource struct {
	mu     sync.Mutex
	checks []Check
	err    error
}

func (s *schedulerTestSource) List(
	ctx context.Context,
) ([]Check, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err != nil {
		return nil, s.err
	}

	return append([]Check(nil), s.checks...), nil
}

func (s *schedulerTestSource) PublishResult(
	ctx context.Context,
	result ExecutionResult,
) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	return Result{
		Sequence:        1,
		ExecutionResult: result,
	}, nil
}

func (s *schedulerTestSource) set(
	checks []Check,
	err error,
) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.checks = append([]Check(nil), checks...)
	s.err = err
}

type schedulerTestExecutorFunc func(
	context.Context,
	Check,
) (ExecutionResult, error)

func (f schedulerTestExecutorFunc) Execute(
	ctx context.Context,
	check Check,
) (ExecutionResult, error) {
	return f(ctx, check)
}

type schedulerTestInvocation struct {
	check   Check
	ctx     context.Context
	release chan struct{}
}

type schedulerTestRuntime struct {
	scheduler *scheduler
	source    *schedulerTestSource

	started chan schedulerTestInvocation
	abort   chan struct{}
	done    chan struct{}

	cancel context.CancelFunc
	err    error

	active atomic.Int32
	peak   atomic.Int32
}

// startSchedulerTestRuntime starts a real scheduler
// with controlled workers.
//
// Workers deliberately retain their execution slots
// until released, even after context cancellation.
// This simulates a slow synchronous local operation.
func startSchedulerTestRuntime(
	t *testing.T,
	checks []Check,
) *schedulerTestRuntime {
	t.Helper()

	runtime := &schedulerTestRuntime{
		source:  &schedulerTestSource{},
		started: make(chan schedulerTestInvocation, MaxChecks),
		abort:   make(chan struct{}),
		done:    make(chan struct{}),
	}

	runtime.source.set(checks, nil)

	executor := schedulerTestExecutorFunc(
		func(
			ctx context.Context,
			check Check,
		) (ExecutionResult, error) {
			active := runtime.active.Add(1)
			defer runtime.active.Add(-1)

			for {
				peak := runtime.peak.Load()

				if active <= peak ||
					runtime.peak.CompareAndSwap(
						peak,
						active,
					) {
					break
				}
			}

			invocation := schedulerTestInvocation{
				check:   check,
				ctx:     ctx,
				release: make(chan struct{}),
			}

			select {
			case runtime.started <- invocation:
			case <-runtime.abort:
				return ExecutionResult{}, context.Canceled
			}

			select {
			case <-invocation.release:
			case <-runtime.abort:
				return ExecutionResult{}, context.Canceled
			}

			if err := ctx.Err(); err != nil {
				return ExecutionResult{}, err
			}

			return testSchedulerWorkerResult(check), nil
		},
	)

	runtime.scheduler = newScheduler(
		runtime.source,
		executor,
	)

	// Accelerate configuration reconciliation in
	// tests without changing production defaults.
	runtime.scheduler.reconcileInterval =
		10 * time.Millisecond

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	runtime.cancel = cancel

	go func() {
		runtime.err = runtime.scheduler.run(ctx)
		close(runtime.done)
	}()

	t.Cleanup(func() {
		runtime.cancel()

		// Ensure controlled workers cannot leak
		// even when a test fails before release.
		close(runtime.abort)

		select {
		case <-runtime.done:
			if !errors.Is(runtime.err, context.Canceled) {
				t.Errorf(
					"unexpected scheduler exit: %v",
					runtime.err,
				)
			}

		case <-time.After(5 * time.Second):
			t.Error("scheduler shutdown did not complete")
		}
	})

	return runtime
}

func awaitSchedulerInvocation(
	t *testing.T,
	runtime *schedulerTestRuntime,
) schedulerTestInvocation {
	t.Helper()

	select {
	case invocation := <-runtime.started:
		return invocation

	case <-runtime.done:
		t.Fatalf(
			"scheduler exited unexpectedly: %v",
			runtime.err,
		)

	case <-time.After(5 * time.Second):
		t.Fatal("expected scheduler execution did not start")
	}

	return schedulerTestInvocation{}
}

func awaitSchedulerCancellation(
	t *testing.T,
	invocation schedulerTestInvocation,
) {
	t.Helper()

	select {
	case <-invocation.ctx.Done():
		if !errors.Is(
			invocation.ctx.Err(),
			context.Canceled,
		) {
			t.Fatal("unexpected worker context error")
		}

	case <-time.After(5 * time.Second):
		t.Fatal("worker cancellation was not requested")
	}
}

func assertNoSchedulerInvocation(
	t *testing.T,
	runtime *schedulerTestRuntime,
) {
	t.Helper()

	select {
	case invocation := <-runtime.started:
		t.Fatalf(
			"unexpected scheduler execution: %s",
			invocation.check.ID,
		)

	case <-runtime.done:
		t.Fatalf(
			"scheduler exited unexpectedly: %v",
			runtime.err,
		)

	case <-time.After(50 * time.Millisecond):
	}
}
func TestSchedulerRunGlobalCapacity(t *testing.T) {
	checks := make([]Check, 0, 12)

	for i := 1; i <= 12; i++ {
		checks = append(
			checks,
			testSchedulerCheck(i, true),
		)
	}

	runtime := startSchedulerTestRuntime(
		t,
		checks,
	)

	expected := make(map[string]bool)

	for _, check := range checks[:MaxConcurrentExecutions] {
		expected[check.ID] = true
	}

	invocations := make(
		[]schedulerTestInvocation,
		0,
		MaxConcurrentExecutions,
	)

	// Goroutine startup order is not guaranteed.
	// Verify the reserved set rather than the
	// order in which workers begin executing.
	for i := 0; i < MaxConcurrentExecutions; i++ {
		invocation := awaitSchedulerInvocation(
			t,
			runtime,
		)

		if !expected[invocation.check.ID] {
			t.Fatal("unexpected or duplicate execution")
		}

		delete(expected, invocation.check.ID)

		invocations = append(
			invocations,
			invocation,
		)
	}

	if len(expected) != 0 ||
		runtime.active.Load() != MaxConcurrentExecutions {
		t.Fatal("incorrect initial worker capacity")
	}

	assertNoSchedulerInvocation(t, runtime)

	// Only actual completion releases capacity.
	close(invocations[0].release)

	next := awaitSchedulerInvocation(
		t,
		runtime,
	)

	if next.check.ID !=
		checks[MaxConcurrentExecutions].ID {
		t.Fatal("oldest waiting check was not dispatched")
	}

	assertNoSchedulerInvocation(t, runtime)

	if runtime.active.Load() != MaxConcurrentExecutions ||
		runtime.peak.Load() != MaxConcurrentExecutions {
		t.Fatal("global worker concurrency was not enforced")
	}
}

func TestSchedulerRunRevisionIsolation(t *testing.T) {
	original := testSchedulerCheck(1, true)

	runtime := startSchedulerTestRuntime(
		t,
		[]Check{original},
	)

	first := awaitSchedulerInvocation(
		t,
		runtime,
	)

	if first.check != original {
		t.Fatal("incorrect initial configuration")
	}

	updated := original
	updated.Revision++
	updated.Config.Port = 8443
	updated.UpdatedAt = original.UpdatedAt.Add(
		time.Second,
	)

	runtime.source.set(
		[]Check{updated},
		nil,
	)

	awaitSchedulerCancellation(t, first)

	// Cancellation has been requested, but the
	// obsolete worker is deliberately still active.
	assertNoSchedulerInvocation(t, runtime)

	if runtime.active.Load() != 1 {
		t.Fatal("obsolete execution released capacity")
	}

	close(first.release)

	second := awaitSchedulerInvocation(
		t,
		runtime,
	)

	if second.check != updated {
		t.Fatal("updated revision was not dispatched")
	}

	if second.ctx.Err() != nil {
		t.Fatal("new revision inherited cancellation")
	}

	if runtime.peak.Load() != 1 {
		t.Fatal("configuration revisions overlapped")
	}
}

func TestSchedulerRunDisabledAndDeletedChecks(
	t *testing.T,
) {
	for _, remove := range []bool{false, true} {
		name := "disabled"

		if remove {
			name = "deleted"
		}

		t.Run(name, func(t *testing.T) {
			check := testSchedulerCheck(1, true)

			runtime := startSchedulerTestRuntime(
				t,
				[]Check{check},
			)

			invocation := awaitSchedulerInvocation(
				t,
				runtime,
			)

			var checks []Check

			if !remove {
				disabled := check
				disabled.Revision++
				disabled.Config.Enabled = false

				disabled.UpdatedAt =
					check.UpdatedAt.Add(time.Second)

				checks = []Check{disabled}
			}

			runtime.source.set(checks, nil)

			awaitSchedulerCancellation(
				t,
				invocation,
			)

			assertNoSchedulerInvocation(t, runtime)

			close(invocation.release)

			assertNoSchedulerInvocation(t, runtime)

			if runtime.peak.Load() != 1 {
				t.Fatal("removed check was executed again")
			}
		})
	}
}

func TestSchedulerRunSuspensionAndRecovery(
	t *testing.T,
) {
	for _, invalidSnapshot := range []bool{false, true} {
		name := "repository failure"

		if invalidSnapshot {
			name = "invalid snapshot"
		}

		t.Run(name, func(t *testing.T) {
			first := testSchedulerCheck(1, true)
			second := testSchedulerCheck(2, true)

			runtime := startSchedulerTestRuntime(
				t,
				[]Check{first},
			)

			initial := awaitSchedulerInvocation(
				t,
				runtime,
			)

			if invalidSnapshot {
				invalid := first
				invalid.Config.Port = 0

				runtime.source.set(
					[]Check{invalid, second},
					nil,
				)
			} else {
				runtime.source.set(
					nil,
					errors.New(
						"synthetic repository failure",
					),
				)
			}

			awaitSchedulerCancellation(
				t,
				initial,
			)

			assertNoSchedulerInvocation(t, runtime)

			// Recover while the original canceled
			// worker is still outstanding.
			runtime.source.set(
				[]Check{first, second},
				nil,
			)

			recovered := awaitSchedulerInvocation(
				t,
				runtime,
			)

			if recovered.check != second {
				t.Fatal("recovery overlapped canceled execution")
			}

			if recovered.ctx.Err() != nil {
				t.Fatal("recovery dispatched canceled context")
			}

			if initial.ctx.Err() == nil {
				t.Fatal("recovery reversed worker cancellation")
			}

			close(initial.release)

			// The unchanged original check retains
			// its normal execution interval.
			assertNoSchedulerInvocation(t, runtime)
		})
	}
}
func TestSchedulerRunShutdownWaitsForWorkers(
	t *testing.T,
) {
	check := testSchedulerCheck(1, true)

	runtime := startSchedulerTestRuntime(
		t,
		[]Check{check},
	)

	invocation := awaitSchedulerInvocation(
		t,
		runtime,
	)

	runtime.cancel()

	awaitSchedulerCancellation(
		t,
		invocation,
	)

	// Shutdown must not return while the worker
	// still owns an execution slot.
	select {
	case <-runtime.done:
		t.Fatal("scheduler exited before worker completed")

	case <-time.After(50 * time.Millisecond):
	}

	close(invocation.release)

	select {
	case <-runtime.done:
		if !errors.Is(runtime.err, context.Canceled) {
			t.Fatalf(
				"unexpected shutdown error: %v",
				runtime.err,
			)
		}

	case <-time.After(5 * time.Second):
		t.Fatal("scheduler did not finish shutdown")
	}

	if runtime.active.Load() != 0 {
		t.Fatal("shutdown left outstanding workers")
	}

	if runtime.scheduler.running.Load() {
		t.Fatal("scheduler remained marked as running")
	}
}

func TestSchedulerRunRejectsConcurrentLoop(
	t *testing.T,
) {
	check := testSchedulerCheck(1, true)

	runtime := startSchedulerTestRuntime(
		t,
		[]Check{check},
	)

	awaitSchedulerInvocation(t, runtime)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	err := runtime.scheduler.run(ctx)

	if !errors.Is(err, ErrSchedulerAlreadyRunning) {
		t.Fatalf(
			"concurrent scheduler loop was not rejected: %v",
			err,
		)
	}

	if !runtime.scheduler.running.Load() {
		t.Fatal("rejected loop changed running state")
	}
}

func TestSchedulerRunRejectsInvalidDependencies(
	t *testing.T,
) {
	source := &schedulerTestSource{}

	executor := schedulerTestExecutorFunc(
		func(
			context.Context,
			Check,
		) (ExecutionResult, error) {
			t.Fatal("invalid scheduler attempted execution")

			return ExecutionResult{}, nil
		},
	)

	invalidInterval := newScheduler(
		source,
		executor,
	)

	invalidInterval.reconcileInterval = 0

	tests := []*scheduler{
		nil,
		newScheduler(nil, executor),
		newScheduler(source, nil),
		invalidInterval,
	}

	for _, candidate := range tests {
		err := candidate.run(
			context.Background(),
		)

		if !errors.Is(
			err,
			ErrInvalidSchedulerDependencies,
		) {
			t.Fatalf(
				"invalid dependencies were accepted: %v",
				err,
			)
		}
	}
}

func TestSchedulerWorkerRejectsCanceledContext(
	t *testing.T,
) {
	executor := schedulerTestExecutorFunc(
		func(
			context.Context,
			Check,
		) (ExecutionResult, error) {
			t.Fatal("canceled worker invoked executor")

			return ExecutionResult{}, nil
		},
	)

	s := newScheduler(
		&schedulerTestSource{},
		executor,
	)

	running := schedulerExecution{
		check: testSchedulerCheck(1, true),
		token: 1,
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	completion := s.executeWorker(
		ctx,
		running,
	)

	if completion.id != running.check.ID ||
		completion.token != running.token ||
		completion.revision != running.check.Revision {
		t.Fatal("worker lost its execution identity")
	}

	if completion.outcome != workerCanceled {
		t.Fatal("canceled worker returned incorrect outcome")
	}
}
