package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/tschleining/rackos/internal/appliance/admin"
)

var (
	ErrAdministratorNotInitialized = errors.New(
		"administrator setup required; run rackosctl admin init --username admin --confirm-offline",
	)

	ErrAdministratorInactive = errors.New(
		"administrator account is inactive",
	)
)

// requireAdministrator verifies that the appliance
// has an active administrator before starting
// network-facing services.
//
// This operation never creates an administrator,
// modifies credentials, or changes account state.
func requireAdministrator(
	ctx context.Context,
	repository *admin.Repository,
) error {
	account, err := repository.Current(ctx)

	if errors.Is(err, admin.ErrNotFound) {
		return ErrAdministratorNotInitialized
	}

	if err != nil {
		return fmt.Errorf(
			"inspect administrator account: %w",
			err,
		)
	}

	if !account.IsActive() ||
		account.Role != admin.RoleAdministrator {
		return ErrAdministratorInactive
	}

	return nil
}
