package connectors

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const schedulerTestWait = 5 * time.Second

func receiveSchedulerTestValue[T any](
	t *testing.T,
	ch <-chan T,
) T {
	t.Helper()

	timer := time.NewTimer(schedulerTestWait)
	defer timer.Stop()

	select {
	case value := <-ch:
		return value

	case <-timer.C:
		t.Fatal("timed out waiting for scheduler event")

		var zero T

		return zero
	}
}

func startTestScheduler(
	t *testing.T,
	scheduler *Scheduler,
) (context.CancelFunc, <-chan struct{}) {
	t.Helper()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	done := make(chan struct{})

	var runErr error

	go func() {
		defer close(done)

		runErr = scheduler.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()

		timer := time.NewTimer(schedulerTestWait)
		defer timer.Stop()

		select {
		case <-done:
			if runErr != nil {
				t.Errorf("scheduler failed: %v", runErr)
			}

		case <-timer.C:
			t.Error("scheduler did not shut down")
		}
	})

	return cancel, done
}

func requireSchedulerStopped(
	t *testing.T,
	done <-chan struct{},
) {
	t.Helper()

	timer := time.NewTimer(schedulerTestWait)
	defer timer.Stop()

	select {
	case <-done:
		return

	case <-timer.C:
		t.Fatal("scheduler did not stop")
	}
}

