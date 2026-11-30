package state

import (
	"fmt"
	"os"
	"path/filepath"
)

// DiscardPending removes the recovery information
// associated with a terminal enrollment.
//
// The caller must hold the exclusive enrollment lock
// and must have authenticated a rejected or expired
// enrollment response matching the supplied binding.
//
// This operation must never remove completed state.
func DiscardPending(
	dir string,
	expected PendingState,
	binding EnrollmentBinding,
) error {
	if err := expected.Validate(); err != nil {
		return err
	}

	if err := binding.Validate(); err != nil {
		return err
	}

	if binding.RequestID != expected.RequestID {
		return ErrEnrollmentBindingConflict
	}

	// Prepare rejects any existing agent.json,
	// including corrupt files and symbolic links.
	if err := Prepare(dir); err != nil {
		return err
	}

	current, err := LoadPending(dir)
	if err != nil {
		return err
	}

	if current != expected {
		return ErrPendingStateMismatch
	}

	stored, err := LoadEnrollmentBinding(
		dir,
		expected.RequestID,
	)
	if err != nil {
		return err
	}

	if stored != binding {
		return ErrEnrollmentBindingConflict
	}

	// Remove credentials before removing the
	// appliance identity binding.
	if err := os.Remove(
		filepath.Join(dir, PendingFilename),
	); err != nil {
		return fmt.Errorf(
			"remove terminal pending enrollment: %w",
			err,
		)
	}

	if err := syncEnrollmentDirectory(dir); err != nil {
		return fmt.Errorf(
			"synchronize pending enrollment removal: %w",
			err,
		)
	}

	if err := os.Remove(
		filepath.Join(
			dir,
			EnrollmentBindingFilename,
		),
	); err != nil {
		return fmt.Errorf(
			"remove terminal enrollment binding: %w",
			err,
		)
	}

	if err := syncEnrollmentDirectory(dir); err != nil {
		return fmt.Errorf(
			"synchronize enrollment binding removal: %w",
			err,
		)
	}

	return nil
}
