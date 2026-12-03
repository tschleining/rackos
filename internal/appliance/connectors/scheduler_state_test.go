package connectors

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func schedulerTestTime() time.Time {
	return time.Date(
		2026, time.December, 1,
		12, 0, 0, 0,
		time.UTC,
	)
}

func schedulerTestConnector(
	number int,
) ConnectorCredentialState {
	connector := validConnector()

	connector.ID = fmt.Sprintf(
		"00000000-0000-4000-8000-%012x",
		number,
	)

	connector.Revision = 1
	connector.Config.Enabled = true
	connector.Config.Interval = 60 * time.Second
	connector.Config.Timeout = 15 * time.Second

	connector.CreatedAt = schedulerTestTime()
	connector.UpdatedAt = schedulerTestTime()

	return ConnectorCredentialState{
		Connector:   connector,
		Generation:  1,
		Provisioned: true,
	}
}

func reconcileTestSchedule(
	t *testing.T,
	s *schedulerState,
	states []ConnectorCredentialState,
	now time.Time,
) []*scheduledCollection {
	t.Helper()

	cancellations, err := s.reconcile(
		states,
		now,
	)

	if err != nil {
		t.Fatal(err)
	}

	return cancellations
}

func requireScheduledDeadline(
	t *testing.T,
	s *schedulerState,
	expected time.Time,
) {
	t.Helper()

	deadline, exists := s.nextDue()

	if !exists || !deadline.Equal(expected) {
		t.Fatalf(
			"expected deadline %v, got %v",
			expected,
			deadline,
		)
	}
}
func TestSchedulerStateInitialSchedule(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()

	enabled := schedulerTestConnector(1)

	disabled := schedulerTestConnector(2)
	disabled.Connector.Config.Enabled = false

	cancellations := reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{
			enabled,
			disabled,
		},
		now,
	)

	if len(cancellations) != 0 {
		t.Fatal("initial schedule canceled execution")
	}

	requireScheduledDeadline(t, s, now)

	job := s.claimDue(now)

	if job == nil ||
		job.id != enabled.Connector.ID ||
		job.revision != enabled.Connector.Revision {
		t.Fatal("incorrect initial scheduled collection")
	}

	if s.activeCount() != 1 {
		t.Fatal("execution ownership was not established")
	}

	if s.claimDue(now) != nil {
		t.Fatal("disabled or running connector was scheduled")
	}
}

func TestSchedulerStateInterval(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	job := s.claimDue(now)

	if job == nil {
		t.Fatal("initial collection was not eligible")
	}

	finished := now.Add(5 * time.Second)

	if !s.complete(job, finished) {
		t.Fatal("matching completion was rejected")
	}

	expected := finished.Add(
		state.Connector.Config.Interval,
	)

	requireScheduledDeadline(t, s, expected)

	if s.claimDue(expected.Add(-time.Millisecond)) != nil {
		t.Fatal("connector scheduled before its deadline")
	}

	next := s.claimDue(expected)

	if next == nil || next == job {
		t.Fatal("new execution attempt was not established")
	}
}

func TestSchedulerStateMissedIntervals(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	// Simulate an appliance scheduling delay.
	delayed := now.Add(time.Hour)

	job := s.claimDue(delayed)

	if job == nil {
		t.Fatal("overdue collection was not eligible")
	}

	if s.claimDue(delayed) != nil {
		t.Fatal("missed intervals created overlapping work")
	}

	if !s.complete(job, delayed) {
		t.Fatal("collection completion was rejected")
	}

	requireScheduledDeadline(
		t,
		s,
		delayed.Add(state.Connector.Config.Interval),
	)

	if s.claimDue(delayed) != nil {
		t.Fatal("missed intervals created catch-up executions")
	}
}

