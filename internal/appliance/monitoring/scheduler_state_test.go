package monitoring

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

var schedulerTestTime = time.Date(
	2026, time.January, 1,
	12, 0, 0, 0,
	time.UTC,
)

func testSchedulerCheck(
	number int,
	enabled bool,
) Check {
	cfg := testCheckConfig(TypeTCP)

	cfg.Name = fmt.Sprintf("Scheduler check %d", number)
	cfg.Enabled = enabled

	return Check{
		ID: fmt.Sprintf(
			"00000000-0000-4000-8000-%012x",
			number,
		),
		Revision:  1,
		Config:    cfg,
		CreatedAt: schedulerTestTime,
		UpdatedAt: schedulerTestTime,
	}
}

func reconcileSchedulerState(
	t *testing.T,
	state *schedulerState,
	checks []Check,
	now time.Time,
) []string {
	t.Helper()

	cancellations, err := state.reconcile(
		checks,
		now,
	)

	if err != nil {
		t.Fatal(err)
	}

	return cancellations
}

func TestSchedulerStateInitialReconciliation(
	t *testing.T,
) {
	state := newSchedulerState()

	if state.ready {
		t.Fatal("scheduler became ready before reconciliation")
	}

	enabled := testSchedulerCheck(1, true)
	disabled := testSchedulerCheck(2, false)

	cancellations := reconcileSchedulerState(
		t,
		state,
		[]Check{enabled, disabled},
		schedulerTestTime,
	)

	if !state.ready {
		t.Fatal("valid snapshot did not enable scheduling")
	}

	if len(state.entries) != 2 ||
		len(state.active) != 0 ||
		len(cancellations) != 0 {
		t.Fatal("incorrect initial scheduler state")
	}

	if !state.entries[enabled.ID].nextDue.Equal(
		schedulerTestTime,
	) {
		t.Fatal("enabled check was not immediately eligible")
	}

	if !state.entries[disabled.ID].nextDue.IsZero() {
		t.Fatal("disabled check became eligible")
	}
}

func TestSchedulerStatePreservesUnchangedSchedule(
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

	expectedDue := schedulerTestTime.Add(
		check.Config.Interval,
	)

	entry := state.entries[check.ID]
	entry.nextDue = expectedDue
	state.entries[check.ID] = entry

	// Configuration reconciliation must not reset
	// execution eligibility on every poll.
	for i := 1; i <= 10; i++ {
		cancellations := reconcileSchedulerState(
			t,
			state,
			[]Check{check},
			schedulerTestTime.Add(
				time.Duration(i)*time.Second,
			),
		)

		if len(cancellations) != 0 {
			t.Fatal("unchanged check requested cancellation")
		}

		if !state.entries[check.ID].nextDue.Equal(
			expectedDue,
		) {
			t.Fatal("unchanged schedule was reset")
		}
	}
}

func TestSchedulerStateRevisionReconciliation(
	t *testing.T,
) {
	state := newSchedulerState()

	original := testSchedulerCheck(1, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{original},
		schedulerTestTime,
	)

	// Simulate an outstanding execution of the
	// original configuration.
	state.active[original.ID] = schedulerExecution{
		check: original,
	}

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

	entry := state.entries[original.ID]

	if entry.check != updated ||
		!entry.nextDue.Equal(updated.UpdatedAt) {
		t.Fatal("updated configuration was not reconciled")
	}

	running, exists := state.active[original.ID]

	if !exists ||
		running.check.Revision != original.Revision ||
		!running.cancelRequested {
		t.Fatal("obsolete execution slot was released prematurely")
	}

	// A later poll must not request cancellation
	// repeatedly or resurrect the old execution.
	cancellations = reconcileSchedulerState(
		t,
		state,
		[]Check{updated},
		updated.UpdatedAt.Add(time.Second),
	)

	if len(cancellations) != 0 ||
		len(state.active) != 1 {
		t.Fatal("cancellation decision was not idempotent")
	}
}

