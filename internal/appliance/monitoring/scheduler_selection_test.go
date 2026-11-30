package monitoring

import (
	"errors"
	"testing"
	"time"
)

func reserveSchedulerExecution(
	t *testing.T,
	state *schedulerState,
	now time.Time,
) schedulerExecution {
	t.Helper()

	running, reserved, err := state.reserveDue(now)

	if err != nil {
		t.Fatal(err)
	}

	if !reserved {
		t.Fatal("expected an execution reservation")
	}

	if running.token == 0 {
		t.Fatal("execution token was not assigned")
	}

	return running
}

func assertNoSchedulerReservation(
	t *testing.T,
	state *schedulerState,
	now time.Time,
) {
	t.Helper()

	running, reserved, err := state.reserveDue(now)

	if err != nil {
		t.Fatal(err)
	}

	if reserved || running != (schedulerExecution{}) {
		t.Fatal("unexpected execution reservation")
	}
}

func TestSchedulerSelectionDueBoundary(t *testing.T) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	assertNoSchedulerReservation(
		t,
		state,
		schedulerTestTime.Add(-time.Nanosecond),
	)

	first := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	if first.check != check || first.token != 1 {
		t.Fatal("incorrect first execution reservation")
	}

	next := schedulerTestTime.Add(
		check.Config.Interval,
	)

	if !state.entries[check.ID].nextDue.Equal(next) {
		t.Fatal("incorrect next execution time")
	}

	if !state.nextDueTime().IsZero() {
		t.Fatal("active check remained available for dispatch")
	}

	assertNoSchedulerReservation(
		t,
		state,
		next,
	)

	if !state.completeExecution(
		check.ID,
		first.token,
		schedulerTestTime.Add(time.Second),
	) {
		t.Fatal("valid completion was rejected")
	}

	if !state.nextDueTime().Equal(next) {
		t.Fatal("completion changed the normal schedule")
	}

	assertNoSchedulerReservation(
		t,
		state,
		next.Add(-time.Nanosecond),
	)

	second := reserveSchedulerExecution(
		t,
		state,
		next,
	)

	if second.check != check ||
		second.token <= first.token {
		t.Fatal("incorrect subsequent execution reservation")
	}
}

func TestSchedulerSelectionOldestDueFirst(t *testing.T) {
	state := newSchedulerState()

	older := testSchedulerCheck(2, true)
	newer := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{older},
		schedulerTestTime,
	)

	now := schedulerTestTime.Add(time.Second)

	reconcileSchedulerState(
		t,
		state,
		[]Check{newer, older},
		now,
	)

	if !state.nextDueTime().Equal(schedulerTestTime) {
		t.Fatal("incorrect earliest due time")
	}

	first := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	if first.check.ID != older.ID {
		t.Fatal("identity ordering overrode oldest-due priority")
	}

	second := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	if second.check.ID != newer.ID {
		t.Fatal("remaining due check was not selected")
	}

	assertNoSchedulerReservation(t, state, now)
}

func TestSchedulerSelectionDeterministicTieBreak(
	t *testing.T,
) {
	state := newSchedulerState()

	first := testSchedulerCheck(1, true)
	second := testSchedulerCheck(2, true)
	third := testSchedulerCheck(3, true)
	disabled := testSchedulerCheck(4, false)

	reconcileSchedulerState(
		t,
		state,
		[]Check{third, second, disabled, first},
		schedulerTestTime,
	)

	for _, expected := range []Check{
		first, second, third,
	} {
		running := reserveSchedulerExecution(
			t,
			state,
			schedulerTestTime,
		)

		if running.check.ID != expected.ID {
			t.Fatal("equal due times were not ordered deterministically")
		}
	}

	assertNoSchedulerReservation(
		t,
		state,
		schedulerTestTime,
	)

	if !state.nextDueTime().IsZero() {
		t.Fatal("disabled or active check requested a timer")
	}

	if len(state.active) != 3 {
		t.Fatal("disabled check consumed execution capacity")
	}
}

