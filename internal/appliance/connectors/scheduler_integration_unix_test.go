//go:build linux || darwin

package connectors

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type schedulerIntegrationAttempt struct {
	ctx     context.Context
	state   ConnectorCredentialState
	release chan struct{}
}

type schedulerIntegrationCompletion struct {
	revision int64
	sequence int64
	err      error
}

type schedulerIntegrationHarness struct {
	started   chan *schedulerIntegrationAttempt
	completed chan schedulerIntegrationCompletion
	listed    chan []ConnectorCredentialState
	abort     chan struct{}

	active      atomic.Int32
	overlapping atomic.Bool
}

func startSchedulerIntegration(
	t *testing.T,
	r *Repository,
) (
	*schedulerIntegrationHarness,
	context.CancelFunc,
	<-chan struct{},
) {
	t.Helper()

	h := &schedulerIntegrationHarness{
		started: make(
			chan *schedulerIntegrationAttempt,
			16,
		),

		completed: make(
			chan schedulerIntegrationCompletion,
			16,
		),

		listed: make(
			chan []ConnectorCredentialState,
			1,
		),

		abort: make(chan struct{}),
	}

	collector := runnerTestCollector(func(
		ctx context.Context,
		state ConnectorCredentialState,
		record *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		if record == nil ||
			record.ConnectorID != state.Connector.ID ||
			record.Generation != state.Generation {
			return CollectionResult{},
				ErrCredentialRecordInconsistent
		}

		started := time.Now()

		attempt := &schedulerIntegrationAttempt{
			ctx:     ctx,
			state:   state,
			release: make(chan struct{}),
		}

		select {
		case h.started <- attempt:

		case <-ctx.Done():
			return CollectionResult{}, ctx.Err()

		case <-h.abort:
			return CollectionResult{}, context.Canceled
		}

		// Deliberately retain execution ownership
		// until the test permits collection to return.
		//
		// This models delayed cleanup after cancellation.
		select {
		case <-attempt.release:

		case <-h.abort:
			return CollectionResult{}, context.Canceled
		}

		result := publicationTestResult(
			state,
			0,
			CollectionSuccess,
		)

		result.StartedAt = started.UTC().
			Truncate(time.Millisecond)

		result.CompletedAt = time.Now().UTC().
			Truncate(time.Millisecond)

		result.Duration = time.Since(started).
			Truncate(time.Millisecond)

		// Return a successful result even when canceled.
		// The collection runner must reject it.
		return result, nil
	})

	runner := NewCollectionRunner(r, collector)

	scheduler := NewScheduler(r, runner, nil)

	scheduler.workers = 2
	scheduler.reconcileEvery = 10 * time.Millisecond

	scheduler.list = func(
		ctx context.Context,
	) ([]ConnectorCredentialState, error) {
		states, err := r.List(ctx)

		if err == nil {
			select {
			case h.listed <- states:
			default:
			}
		}

		return states, err
	}

	scheduler.execute = func(
		ctx context.Context,
		id string,
		revision int64,
	) (int64, error) {
		count := h.active.Add(1)
		defer h.active.Add(-1)

		// Each integration test configures one connector.
		if count > 1 {
			h.overlapping.Store(true)
		}

		sequence, err := runner.Run(
			ctx,
			id,
			revision,
		)

		select {
		case h.completed <- schedulerIntegrationCompletion{
			revision: revision,
			sequence: sequence,
			err:      err,
		}:

		case <-h.abort:
		}

		return sequence, err
	}

	cancel, done := startTestScheduler(t, scheduler)

	// Registered after the scheduler cleanup so
	// blocked test workers are released before joining.
	t.Cleanup(func() {
		cancel()
		close(h.abort)
	})

	return h, cancel, done
}
func requireSchedulerIntegrationAttempt(
	t *testing.T,
	h *schedulerIntegrationHarness,
	expected ConnectorCredentialState,
) *schedulerIntegrationAttempt {
	t.Helper()

	attempt := receiveSchedulerTestValue(
		t,
		h.started,
	)

	if attempt.state != expected {
		t.Fatal("scheduler executed incorrect connector state")
	}

	return attempt
}

func finishSchedulerIntegrationAttempt(
	t *testing.T,
	h *schedulerIntegrationHarness,
	attempt *schedulerIntegrationAttempt,
	expectedError error,
) int64 {
	t.Helper()

	close(attempt.release)

	completion := receiveSchedulerTestValue(
		t,
		h.completed,
	)

	if completion.revision !=
		attempt.state.Connector.Revision {
		t.Fatal("incorrect completed connector revision")
	}

	if !errors.Is(completion.err, expectedError) {
		t.Fatalf(
			"expected execution error %v, got %v",
			expectedError,
			completion.err,
		)
	}

	if expectedError != nil {
		if completion.sequence != 0 {
			t.Fatal("failed execution returned publication sequence")
		}
	} else if completion.sequence < 1 {
		t.Fatal("successful execution was not published")
	}

	return completion.sequence
}