func TestSchedulerStateDisableAndDelete(
	t *testing.T,
) {
	state := newSchedulerState()

	first := testSchedulerCheck(1, true)
	second := testSchedulerCheck(2, true)
	third := testSchedulerCheck(3, true)

	reconcileSchedulerState(
		t,
		state,
		[]Check{first, second, third},
		schedulerTestTime,
	)

	for _, check := range []Check{
		first, second, third,
	} {
		state.active[check.ID] = schedulerExecution{
			check: check,
		}
	}

	disabled := first
	disabled.Revision++
	disabled.Config.Enabled = false
	disabled.UpdatedAt = schedulerTestTime.Add(
		time.Second,
	)

	// Disable first, delete second, preserve third.
	cancellations := reconcileSchedulerState(
		t,
		state,
		[]Check{third, disabled},
		disabled.UpdatedAt,
	)

	if len(cancellations) != 2 ||
		cancellations[0] != first.ID ||
		cancellations[1] != second.ID {
		t.Fatal("incorrect cancellation decisions")
	}

	if len(state.entries) != 2 ||
		len(state.active) != 3 {
		t.Fatal("configuration removal released execution capacity")
	}

	if !state.entries[first.ID].nextDue.IsZero() {
		t.Fatal("disabled check remained eligible")
	}

	if _, exists := state.entries[second.ID]; exists {
		t.Fatal("deleted configuration remained scheduled")
	}

	if !state.active[first.ID].cancelRequested ||
		!state.active[second.ID].cancelRequested ||
		state.active[third.ID].cancelRequested {
		t.Fatal("incorrect active execution state")
	}

	// Re-enable the first check while its obsolete
	// execution is still outstanding.
	reenabled := disabled
	reenabled.Revision++
	reenabled.Config.Enabled = true
	reenabled.UpdatedAt = disabled.UpdatedAt.Add(
		time.Second,
	)

	cancellations = reconcileSchedulerState(
		t,
		state,
		[]Check{reenabled, third},
		reenabled.UpdatedAt,
	)

	if len(cancellations) != 0 {
		t.Fatal("cancellation was requested repeatedly")
	}

	if !state.entries[first.ID].nextDue.Equal(
		reenabled.UpdatedAt,
	) {
		t.Fatal("re-enabled check was not made eligible")
	}

	if !state.active[first.ID].cancelRequested {
		t.Fatal("re-enabling resurrected obsolete execution")
	}
}

func TestSchedulerStateSuspendAndRecover(
	t *testing.T,
) {
	state := newSchedulerState()

	first := testSchedulerCheck(1, true)
	second := testSchedulerCheck(2, true)

	checks := []Check{first, second}

	reconcileSchedulerState(
		t,
		state,
		checks,
		schedulerTestTime,
	)

	state.active[first.ID] = schedulerExecution{
		check: first,
	}

	cancellations := state.suspend()

	if state.ready ||
		len(cancellations) != 1 ||
		cancellations[0] != first.ID {
		t.Fatal("scheduler did not suspend safely")
	}

	if len(state.entries) != 2 ||
		len(state.active) != 1 {
		t.Fatal("suspension discarded scheduler state")
	}

	if len(state.suspend()) != 0 {
		t.Fatal("suspension repeated cancellation")
	}

	cancellations = reconcileSchedulerState(
		t,
		state,
		checks,
		schedulerTestTime.Add(5*time.Second),
	)

	if !state.ready ||
		len(cancellations) != 0 {
		t.Fatal("scheduler failed to recover")
	}

	if !state.active[first.ID].cancelRequested {
		t.Fatal("recovery cleared an outstanding cancellation")
	}

	if !state.entries[second.ID].nextDue.Equal(
		schedulerTestTime,
	) {
		t.Fatal("recovery discarded existing eligibility")
	}
}
func TestSchedulerStateRejectsInvalidSnapshots(
	t *testing.T,
) {
	tests := []struct {
		name   string
		mutate func(*Check)
	}{
		{
			"invalid identity",
			func(c *Check) {
				c.ID = "invalid"
			},
		},
		{
			"invalid configuration",
			func(c *Check) {
				c.Config.Port = 0
			},
		},
		{
			"invalid revision",
			func(c *Check) {
				c.Revision = 0
			},
		},
		{
			"revision rollback",
			func(c *Check) {
				c.Revision--
			},
		},
		{
			"configuration change without revision",
			func(c *Check) {
				c.Config.Port = 8443
			},
		},
		{
			"timestamp change without revision",
			func(c *Check) {
				c.UpdatedAt = c.UpdatedAt.Add(time.Second)
			},
		},
		{
			"creation timestamp changed",
			func(c *Check) {
				c.Revision++
				c.CreatedAt = c.CreatedAt.Add(-time.Second)
			},
		},
		{
			"update timestamp rollback",
			func(c *Check) {
				c.Revision++
				c.UpdatedAt = c.CreatedAt
			},
		},
		{
			"missing timestamp",
			func(c *Check) {
				c.CreatedAt = time.Time{}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := newSchedulerState()

			original := testSchedulerCheck(1, true)
			original.Revision = 2

			original.UpdatedAt = schedulerTestTime.Add(
				time.Second,
			)

			reconcileSchedulerState(
				t,
				state,
				[]Check{original},
				original.UpdatedAt,
			)

			state.active[original.ID] = schedulerExecution{
				check: original,
			}

			invalid := original
			tc.mutate(&invalid)

			// A valid record preceding an invalid
			// record must not be partially applied.
			additional := testSchedulerCheck(2, true)

			cancellations, err := state.reconcile(
				[]Check{additional, invalid},
				original.UpdatedAt.Add(time.Second),
			)

			if !errors.Is(
				err,
				ErrInvalidSchedulerSnapshot,
			) {
				t.Fatalf(
					"invalid snapshot accepted: %v",
					err,
				)
			}

			if state.ready {
				t.Fatal("invalid snapshot permitted scheduling")
			}

			if len(state.entries) != 1 ||
				state.entries[original.ID].check != original {
				t.Fatal("invalid snapshot partially replaced configuration")
			}

			if len(cancellations) != 1 ||
				cancellations[0] != original.ID {
				t.Fatal("invalid snapshot did not request cancellation")
			}

			running, exists := state.active[original.ID]

			if !exists || !running.cancelRequested {
				t.Fatal("invalid snapshot discarded active execution")
			}
		})
	}
}