func TestSchedulerStateUnchangedReconciliation(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	states := []ConnectorCredentialState{state}

	reconcileTestSchedule(t, s, states, now)

	job := s.claimDue(now)

	if job == nil {
		t.Fatal("initial collection missing")
	}

	cancellations := reconcileTestSchedule(
		t,
		s,
		states,
		now.Add(time.Second),
	)

	if len(cancellations) != 0 ||
		s.activeCount() != 1 {
		t.Fatal("unchanged configuration canceled execution")
	}

	finished := now.Add(5 * time.Second)

	if !s.complete(job, finished) {
		t.Fatal("matching completion was rejected")
	}

	expected := finished.Add(
		state.Connector.Config.Interval,
	)

	reconcileTestSchedule(
		t,
		s,
		states,
		finished.Add(time.Second),
	)

	requireScheduledDeadline(t, s, expected)
}
func TestSchedulerStateRevisionChange(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	current := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{current},
		now,
	)

	oldJob := s.claimDue(now)

	if oldJob == nil {
		t.Fatal("initial collection missing")
	}

	next := current

	next.Connector.Revision++
	next.Connector.Config.Name = "Updated Proxmox"

	changedAt := now.Add(time.Second)

	next.Connector.UpdatedAt = changedAt

	cancellations := reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{next},
		changedAt,
	)

	if len(cancellations) != 1 ||
		cancellations[0] != oldJob {
		t.Fatal("obsolete execution was not canceled")
	}

	if s.activeCount() != 1 {
		t.Fatal("cancellation prematurely released ownership")
	}

	if s.claimDue(changedAt) != nil {
		t.Fatal("new revision overlapped obsolete execution")
	}

	if _, exists := s.nextDue(); exists {
		t.Fatal("running connector exposed eligible deadline")
	}

	finished := changedAt.Add(time.Second)

	if !s.complete(oldJob, finished) {
		t.Fatal("obsolete execution could not release ownership")
	}

	requireScheduledDeadline(t, s, changedAt)

	newJob := s.claimDue(finished)

	if newJob == nil ||
		newJob.revision != next.Connector.Revision ||
		newJob == oldJob {
		t.Fatal("new revision was not scheduled")
	}

	if s.complete(oldJob, finished) {
		t.Fatal("duplicate completion was accepted")
	}

	if s.activeCount() != 1 {
		t.Fatal("obsolete completion released current ownership")
	}
}

func TestSchedulerStateDisabledExecution(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	job := s.claimDue(now)

	if job == nil {
		t.Fatal("initial collection missing")
	}

	disabled := state

	disabled.Connector.Revision++
	disabled.Connector.Config.Enabled = false
	disabled.Connector.UpdatedAt = now.Add(time.Second)

	cancellations := reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{disabled},
		disabled.Connector.UpdatedAt,
	)

	if len(cancellations) != 1 ||
		cancellations[0] != job ||
		s.activeCount() != 1 {
		t.Fatal("incorrect disabled execution ownership")
	}

	if !s.complete(job, now.Add(2*time.Second)) {
		t.Fatal("disabled execution completion rejected")
	}

	if s.activeCount() != 0 {
		t.Fatal("disabled execution ownership was retained")
	}

	if _, exists := s.nextDue(); exists {
		t.Fatal("disabled connector remained scheduled")
	}
}

func TestSchedulerStateDeletedExecution(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	job := s.claimDue(now)

	if job == nil {
		t.Fatal("initial collection missing")
	}

	cancellations := reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{},
		now.Add(time.Second),
	)

	if len(cancellations) != 1 ||
		cancellations[0] != job {
		t.Fatal("deleted connector execution was not canceled")
	}

	if s.activeCount() != 1 {
		t.Fatal("deletion prematurely released execution ownership")
	}

	if !s.complete(job, now.Add(2*time.Second)) {
		t.Fatal("deleted connector completion rejected")
	}

	if s.activeCount() != 0 ||
		len(s.entries) != 0 {
		t.Fatal("deleted connector remained scheduled")
	}
}

func TestSchedulerStateReenableDuringCancellation(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	oldJob := s.claimDue(now)

	if oldJob == nil {
		t.Fatal("initial collection missing")
	}

	disabled := state

	disabled.Connector.Revision++
	disabled.Connector.Config.Enabled = false
	disabled.Connector.UpdatedAt = now.Add(time.Second)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{disabled},
		disabled.Connector.UpdatedAt,
	)

	enabled := disabled

	enabled.Connector.Revision++
	enabled.Connector.Config.Enabled = true
	enabled.Connector.UpdatedAt = now.Add(2 * time.Second)

	cancellations := reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{enabled},
		enabled.Connector.UpdatedAt,
	)

	if len(cancellations) != 1 ||
		cancellations[0] != oldJob {
		t.Fatal("obsolete execution ownership was lost")
	}

	if s.claimDue(enabled.Connector.UpdatedAt) != nil {
		t.Fatal("reenabled connector overlapped canceled execution")
	}

	finished := now.Add(3 * time.Second)

	if !s.complete(oldJob, finished) {
		t.Fatal("obsolete completion rejected")
	}

	job := s.claimDue(finished)

	if job == nil ||
		job.revision != enabled.Connector.Revision {
		t.Fatal("latest enabled revision was not scheduled")
	}
}
func TestSchedulerStateDeterministicSelection(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()

	first := schedulerTestConnector(1)
	second := schedulerTestConnector(2)
	third := schedulerTestConnector(3)

	// Deliberately provide configurations in
	// reverse identity order.
	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{
			third,
			second,
			first,
		},
		now,
	)

	for _, expected := range []ConnectorCredentialState{
		first,
		second,
		third,
	} {
		job := s.claimDue(now)

		if job == nil ||
			job.id != expected.Connector.ID {
			t.Fatal("equal deadlines produced unstable ordering")
		}
	}

	if s.activeCount() != 3 {
		t.Fatal("incorrect active execution count")
	}

	if s.claimDue(now) != nil {
		t.Fatal("already running connector was selected")
	}
}

