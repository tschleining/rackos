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
// constructs an authenticated management server with
// optional enrollment management routes.
//
// Retained for existing callers and regression tests.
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
	return NewAuthenticatedManagementServerWithMonitoring(
		addr,
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
		enrollmentRepository,
		nil,
	)
}

// NewAuthenticatedManagementServerWithMonitoring
// constructs the complete authenticated management
// server with optional enrollment and native
// monitoring management routes.
//
// Authentication and protected management routes
// share the same persistent session repository.
//
// The caller configures TLS, attaches console assets,
// and starts the loopback-only management listener.
func NewAuthenticatedManagementServerWithMonitoring(
	addr string,
	version string,
	check ReadinessCheck,
	deviceRepository DeviceReader,
	performanceRepository PerformanceReader,
	inventoryRepository InventoryReader,
	administrators *admin.Repository,
	sessions *session.Repository,
	enrollmentRepository EnrollmentReader,
	monitoringRepository MonitoringReader,
) (*http.Server, error) {
	return NewAuthenticatedManagementServerWithConnectors(
		addr,
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
		enrollmentRepository,
		monitoringRepository,
		nil,
		nil,
	)
}

// NewAuthenticatedManagementServerWithConnectors
// constructs the authenticated appliance management
// server with optional connector management routes.
func NewAuthenticatedManagementServerWithConnectors(
	addr string,
	version string,
	check ReadinessCheck,
	deviceRepository DeviceReader,
	performanceRepository PerformanceReader,
	inventoryRepository InventoryReader,
	administrators *admin.Repository,
	sessions *session.Repository,
	enrollmentRepository EnrollmentReader,
	monitoringRepository MonitoringReader,
	connectorReader ConnectorReader,
	connectorWriter ConnectorWriter,
	discoveryServices ...DiscoveryService,
) (*http.Server, error) {
	if administrators == nil {
		return nil, ErrAdministratorRepositoryRequired
	}

	if sessions == nil {
		return nil, ErrSessionRepositoryRequired
	}

	if connectorReader == nil &&
		connectorWriter != nil {
		return nil, errors.New(
			"connector reader is required when connector mutations are enabled",
		)
	}

	if len(discoveryServices) > 1 {
		return nil, errors.New(
			"only one discovery service is supported",
		)
	}
	handler := NewAuthenticatedManagementHandlerWithConnectors(
		version,
		check,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administrators,
		sessions,
		enrollmentRepository,
		monitoringRepository,
		connectorReader,
		connectorWriter,
		discoveryServices...,
	)

	return newManagementServer(
		addr,
		handler,
	), nil
}
