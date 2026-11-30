package monitoring

import (
	"errors"
	"sort"
	"time"
)

const SchedulerReconcileInterval = time.Second

var ErrInvalidSchedulerSnapshot = errors.New(
	"invalid monitoring scheduler configuration snapshot",
)

// scheduledCheck contains the latest configuration
// and its next execution eligibility time.
type scheduledCheck struct {
	check   Check
	nextDue time.Time
}

// schedulerExecution tracks an outstanding execution
// independently of its current configuration.
//
// Requesting cancellation does not release its slot.
type schedulerExecution struct {
	check           Check
	token           uint64
	cancelRequested bool
}

// schedulerState contains the scheduler's internal
// configuration and execution bookkeeping.
//
// All state transitions must be owned by a single
// scheduler event loop.
//
// This structure does not perform network operations,
// database operations, or context cancellation.
type schedulerState struct {
	ready   bool
	entries map[string]scheduledCheck
	active  map[string]schedulerExecution

	lastExecutionToken uint64
}

func newSchedulerState() *schedulerState {
	return &schedulerState{
		entries: make(map[string]scheduledCheck),
		active:  make(map[string]schedulerExecution),
	}
}

// reconcile applies a complete configuration snapshot.
//
// New or revised enabled checks become immediately
// eligible. Unchanged checks preserve their existing
// scheduling deadlines.
//
// The returned identities identify executions that
// require cancellation by the scheduler event loop.
//
// Invalid snapshots suspend scheduling without
// partially applying configuration changes.
func (s *schedulerState) reconcile(
	checks []Check,
	now time.Time,
) ([]string, error) {
	if now.IsZero() || len(checks) > MaxChecks {
		return s.suspend(), ErrInvalidSchedulerSnapshot
	}

	next := make(
		map[string]scheduledCheck,
		len(checks),
	)

	for _, check := range checks {
		if !validSchedulerCheck(check) {
			return s.suspend(), ErrInvalidSchedulerSnapshot
		}

		if _, duplicate := next[check.ID]; duplicate {
			return s.suspend(), ErrInvalidSchedulerSnapshot
		}

		entry := scheduledCheck{
			check: check,
		}

		if check.Config.Enabled {
			entry.nextDue = now
		}

		if previous, exists := s.entries[check.ID]; exists {
			if !validSchedulerTransition(
				previous.check,
				check,
			) {
				return s.suspend(), ErrInvalidSchedulerSnapshot
			}

			if check.Revision == previous.check.Revision {
				entry.nextDue = previous.nextDue
			}
		}

		// An execution may outlive removal of its
		// configuration. Its identity and revision
		// must still remain consistent.
		if running, exists := s.active[check.ID]; exists {
			if !validSchedulerTransition(
				running.check,
				check,
			) {
				return s.suspend(), ErrInvalidSchedulerSnapshot
			}
		}

		next[check.ID] = entry
	}

	// Only replace configuration state after the
	// entire snapshot has been validated.
	s.entries = next
	s.ready = true

	return s.requestCancellation(
		func(running schedulerExecution) bool {
			entry, exists := s.entries[running.check.ID]

			return !exists ||
				!entry.check.Config.Enabled ||
				entry.check.Revision != running.check.Revision
		},
	), nil
}

// suspend prevents new dispatch and requests
// cancellation of every outstanding execution.
//
// Existing configuration and active execution
// records remain available for reconciliation.
func (s *schedulerState) suspend() []string {
	s.ready = false

	return s.requestCancellation(
		func(schedulerExecution) bool {
			return true
		},
	)
}

// requestCancellation records cancellation decisions
// without releasing execution capacity.
//
// Cancellation requests are idempotent until the
// corresponding execution has finished.
func (s *schedulerState) requestCancellation(
	shouldCancel func(schedulerExecution) bool,
) []string {
	requested := make([]string, 0)

	for id, running := range s.active {
		if running.cancelRequested ||
			!shouldCancel(running) {
			continue
		}

		running.cancelRequested = true
		s.active[id] = running

		requested = append(requested, id)
	}

	// Deterministic ordering simplifies testing
	// and lifecycle reconciliation.
	sort.Strings(requested)

	return requested
}

func validSchedulerCheck(check Check) bool {
	return ValidCheckID(check.ID) &&
		check.Revision >= 1 &&
		check.Config.Validate() == nil &&
		validResultTime(check.CreatedAt) &&
		validResultTime(check.UpdatedAt) &&
		!check.UpdatedAt.Before(check.CreatedAt)
}

// validSchedulerTransition verifies configuration
// consistency across scheduler snapshots.
//
// A configuration change requires a newer revision.
// Identity and creation time cannot change.
func validSchedulerTransition(
	previous Check,
	current Check,
) bool {
	if previous.ID != current.ID ||
		!previous.CreatedAt.Equal(current.CreatedAt) ||
		current.Revision < previous.Revision ||
		current.UpdatedAt.Before(previous.UpdatedAt) {
		return false
	}

	if current.Revision == previous.Revision {
		return previous.Config == current.Config &&
			previous.UpdatedAt.Equal(current.UpdatedAt)
	}

	return true
}
