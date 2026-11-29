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

// NewAuthenticatedManagementServer constructs an
// authenticated management server without enrollment
// management routes.
//
// Retained for existing callers and regression tests.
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
	return NewAuthenticatedManagementServerWithEnrollment(
		addr,
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
		nil,
	)
}

// NewAuthenticatedManagementServerWithEnrollment
// constructs the complete authenticated management
// server with optional enrollment management routes.
//
// Authentication and protected management routes
// share the same persistent session repository.
//
// The caller configures TLS, attaches console assets,
// and starts the loopback-only management listener.
func NewAuthenticatedManagementServerWithEnrollment(
	addr string,
	version string,
	check ReadinessCheck,
	deviceRepository DeviceReader,
	performanceRepository PerformanceReader,
	inventoryRepository InventoryReader,
	administrators *admin.Repository,
	sessions *session.Repository,
	enrollmentRepository EnrollmentReader,
) (*http.Server, error) {
	if administrators == nil {
		return nil, ErrAdministratorRepositoryRequired
	}

	if sessions == nil {
		return nil, ErrSessionRepositoryRequired
	}

	handler := NewAuthenticatedManagementHandlerWithEnrollment(
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
		enrollmentRepository,
	)

	return newManagementServer(
		addr,
		handler,
	), nil
}