func TestSchedulerSelectionGlobalCapacity(t *testing.T) {
	state := newSchedulerState()

	checks := make(
		[]Check,
		0,
		MaxConcurrentExecutions+4,
	)

	for i := 1; i <= MaxConcurrentExecutions+4; i++ {
		checks = append(
			checks,
			testSchedulerCheck(i, true),
		)
	}

	reconcileSchedulerState(
		t,
		state,
		checks,
		schedulerTestTime,
	)

	reserved := make(
		[]schedulerExecution,
		0,
		MaxConcurrentExecutions,
	)

	for i := 0; i < MaxConcurrentExecutions; i++ {
		running := reserveSchedulerExecution(
			t,
			state,
			schedulerTestTime,
		)

		if running.check.ID != checks[i].ID {
			t.Fatal("incorrect execution reservation order")
		}

		reserved = append(reserved, running)
	}

	now := schedulerTestTime.Add(
		3 * DefaultInterval,
	)

	assertNoSchedulerReservation(t, state, now)

	if len(state.active) != MaxConcurrentExecutions {
		t.Fatal("global concurrency limit was exceeded")
	}

	if !state.nextDueTime().IsZero() {
		t.Fatal("full execution capacity requested a timer")
	}

	// Cancel the first execution without completing
	// it. Cancellation must not free its slot.
	first := reserved[0]

	cancellations := state.requestCancellation(
		func(running schedulerExecution) bool {
			return running.token == first.token
		},
	)

	if len(cancellations) != 1 ||
		cancellations[0] != first.check.ID {
		t.Fatal("incorrect cancellation decision")
	}

	assertNoSchedulerReservation(t, state, now)

	if !state.completeExecution(
		first.check.ID,
		first.token,
		now,
	) {
		t.Fatal("canceled execution completion was rejected")
	}

	if len(state.active) != MaxConcurrentExecutions-1 {
		t.Fatal("completion did not release exactly one slot")
	}

	// The oldest waiting check takes the newly
	// available slot rather than a recently
	// completed execution.
	next := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	if next.check.ID !=
		checks[MaxConcurrentExecutions].ID {
		t.Fatal("waiting check was not prioritized")
	}

	if len(state.active) != MaxConcurrentExecutions {
		t.Fatal("execution capacity was not restored")
	}

	assertNoSchedulerReservation(t, state, now)
}

func TestSchedulerSelectionSkipsMissedIntervals(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	// Simulate a scheduler delay spanning many
	// execution intervals.
	now := schedulerTestTime.Add(
		10*check.Config.Interval + 7*time.Second,
	)

	running := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	expected := now.Add(check.Config.Interval)

	if !state.entries[check.ID].nextDue.Equal(
		expected,
	) {
		t.Fatal("missed intervals were retained")
	}

	completed := now.Add(time.Second)

	if !state.completeExecution(
		check.ID,
		running.token,
		completed,
	) {
		t.Fatal("execution completion was rejected")
	}

	// No catch-up execution may follow.
	assertNoSchedulerReservation(
		t,
		state,
		completed,
	)

	assertNoSchedulerReservation(
		t,
		state,
		expected.Add(-time.Nanosecond),
	)

	reserveSchedulerExecution(t, state, expected)
}

func TestSchedulerSelectionSkipsIntervalsWhileActive(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	running := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	// A slow local operation may outlive the normal
	// execution deadline and scheduling interval.
	now := schedulerTestTime.Add(
		3 * check.Config.Interval,
	)

	assertNoSchedulerReservation(t, state, now)

	if !state.completeExecution(
		check.ID,
		running.token,
		now,
	) {
		t.Fatal("long-running execution could not complete")
	}

	expected := now.Add(check.Config.Interval)

	if !state.nextDueTime().Equal(expected) {
		t.Fatal("overlapping missed interval was not skipped")
	}

	assertNoSchedulerReservation(t, state, now)

	reserveSchedulerExecution(
		t,
		state,
		expected,
	)
}
func TestSchedulerSelectionRejectsStaleCompletion(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	first := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	completed := schedulerTestTime.Add(time.Second)

	if !state.completeExecution(
		check.ID,
		first.token,
		completed,
	) {
		t.Fatal("valid completion was rejected")
	}

	if state.completeExecution(
		check.ID,
		first.token,
		completed,
	) {
		t.Fatal("duplicate completion was accepted")
	}

	now := schedulerTestTime.Add(
		check.Config.Interval,
	)

	second := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	if first.token == second.token {
		t.Fatal("execution token was reused")
	}

	for _, token := range []uint64{
		0,
		first.token,
		second.token + 1,
	} {
		if state.completeExecution(
			check.ID,
			token,
			now,
		) {
			t.Fatal("incorrect execution token was accepted")
		}
	}

	if state.completeExecution(
		missingCheckID,
		second.token,
		now,
	) {
		t.Fatal("incorrect check identity was accepted")
	}

	current, exists := state.active[check.ID]

	if !exists || current.token != second.token {
		t.Fatal("stale completion released a newer execution")
	}

	if !state.completeExecution(
		check.ID,
		second.token,
		now.Add(time.Second),
	) {
		t.Fatal("current execution could not complete")
	}
}

func TestSchedulerSelectionRevisedExecution(t *testing.T) {
	state := newSchedulerState()

	original := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{original},
		schedulerTestTime,
	)

	first := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	updated := original
	updated.Revision++
	updated.Config.Port = 8443
	updated.UpdatedAt = schedulerTestTime.Add(
		time.Second,
	)

	cancellations := reconcileSchedulerState(
		t,
		state,
		[]Check{updated},
		updated.UpdatedAt,
	)

	if len(cancellations) != 1 ||
		cancellations[0] != original.ID {
		t.Fatal("obsolete execution was not canceled")
	}

	// The revised check cannot overlap its obsolete
	// execution, even though it is immediately due.
	assertNoSchedulerReservation(
		t,
		state,
		updated.UpdatedAt,
	)

	completed := updated.UpdatedAt.Add(
		time.Second,
	)

	if !state.completeExecution(
		original.ID,
		first.token,
		completed,
	) {
		t.Fatal("obsolete execution could not complete")
	}

	if !state.nextDueTime().Equal(
		updated.UpdatedAt,
	) {
		t.Fatal("obsolete completion changed the revised schedule")
	}

	second := reserveSchedulerExecution(
		t,
		state,
		completed,
	)

	if second.check != updated ||
		second.token == first.token ||
		second.cancelRequested {
		t.Fatal("incorrect revised execution reservation")
	}

	if state.completeExecution(
		original.ID,
		first.token,
		completed,
	) {
		t.Fatal("obsolete completion released revised execution")
	}
}