func TestSchedulerStateOldestDeadlineFirst(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()

	first := schedulerTestConnector(1)
	second := schedulerTestConnector(2)

	// The larger identity has an older deadline.
	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{second},
		now,
	)

	later := now.Add(10 * time.Second)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{
			first,
			second,
		},
		later,
	)

	job := s.claimDue(later)

	if job == nil ||
		job.id != second.Connector.ID {
		t.Fatal("connector identity took precedence over deadline")
	}

	next := s.claimDue(later)

	if next == nil ||
		next.id != first.Connector.ID {
		t.Fatal("remaining eligible connector was not selected")
	}
}
func TestSchedulerStateInvalidReconciliation(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	current := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{current},
		now,
	)

	invalid := schedulerTestConnector(2)
	invalid.Connector.Config.Port = 0

	changedWithoutRevision := current
	changedWithoutRevision.Connector.Config.Name =
		"Unauthorized same-revision change"

	overCapacity := make(
		[]ConnectorCredentialState,
		0,
		MaxStoredConnectors+1,
	)

	for i := 1; i <= MaxStoredConnectors+1; i++ {
		overCapacity = append(
			overCapacity,
			schedulerTestConnector(i),
		)
	}

	tests := []struct {
		name   string
		states []ConnectorCredentialState
	}{
		{
			name: "invalid configuration",
			states: []ConnectorCredentialState{
				schedulerTestConnector(3),
				invalid,
			},
		},
		{
			name: "duplicate identity",
			states: []ConnectorCredentialState{
				current,
				current,
			},
		},
		{
			name: "same revision changed",
			states: []ConnectorCredentialState{
				changedWithoutRevision,
			},
		},
		{
			name:   "capacity exceeded",
			states: overCapacity,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.reconcile(
				tt.states,
				now.Add(time.Second),
			)

			if !errors.Is(err, ErrInvalidScheduleState) {
				t.Fatal("invalid configuration inventory accepted")
			}

			if len(s.entries) != 1 ||
				s.entries[current.Connector.ID] == nil {
				t.Fatal("invalid reconciliation changed scheduling state")
			}

			requireScheduledDeadline(t, s, now)
		})
	}
}

func TestSchedulerStateRevisionRegression(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()

	current := schedulerTestConnector(1)
	current.Connector.Revision = 5

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{current},
		now,
	)

	previous := current
	previous.Connector.Revision = 4

	_, err := s.reconcile(
		[]ConnectorCredentialState{previous},
		now.Add(time.Second),
	)

	if !errors.Is(err, ErrInvalidScheduleState) {
		t.Fatal("configuration revision regression accepted")
	}

	job := s.claimDue(now)

	if job == nil || job.revision != 5 {
		t.Fatal("revision regression changed desired execution")
	}
}

func TestSchedulerStateCompletionOwnership(t *testing.T) {
	s := newSchedulerState()

	now := schedulerTestTime()
	state := schedulerTestConnector(1)

	reconcileTestSchedule(
		t,
		s,
		[]ConnectorCredentialState{state},
		now,
	)

	first := s.claimDue(now)

	if first == nil {
		t.Fatal("initial execution missing")
	}

	if s.complete(nil, now) {
		t.Fatal("nil completion accepted")
	}

	// A copied attempt must not be treated as
	// the original execution ownership handle.
	copied := *first

	if s.complete(&copied, now) {
		t.Fatal("copied execution handle released ownership")
	}

	if s.activeCount() != 1 {
		t.Fatal("invalid completion changed ownership")
	}

	if !s.complete(first, now) {
		t.Fatal("matching completion rejected")
	}

	nextDue := now.Add(
		state.Connector.Config.Interval,
	)

	second := s.claimDue(nextDue)

	if second == nil || second == first {
		t.Fatal("new attempt was not established")
	}

	if s.complete(first, nextDue) {
		t.Fatal("previous attempt completed current execution")
	}

	if s.activeCount() != 1 {
		t.Fatal("current execution ownership was released")
	}

	if !s.complete(second, nextDue) {
		t.Fatal("current execution completion rejected")
	}
}