func mutateSchedulerIntegrationConnector(
	t *testing.T,
	r *Repository,
	state ConnectorCredentialState,
	mutation ConnectorMutation,
) ConnectorCredentialState {
	t.Helper()

	next, err := r.MutateConfig(
		context.Background(),
		state.Connector.ID,
		state.Connector.Revision,
		mutation,
	)
	if err != nil {
		t.Fatal(err)
	}

	return next
}

func renameSchedulerIntegrationConnector(
	t *testing.T,
	r *Repository,
	state ConnectorCredentialState,
	name string,
) ConnectorCredentialState {
	t.Helper()

	cfg := state.Connector.Config
	cfg.Name = name

	return mutateSchedulerIntegrationConnector(
		t,
		r,
		state,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
}

// Wait for repeated authoritative observations of
// the expected revision while an older worker remains
// active.
//
// Two matching inventory reads ensure the previous
// successful reconciliation has been processed.
func awaitSchedulerIntegrationInventory(
	t *testing.T,
	h *schedulerIntegrationHarness,
	expected ConnectorCredentialState,
) {
	t.Helper()

	timer := time.NewTimer(schedulerTestWait)
	defer timer.Stop()

	matches := 0

	for matches < 2 {
		select {
		case states := <-h.listed:
			if len(states) == 1 &&
				states[0] == expected {
				matches++
			} else {
				matches = 0
			}

		case <-timer.C:
			t.Fatal("scheduler did not observe expected inventory")
		}
	}
}

func requireSchedulerIntegrationBlocked(
	t *testing.T,
	h *schedulerIntegrationHarness,
) {
	t.Helper()

	if h.active.Load() != 1 {
		t.Fatal("incorrect active execution ownership")
	}

	select {
	case <-h.started:
		t.Fatal("new revision overlapped unfinished execution")

	default:
	}

	if h.overlapping.Load() {
		t.Fatal("overlapping connector execution detected")
	}
}
func TestSchedulerIntegrationConnectorLifecycle(
	t *testing.T,
) {
	ctx := context.Background()

	r := openInitializedConnectorRepository(t)

	h, cancel, done := startSchedulerIntegration(t, r)

	// Start the scheduler with no configured connectors.
	initial := receiveSchedulerTestValue(t, h.listed)

	if len(initial) != 0 {
		t.Fatal("initial scheduler inventory was not empty")
	}

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic integration credential",
	)

	awaitSchedulerIntegrationInventory(t, h, current)

	select {
	case <-h.started:
		t.Fatal("disabled connector initiated collection")

	default:
	}

	// Enable the connector while the scheduler
	// is already running.
	current = mutateSchedulerIntegrationConnector(
		t,
		r,
		current,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	id := current.Connector.ID

	first := requireSchedulerIntegrationAttempt(
		t,
		h,
		current,
	)

	sequence := finishSchedulerIntegrationAttempt(
		t,
		h,
		first,
		nil,
	)

	requirePublishedSnapshot(
		t,
		r,
		id,
		sequence,
		1,
	)

	// Change configuration to make another
	// collection immediately eligible.
	current = renameSchedulerIntegrationConnector(
		t,
		r,
		current,
		"Updated integration connector",
	)

	second := requireSchedulerIntegrationAttempt(
		t,
		h,
		current,
	)

	// Disable while collection is active.
	disabled := mutateSchedulerIntegrationConnector(
		t,
		r,
		current,
		ConnectorMutation{
			Type: MutationDisable,
		},
	)

	receiveSchedulerTestValue(
		t,
		second.ctx.Done(),
	)

	requirePublishedSnapshot(
		t,
		r,
		id,
		sequence,
		1,
	)

	// Reenable before the canceled collection
	// has finished returning.
	reenabled := mutateSchedulerIntegrationConnector(
		t,
		r,
		disabled,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	awaitSchedulerIntegrationInventory(
		t,
		h,
		reenabled,
	)

	requireSchedulerIntegrationBlocked(t, h)

	finishSchedulerIntegrationAttempt(
		t,
		h,
		second,
		context.Canceled,
	)

	third := requireSchedulerIntegrationAttempt(
		t,
		h,
		reenabled,
	)

	requirePublicationHistoryCount(
		t,
		r,
		id,
		1,
	)

	// Delete the connector while its newest
	// collection attempt is still active.
	if err := r.Delete(
		ctx,
		id,
		reenabled.Connector.Revision,
	); err != nil {
		t.Fatal(err)
	}

	receiveSchedulerTestValue(
		t,
		third.ctx.Done(),
	)

	finishSchedulerIntegrationAttempt(
		t,
		h,
		third,
		context.Canceled,
	)

	_, err := r.Get(ctx, id)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("deleted connector remained persisted")
	}

	requireRepositoryRecordCounts(
		t,
		r,
		id,
		0, 0, 0, 0,
	)

	cancel()

	requireSchedulerStopped(t, done)

	if h.overlapping.Load() {
		t.Fatal("connector lifecycle produced overlapping execution")
	}

	if h.active.Load() != 0 {
		t.Fatal("scheduler retained active execution")
	}

	requireEncryptionReservationCount(t, r.db, 1)
}
func TestSchedulerIntegrationCredentialReplacement(
	t *testing.T,
) {
	ctx := context.Background()

	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic original credential",
	)

	current = mutateSchedulerIntegrationConnector(
		t,
		r,
		current,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	id := current.Connector.ID

	h, cancel, done := startSchedulerIntegration(t, r)

	first := requireSchedulerIntegrationAttempt(
		t,
		h,
		current,
	)

	sequence := finishSchedulerIntegrationAttempt(
		t,
		h,
		first,
		nil,
	)

	requirePublishedSnapshot(
		t,
		r,
		id,
		sequence,
		1,
	)

	current = renameSchedulerIntegrationConnector(
		t,
		r,
		current,
		"Credential replacement integration",
	)

	obsolete := requireSchedulerIntegrationAttempt(
		t,
		h,
		current,
	)

	// Replace credentials while the previous
	// generation is still executing.
	replaced := replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic replacement credential",
	)

	if replaced.Generation != current.Generation+1 ||
		replaced.Connector.Config.Enabled {
		t.Fatal("incorrect credential replacement transition")
	}

	receiveSchedulerTestValue(
		t,
		obsolete.ctx.Done(),
	)

	observation := requireConnectorObservation(
		t,
		r,
		id,
	)

	if observation.Snapshot != nil ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Availability != "disabled" {
		t.Fatal("credential replacement retained old observations")
	}

	requireRepositoryRecordCounts(
		t,
		r,
		id,
		1, 1, 0, 0,
	)

	enabled := mutateSchedulerIntegrationConnector(
		t,
		r,
		replaced,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	awaitSchedulerIntegrationInventory(
		t,
		h,
		enabled,
	)

	requireSchedulerIntegrationBlocked(t, h)

	// The obsolete collector returns success
	// despite cancellation.
	finishSchedulerIntegrationAttempt(
		t,
		h,
		obsolete,
		context.Canceled,
	)

	replacement := requireSchedulerIntegrationAttempt(
		t,
		h,
		enabled,
	)

	if replacement.state.Generation != replaced.Generation {
		t.Fatal("scheduler used obsolete credential generation")
	}

	observation = requireConnectorObservation(
		t,
		r,
		id,
	)

	if observation.Snapshot != nil ||
		observation.Availability != "unknown" {
		t.Fatal("obsolete execution restored invalidated snapshot")
	}

	requireRepositoryCredential(
		t,
		r,
		id,
		"synthetic replacement credential",
	)

	published := finishSchedulerIntegrationAttempt(
		t,
		h,
		replacement,
		nil,
	)

	observation = requireConnectorObservation(
		t,
		r,
		id,
	)

	if observation.Availability != "available" ||
		observation.Freshness != SnapshotFreshnessFresh ||
		observation.Snapshot == nil ||
		observation.Snapshot.Collection.Sequence != published {
		t.Fatal("replacement collection did not restore observations")
	}

	requirePublicationHistoryCount(t, r, id, 2)

	requireEncryptionReservationCount(t, r.db, 2)

	// Start another collection to verify actual
	// scheduler and database shutdown ordering.
	current = renameSchedulerIntegrationConnector(
		t,
		r,
		enabled,
		"Shutdown integration",
	)

	shutdownAttempt := requireSchedulerIntegrationAttempt(
		t,
		h,
		current,
	)

	cancel()

	receiveSchedulerTestValue(
		t,
		shutdownAttempt.ctx.Done(),
	)

	select {
	case <-done:
		t.Fatal("scheduler returned before collection completed")

	default:
	}

	// The database must remain available while
	// active workers are still unwinding.
	stored, err := r.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if stored != current {
		t.Fatal("incorrect configuration during shutdown")
	}

	finishSchedulerIntegrationAttempt(
		t,
		h,
		shutdownAttempt,
		context.Canceled,
	)

	requireSchedulerStopped(t, done)

	if h.active.Load() != 0 ||
		h.overlapping.Load() {
		t.Fatal("scheduler execution ownership violated")
	}

	requirePublicationHistoryCount(t, r, id, 2)

	requireEncryptionReservationCount(t, r.db, 2)

	// Closing persistent storage is now safe.
	if err := r.db.Close(); err != nil {
		t.Fatal(err)
	}
}
