package httpserver

import (
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/session"
)

var (
	ErrAdministratorRepositoryRequired = errors.New(
		"administrator repository is required",
	)

	ErrSessionRepositoryRequired = errors.New(
		"administrator session repository is required",
	)
)

// NewAuthenticatedManagementServer constructs
// the appliance management server using the
// complete authenticated management router.
//
// Authentication endpoints and protected API
// routes share one persistent session repository.
//
// The caller must also use that repository for
// startup invalidation and session maintenance.
//
// The caller is responsible for configuring TLS,
// attaching embedded console assets, and starting
// the loopback-only management listener.
func NewAuthenticatedManagementServer(
	addr string,
	version string,
	check ReadinessCheck,
	deviceRepository DeviceReader,
	performanceRepository PerformanceReader,
	inventoryRepository InventoryReader,
	administrators *admin.Repository,
	sessions *session.Repository,
) (*http.Server, error) {
	if administrators == nil {
		return nil, ErrAdministratorRepositoryRequired
	}

	if sessions == nil {
		return nil, ErrSessionRepositoryRequired
	}

	handler := NewAuthenticatedManagementHandlerWithAuth(
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
	)

	return newManagementServer(
		addr,
		handler,
	), nil
}