func schedulerTestInventory(
	count int,
) []ConnectorCredentialState {
	states := make(
		[]ConnectorCredentialState,
		0,
		count,
	)

	for index := 1; index <= count; index++ {
		states = append(
			states,
			schedulerTestConnector(index),
		)
	}

	return states
}
func TestSchedulerWorkerCapacity(t *testing.T) {
	const capacity = 4

	states := schedulerTestInventory(6)

	started := make(chan string, len(states))
	release := make(chan struct{})

	var executing atomic.Int32
	var exceeded atomic.Bool

	scheduler := &Scheduler{
		workers:        capacity,
		reconcileEvery: 10 * time.Millisecond,

		list: func(
			context.Context,
		) ([]ConnectorCredentialState, error) {
			return states, nil
		},

		execute: func(
			ctx context.Context,
			id string,
			revision int64,
		) (int64, error) {
			count := executing.Add(1)
			defer executing.Add(-1)

			if count > capacity {
				exceeded.Store(true)
			}

			started <- id

			select {
			case <-release:
				return 1, nil

			case <-ctx.Done():
				return 0, ctx.Err()
			}
		},
	}

	cancel, done := startTestScheduler(t, scheduler)

	seen := make(map[string]struct{})

	for index := 0; index < capacity; index++ {
		id := receiveSchedulerTestValue(t, started)

		if _, exists := seen[id]; exists {
			t.Fatal("connector started overlapping execution")
		}

		seen[id] = struct{}{}
	}

	if executing.Load() != capacity {
		t.Fatal("scheduler did not fill available worker slots")
	}

	select {
	case <-started:
		t.Fatal("scheduler exceeded worker capacity")

	default:
	}

	// Release one worker and verify that another
	// eligible connector can obtain capacity.
	select {
	case release <- struct{}{}:

	case <-time.After(schedulerTestWait):
		t.Fatal("unable to release collection worker")
	}

	next := receiveSchedulerTestValue(t, started)

	if _, exists := seen[next]; exists {
		t.Fatal("previous connector was immediately rescheduled")
	}

	cancel()

	requireSchedulerStopped(t, done)

	if exceeded.Load() {
		t.Fatal("scheduler exceeded its concurrency limit")
	}

	if executing.Load() != 0 {
		t.Fatal("scheduler retained workers after shutdown")
	}
}
func TestSchedulerRevisionCancellation(t *testing.T) {
	initial := schedulerTestConnector(1)

	next := initial
	next.Connector.Revision++
	next.Connector.Config.Name = "Updated Proxmox"

	next.Connector.UpdatedAt =
		initial.Connector.UpdatedAt.Add(time.Second)

	var changed atomic.Bool
	var executing atomic.Int32
	var overlapping atomic.Bool

	started := make(chan int64, 4)
	canceled := make(chan struct{}, 1)

	releaseOld := make(chan struct{})
	var releaseOnce sync.Once

	release := func() {
		releaseOnce.Do(func() {
			close(releaseOld)
		})
	}
	defer release()

	scheduler := &Scheduler{
		workers:        2,
		reconcileEvery: 10 * time.Millisecond,

		list: func(
			context.Context,
		) ([]ConnectorCredentialState, error) {
			if changed.Load() {
				return []ConnectorCredentialState{
					next,
				}, nil
			}

			return []ConnectorCredentialState{
				initial,
			}, nil
		},

		execute: func(
			ctx context.Context,
			id string,
			revision int64,
		) (int64, error) {
			count := executing.Add(1)
			defer executing.Add(-1)

			if count > 1 {
				overlapping.Store(true)
			}

			started <- revision

			<-ctx.Done()

			if revision == initial.Connector.Revision {
				canceled <- struct{}{}

				// Simulate a canceled collection
				// that has not finished unwinding.
				<-releaseOld
			}

			return 0, ctx.Err()
		},
	}

	cancel, done := startTestScheduler(t, scheduler)

	first := receiveSchedulerTestValue(t, started)

	if first != initial.Connector.Revision {
		t.Fatal("incorrect initial connector revision")
	}

	changed.Store(true)

	receiveSchedulerTestValue(t, canceled)

	if executing.Load() != 1 {
		t.Fatal("cancellation released execution prematurely")
	}

	select {
	case <-started:
		t.Fatal("new revision started before old worker returned")

	default:
	}

	release()

	second := receiveSchedulerTestValue(t, started)

	if second != next.Connector.Revision {
		t.Fatal("scheduler did not execute updated revision")
	}

	cancel()

	requireSchedulerStopped(t, done)

	if overlapping.Load() {
		t.Fatal("connector revisions overlapped execution")
	}

	if executing.Load() != 0 {
		t.Fatal("connector execution remained active")
	}
}
func TestSchedulerReconciliationRecovery(t *testing.T) {
	initial := schedulerTestConnector(1)

	next := initial
	next.Connector.Revision++
	next.Connector.Config.Name = "Recovered configuration"

	next.Connector.UpdatedAt =
		initial.Connector.UpdatedAt.Add(time.Second)

	var stage atomic.Int32

	started := make(chan int64, 4)
	canceled := make(chan int64, 4)

	failedReads := make(chan struct{}, 16)

	scheduler := &Scheduler{
		workers:        2,
		reconcileEvery: 10 * time.Millisecond,

		list: func(
			context.Context,
		) ([]ConnectorCredentialState, error) {
			switch stage.Load() {
			case 1:
				select {
				case failedReads <- struct{}{}:
				default:
				}

				// Even a partial inventory must not
				// be accepted when retrieval failed.
				return []ConnectorCredentialState{
					next,
				}, errors.New(
					"synthetic inventory failure",
				)

			case 2:
				return []ConnectorCredentialState{
					next,
				}, nil

			default:
				return []ConnectorCredentialState{
					initial,
				}, nil
			}
		},

		execute: func(
			ctx context.Context,
			id string,
			revision int64,
		) (int64, error) {
			started <- revision

			<-ctx.Done()

			canceled <- revision

			return 0, ctx.Err()
		},
	}

	cancel, done := startTestScheduler(t, scheduler)

	first := receiveSchedulerTestValue(t, started)

	if first != initial.Connector.Revision {
		t.Fatal("incorrect initial execution")
	}

	// Simulate loss of authoritative configuration.
	stage.Store(1)

	stopped := receiveSchedulerTestValue(t, canceled)

	if stopped != initial.Connector.Revision {
		t.Fatal("incorrect execution was canceled")
	}

	// Observe multiple failed reconciliations.
	receiveSchedulerTestValue(t, failedReads)
	receiveSchedulerTestValue(t, failedReads)

	select {
	case <-started:
		t.Fatal("scheduler dispatched during repository failure")

	default:
	}

	// Restore authoritative configuration.
	stage.Store(2)

	recovered := receiveSchedulerTestValue(t, started)

	if recovered != next.Connector.Revision {
		t.Fatal("scheduler did not recover authoritative revision")
	}

	cancel()

	requireSchedulerStopped(t, done)
}
func TestSchedulerShutdownWaitsForWorker(t *testing.T) {
	state := schedulerTestConnector(1)

	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)

	releaseWorker := make(chan struct{})
	var releaseOnce sync.Once

	release := func() {
		releaseOnce.Do(func() {
			close(releaseWorker)
		})
	}
	defer release()

	scheduler := &Scheduler{
		workers:        1,
		reconcileEvery: 10 * time.Millisecond,

		list: func(
			context.Context,
		) ([]ConnectorCredentialState, error) {
			return []ConnectorCredentialState{
				state,
			}, nil
		},

		execute: func(
			ctx context.Context,
			id string,
			revision int64,
		) (int64, error) {
			started <- struct{}{}

			<-ctx.Done()

			canceled <- struct{}{}

			// Simulate cleanup that must finish
			// before database shutdown.
			<-releaseWorker

			return 0, ctx.Err()
		},
	}

	cancel, done := startTestScheduler(t, scheduler)

	receiveSchedulerTestValue(t, started)

	cancel()

	receiveSchedulerTestValue(t, canceled)

	select {
	case <-done:
		t.Fatal("scheduler returned before worker cleanup")

	default:
	}

	// Scheduler ownership must remain established
	// throughout shutdown.
	err := scheduler.Run(context.Background())

	if !errors.Is(err, ErrSchedulerAlreadyRunning) {
		t.Fatal("scheduler permitted execution during shutdown")
	}

	release()

	requireSchedulerStopped(t, done)

	if scheduler.running.Load() {
		t.Fatal("scheduler did not release lifecycle ownership")
	}
}
func TestSchedulerUnavailable(t *testing.T) {
	for _, scheduler := range []*Scheduler{
		nil,
		{},
		NewScheduler(nil, nil, nil),
	} {
		err := scheduler.Run(context.Background())

		if !errors.Is(err, ErrSchedulerUnavailable) {
			t.Fatal("unavailable scheduler accepted execution")
		}
	}
}

func TestSchedulerCanceledStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	var listed atomic.Bool
	var executed atomic.Bool

	scheduler := &Scheduler{
		workers:        1,
		reconcileEvery: time.Second,

		list: func(
			context.Context,
		) ([]ConnectorCredentialState, error) {
			listed.Store(true)

			return schedulerTestInventory(1), nil
		},

		execute: func(
			context.Context,
			string,
			int64,
		) (int64, error) {
			executed.Store(true)

			return 1, nil
		},
	}

	if err := scheduler.Run(ctx); err != nil {
		t.Fatal(err)
	}

	if listed.Load() || executed.Load() {
		t.Fatal("canceled scheduler initiated work")
	}

	if scheduler.running.Load() {
		t.Fatal("canceled startup retained scheduler ownership")
	}
}