func TestSchedulerStateRejectsDuplicateIdentity(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	_, err := state.reconcile(
		[]Check{check, check},
		schedulerTestTime,
	)

	if !errors.Is(
		err,
		ErrInvalidSchedulerSnapshot,
	) {
		t.Fatalf("duplicate identity accepted: %v", err)
	}

	if state.ready || len(state.entries) != 0 {
		t.Fatal("duplicate snapshot changed scheduler state")
	}
}

func TestSchedulerStateConfigurationCapacity(
	t *testing.T,
) {
	state := newSchedulerState()

	checks := make([]Check, 0, MaxChecks+1)

	for i := 1; i <= MaxChecks; i++ {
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

	if !state.ready ||
		len(state.entries) != MaxChecks {
		t.Fatal("valid maximum capacity was rejected")
	}

	checks = append(
		checks,
		testSchedulerCheck(MaxChecks+1, false),
	)

	_, err := state.reconcile(
		checks,
		schedulerTestTime.Add(time.Second),
	)

	if !errors.Is(
		err,
		ErrInvalidSchedulerSnapshot,
	) {
		t.Fatalf("excess configuration capacity accepted: %v", err)
	}

	if state.ready ||
		len(state.entries) != MaxChecks {
		t.Fatal("excess capacity replaced valid configuration")
	}
}

func TestSchedulerStateEmptySnapshot(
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

	state.active[check.ID] = schedulerExecution{
		check: check,
	}

	cancellations := reconcileSchedulerState(
		t,
		state,
		nil,
		schedulerTestTime.Add(time.Second),
	)

	if !state.ready ||
		len(state.entries) != 0 {
		t.Fatal("valid empty snapshot was rejected")
	}

	if len(cancellations) != 1 ||
		cancellations[0] != check.ID {
		t.Fatal("removed execution was not canceled")
	}

	if len(state.active) != 1 ||
		!state.active[check.ID].cancelRequested {
		t.Fatal("removed execution slot was released")
	}
}

func TestSchedulerStateRejectsMissingScheduleTime(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)

	_, err := state.reconcile(
		[]Check{check},
		time.Time{},
	)

	if !errors.Is(
		err,
		ErrInvalidSchedulerSnapshot,
	) {
		t.Fatalf("missing scheduling time accepted: %v", err)
	}

	if state.ready || len(state.entries) != 0 {
		t.Fatal("invalid scheduling time changed state")
	}
}

func TestSchedulerStateRetainsExecutionRevision(
	t *testing.T,
) {
	state := newSchedulerState()

	check := testSchedulerCheck(1, true)
	check.Revision = 2
	check.UpdatedAt = schedulerTestTime.Add(
		time.Second,
	)

	reconcileSchedulerState(
		t,
		state,
		[]Check{check},
		check.UpdatedAt,
	)

	state.active[check.ID] = schedulerExecution{
		check: check,
	}

	// Remove the configuration while its execution
	// remains outstanding.
	reconcileSchedulerState(
		t,
		state,
		nil,
		check.UpdatedAt.Add(time.Second),
	)

	older := check
	older.Revision--

	cancellations, err := state.reconcile(
		[]Check{older},
		check.UpdatedAt.Add(2*time.Second),
	)

	if !errors.Is(
		err,
		ErrInvalidSchedulerSnapshot,
	) {
		t.Fatalf("obsolete revision accepted: %v", err)
	}

	if state.ready ||
		len(state.entries) != 0 ||
		len(state.active) != 1 {
		t.Fatal("invalid revision corrupted scheduler state")
	}

	if len(cancellations) != 0 {
		t.Fatal("outstanding cancellation was repeated")
	}
}
