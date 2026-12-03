package connectors

import (
	"errors"
	"sort"
	"time"
)

var ErrInvalidScheduleState = errors.New(
	"invalid connector scheduling state",
)

// scheduleEntry represents the desired execution
// state of an enabled connector.
type scheduleEntry struct {
	state ConnectorCredentialState
	dueAt time.Time
}

// scheduledCollection represents one claimed
// execution attempt.
//
// Pointer identity distinguishes individual
// execution attempts, even within one revision.
type scheduledCollection struct {
	id       string
	revision int64
	entry    *scheduleEntry
}

// schedulerState tracks desired connector schedules
// independently of active execution ownership.
//
// All access must be serialized by the scheduler
// control loop. This type is not concurrency safe.
type schedulerState struct {
	entries map[string]*scheduleEntry
	running map[string]*scheduledCollection
}

func newSchedulerState() *schedulerState {
	return &schedulerState{
		entries: make(map[string]*scheduleEntry),
		running: make(map[string]*scheduledCollection),
	}
}

// reconcile replaces desired scheduling state with
// a validated authoritative configuration inventory.
//
// Existing deadlines are preserved for unchanged
// configuration revisions.
//
// Returned jobs require cancellation, but retain
// execution ownership until completion.
func (s *schedulerState) reconcile(
	states []ConnectorCredentialState,
	now time.Time,
) ([]*scheduledCollection, error) {
	if len(states) > MaxStoredConnectors {
		return nil, ErrInvalidScheduleState
	}

	seen := make(
		map[string]struct{},
		len(states),
	)

	next := make(
		map[string]*scheduleEntry,
		len(states),
	)

	for _, state := range states {
		if err := state.Validate(); err != nil {
			return nil, ErrInvalidScheduleState
		}

		connector := state.Connector
		id := connector.ID

		if _, exists := seen[id]; exists {
			return nil, ErrInvalidScheduleState
		}

		seen[id] = struct{}{}

		previous := s.entries[id]

		if previous != nil {
			previousRevision :=
				previous.state.Connector.Revision

			if connector.Revision < previousRevision {
				return nil, ErrInvalidScheduleState
			}

			if connector.Revision == previousRevision &&
				state != previous.state {
				return nil, ErrInvalidScheduleState
			}
		}

		if !connector.Config.Enabled {
			continue
		}

		if previous != nil &&
			previous.state.Connector.Revision ==
				connector.Revision {
			// Preserve both the existing deadline
			// and scheduling entry identity.
			next[id] = previous

			continue
		}

		// Newly enabled connectors and changed
		// revisions become immediately eligible.
		next[id] = &scheduleEntry{
			state: state,
			dueAt: now,
		}
	}

	cancellations := make(
		[]*scheduledCollection,
		0,
	)

	for id, job := range s.running {
		if next[id] != job.entry {
			cancellations = append(
				cancellations,
				job,
			)
		}
	}

	// Deterministic cancellation ordering.
	sort.Slice(
		cancellations,
		func(i, j int) bool {
			return cancellations[i].id <
				cancellations[j].id
		},
	)

	// Publish desired scheduling state only after
	// validating the complete configuration inventory.
	s.entries = next

	return cancellations, nil
}

// nextEligible returns the earliest scheduled
// connector without active execution ownership.
func (s *schedulerState) nextEligible() (
	string,
	*scheduleEntry,
) {
	var selectedID string
	var selected *scheduleEntry

	for id, entry := range s.entries {
		if _, running := s.running[id]; running {
			continue
		}

		if selected == nil ||
			entry.dueAt.Before(selected.dueAt) ||
			(entry.dueAt.Equal(selected.dueAt) &&
				id < selectedID) {
			selectedID = id
			selected = entry
		}
	}

	return selectedID, selected
}

// nextDue returns the earliest eligible deadline.
//
// Connectors with active execution ownership are
// excluded, even if their next revision is due.
func (s *schedulerState) nextDue() (
	time.Time,
	bool,
) {
	_, entry := s.nextEligible()

	if entry == nil {
		return time.Time{}, false
	}

	return entry.dueAt, true
}

// claimDue claims one eligible scheduled collection.
//
// The scheduler must enforce appliance-wide worker
// capacity before calling this method.
func (s *schedulerState) claimDue(
	now time.Time,
) *scheduledCollection {
	id, entry := s.nextEligible()

	if entry == nil || now.Before(entry.dueAt) {
		return nil
	}

	job := &scheduledCollection{
		id:       id,
		revision: entry.state.Connector.Revision,
		entry:    entry,
	}

	s.running[id] = job

	return job
}

// complete releases execution ownership for the
// matching collection attempt.
//
// Obsolete or duplicate completion notifications
// cannot release ownership belonging to another
// collection attempt.
func (s *schedulerState) complete(
	job *scheduledCollection,
	finishedAt time.Time,
) bool {
	if job == nil {
		return false
	}

	active := s.running[job.id]

	if active != job {
		return false
	}

	delete(s.running, job.id)

	entry := s.entries[job.id]

	if entry == nil {
		// Connector was disabled or deleted.
		return true
	}

	if entry != job.entry {
		// A newer configuration is waiting.
		// Preserve its independently assigned deadline.
		return true
	}

	// Fixed-delay scheduling avoids accumulated
	// work following missed collection intervals.
	entry.dueAt = finishedAt.Add(
		entry.state.Connector.Config.Interval,
	)

	return true
}

func (s *schedulerState) activeCount() int {
	return len(s.running)
}
