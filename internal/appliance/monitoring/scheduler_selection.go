package monitoring

import (
	"errors"
	"time"
)

var (
	ErrInvalidSchedulerTime = errors.New(
		"invalid monitoring scheduler time",
	)

	ErrSchedulerTokenExhausted = errors.New(
		"monitoring scheduler execution tokens exhausted",
	)
)

// earliestScheduled returns the earliest eligible
// configuration that does not already have an
// outstanding execution.
//
// It considers both current and future due times.
// No execution is reserved by this operation.
func (s *schedulerState) earliestScheduled() (
	scheduledCheck,
	bool,
) {
	if !s.ready ||
		len(s.active) >= MaxConcurrentExecutions {
		return scheduledCheck{}, false
	}

	var earliest scheduledCheck
	found := false

	for id, entry := range s.entries {
		if !entry.check.Config.Enabled ||
			entry.nextDue.IsZero() {
			continue
		}

		if _, running := s.active[id]; running {
			continue
		}

		if !found ||
			entry.nextDue.Before(earliest.nextDue) ||
			(entry.nextDue.Equal(earliest.nextDue) &&
				id < earliest.check.ID) {
			earliest = entry
			found = true
		}
	}

	return earliest, found
}

// nextDueTime returns the next dispatch eligibility
// time when execution capacity is available.
//
// A zero time indicates that no dispatch timer
// is currently required.
func (s *schedulerState) nextDueTime() time.Time {
	entry, found := s.earliestScheduled()

	if !found {
		return time.Time{}
	}

	return entry.nextDue
}

// reserveDue reserves one execution slot for the
// oldest currently due check.
//
// The next execution interval is measured from
// the actual dispatch reservation time.
//
// Reserving a slot does not independently start
// a goroutine or perform network operations.
func (s *schedulerState) reserveDue(
	now time.Time,
) (schedulerExecution, bool, error) {
	if now.IsZero() {
		return schedulerExecution{},
			false,
			ErrInvalidSchedulerTime
	}

	entry, found := s.earliestScheduled()

	if !found || now.Before(entry.nextDue) {
		return schedulerExecution{}, false, nil
	}

	// Never wrap execution identities or permit
	// an old completion to identify a new worker.
	if s.lastExecutionToken == ^uint64(0) {
		return schedulerExecution{},
			false,
			ErrSchedulerTokenExhausted
	}

	s.lastExecutionToken++

	running := schedulerExecution{
		check: entry.check,
		token: s.lastExecutionToken,
	}

	id := entry.check.ID

	s.active[id] = running

	// Anchor the next interval to this dispatch,
	// not an accumulated series of missed deadlines.
	entry.nextDue = now.Add(
		entry.check.Config.Interval,
	)

	s.entries[id] = entry

	return running, true, nil
}

// completeExecution releases a slot only when the
// completion identifies its exact reservation.
//
// Cancellation alone must never release capacity.
//
// A completion from an obsolete configuration must
// not alter the current configuration's schedule.
func (s *schedulerState) completeExecution(
	id string,
	token uint64,
	now time.Time,
) bool {
	if token == 0 || now.IsZero() {
		return false
	}

	running, exists := s.active[id]

	if !exists || running.token != token {
		return false
	}

	delete(s.active, id)

	entry, configured := s.entries[id]

	if !configured ||
		!entry.check.Config.Enabled ||
		entry.check.Revision != running.check.Revision {
		return true
	}

	// If the execution outlived its next interval,
	// skip the missed interval rather than dispatch
	// another execution immediately.
	if !entry.nextDue.After(now) {
		entry.nextDue = now.Add(
			entry.check.Config.Interval,
		)

		s.entries[id] = entry
	}

	return true
}
