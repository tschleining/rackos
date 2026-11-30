package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const EnrollmentLockFilename = ".enrollment.lock"

var (
	ErrEnrollmentBusy = errors.New(
		"another agent enrollment operation is active",
	)

	ErrPendingStateMismatch = errors.New(
		"pending enrollment state does not match",
	)

	ErrCompletedStateConflict = errors.New(
		"existing completed agent identity conflicts with enrollment",
	)
)

// FinalizePending publishes completed agent state and
// removes its corresponding pending enrollment state.
//
// The caller must hold the exclusive enrollment lock
// and must have validated the appliance's completion
// response before invoking this operation.
//
// Existing completed identities are never overwritten.
func FinalizePending(
	dir string,
	expected PendingState,
	completed State,
) error {
	if err := expected.Validate(); err != nil {
		return err
	}

	if err := completed.Validate(); err != nil {
		return err
	}

	// Ensure the completed state belongs to the
	// original pending enrollment.
	if completed.ApplianceAddress !=
		expected.ApplianceAddress ||
		completed.CAPEM != expected.CAPEM ||
		completed.AgentToken != expected.AgentToken {
		return ErrPendingStateMismatch
	}

	current, err := LoadPending(dir)

	if err != nil {
		return fmt.Errorf(
			"verify pending enrollment: %w", err,
		)
	}

	if current != expected {
		return ErrPendingStateMismatch
	}

	// A persisted binding must agree with the
	// appliance identity being finalized.
	binding, bindingErr := LoadEnrollmentBinding(
		dir,
		expected.RequestID,
	)

	hasBinding := bindingErr == nil

	switch {
	case hasBinding:
		if binding.InstallationID != completed.InstallationID {
			return ErrEnrollmentBindingConflict
		}

	case errors.Is(bindingErr, os.ErrNotExist):
		// Compatibility with enrollments created
		// before identity binding was introduced.

	default:
		return bindingErr
	}

	// Save already provides atomic publication
	// without replacing an existing agent identity.
	err = Save(dir, completed)

	if err != nil &&
		!errors.Is(err, ErrAlreadyEnrolled) {
		return fmt.Errorf(
			"publish completed agent state: %w", err,
		)
	}

	// A completed state file may already exist if
	// enrollment was interrupted during publication.
	published, err := Load(dir)

	if err != nil {
		return fmt.Errorf(
			"verify completed agent state: %w", err,
		)
	}

	if published != completed {
		return ErrCompletedStateConflict
	}

	// Synchronize publication before deleting the
	// pending enrollment recovery information.
	if err := syncEnrollmentDirectory(dir); err != nil {
		return fmt.Errorf(
			"synchronize completed agent state: %w", err,
		)
	}

	// Verify the original pending state again before
	// removing its credentials.
	current, err = LoadPending(dir)

	if err != nil {
		return fmt.Errorf(
			"verify pending state before removal: %w",
			err,
		)
	}

	if current != expected {
		return ErrPendingStateMismatch
	}

	err = os.Remove(
		filepath.Join(dir, PendingFilename),
	)

	if err != nil {
		return fmt.Errorf(
			"remove completed pending enrollment: %w",
			err,
		)
	}

	if err := syncEnrollmentDirectory(dir); err != nil {
		return fmt.Errorf(
			"synchronize pending enrollment removal: %w",
			err,
		)
	}

	// Remove the binding only after completed state
	// is durable and pending removal is synchronized.
	//
	// An interruption before this point must not
	// discard identity verification during recovery.
	if hasBinding {
		err := os.Remove(
			filepath.Join(
				dir,
				EnrollmentBindingFilename,
			),
		)

		if err != nil {
			return fmt.Errorf(
				"remove completed enrollment binding: %w",
				err,
			)
		}

		if err := syncEnrollmentDirectory(dir); err != nil {
			return fmt.Errorf(
				"synchronize enrollment binding removal: %w",
				err,
			)
		}
	}

	return nil
}

func syncEnrollmentDirectory(dir string) error {
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()

	return directory.Sync()
}