func TestSchedulerSelectionRemovedConfiguration(
	t *testing.T,
) {
	for _, remove := range []bool{false, true} {
		name := "disabled"

		if remove {
			name = "deleted"
		}

		t.Run(name, func(t *testing.T) {
			state := newSchedulerState()

			check := testSchedulerCheck(1, true)

			reconcileSchedulerState(
				t,
				state,
				[]Check{check},
				schedulerTestTime,
			)

			running := reserveSchedulerExecution(
				t,
				state,
				schedulerTestTime,
			)

			now := schedulerTestTime.Add(time.Second)

			var checks []Check

			if !remove {
				disabled := check
				disabled.Revision++
				disabled.Config.Enabled = false
				disabled.UpdatedAt = now

				checks = []Check{disabled}
			}

			cancellations := reconcileSchedulerState(
				t,
				state,
				checks,
				now,
			)

			if len(cancellations) != 1 ||
				cancellations[0] != check.ID {
				t.Fatal("obsolete execution was not canceled")
			}

			if !state.completeExecution(
				check.ID,
				running.token,
				now,
			) {
				t.Fatal("obsolete execution could not complete")
			}

			if len(state.active) != 0 {
				t.Fatal("execution capacity was not released")
			}

			if remove {
				if len(state.entries) != 0 {
					t.Fatal("completion resurrected deleted check")
				}
			} else {
				entry := state.entries[check.ID]

				if entry.check.Config.Enabled ||
					!entry.nextDue.IsZero() {
					t.Fatal("completion resurrected disabled check")
				}
			}

			assertNoSchedulerReservation(
				t,
				state,
				now.Add(time.Hour),
			)

			if !state.nextDueTime().IsZero() {
				t.Fatal("removed check requested a dispatch timer")
			}
		})
	}
}

func TestSchedulerSelectionSuspension(t *testing.T) {
	state := newSchedulerState()

	first := testSchedulerCheck(1, true)
	second := testSchedulerCheck(2, true)

	assertNoSchedulerReservation(
		t,
		state,
		schedulerTestTime,
	)

	reconcileSchedulerState(
		t,
		state,
		[]Check{first, second},
		schedulerTestTime,
	)

	running := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	state.suspend()

	now := schedulerTestTime.Add(time.Second)

	assertNoSchedulerReservation(t, state, now)

	if !state.nextDueTime().IsZero() {
		t.Fatal("suspended scheduler requested a timer")
	}

	if !state.completeExecution(
		running.check.ID,
		running.token,
		now,
	) {
		t.Fatal("suspended scheduler rejected completion")
	}

	assertNoSchedulerReservation(t, state, now)

	reconcileSchedulerState(
		t,
		state,
		[]Check{first, second},
		now,
	)

	next := reserveSchedulerExecution(
		t,
		state,
		now,
	)

	if next.check.ID != second.ID {
		t.Fatal("recovery discarded waiting check priority")
	}
}

func TestSchedulerSelectionRejectsInvalidTime(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	_, reserved, err := state.reserveDue(time.Time{})

	if reserved ||
		!errors.Is(err, ErrInvalidSchedulerTime) {
		t.Fatal("invalid scheduling time was accepted")
	}

	if len(state.active) != 0 ||
		state.lastExecutionToken != 0 {
		t.Fatal("invalid reservation changed state")
	}

	running := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	if state.completeExecution(
		check.ID,
		running.token,
		time.Time{},
	) {
		t.Fatal("invalid completion time was accepted")
	}

	if len(state.active) != 1 {
		t.Fatal("invalid completion released capacity")
	}
}

func TestSchedulerSelectionTokenExhaustion(t *testing.T) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		schedulerTestTime,
	)

	// Simulate the final representable token.
	state.lastExecutionToken = ^uint64(0) - 1

	running := reserveSchedulerExecution(
		t,
		state,
		schedulerTestTime,
	)

	if running.token != ^uint64(0) {
		t.Fatal("incorrect final execution token")
	}

	if !state.completeExecution(
		check.ID,
		running.token,
		schedulerTestTime.Add(time.Second),
	) {
		t.Fatal("final execution could not complete")
	}

	now := schedulerTestTime.Add(
		check.Config.Interval,
	)

	_, reserved, err := state.reserveDue(now)

	if reserved ||
		!errors.Is(err, ErrSchedulerTokenExhausted) {
		t.Fatal("execution token exhaustion was not enforced")
	}

	if len(state.active) != 0 ||
		state.lastExecutionToken != ^uint64(0) ||
		!state.entries[check.ID].nextDue.Equal(now) {
		t.Fatal("failed reservation corrupted scheduler state")
	}
}
