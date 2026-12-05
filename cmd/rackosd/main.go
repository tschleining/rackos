package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/agentservice"
	"github.com/tschleining/rackos/internal/appliance/config"
	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/connectors/proxmox"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/discovery"
	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/grpcserver"
	"github.com/tschleining/rackos/internal/appliance/httpserver"
	"github.com/tschleining/rackos/internal/appliance/identity"
	"github.com/tschleining/rackos/internal/appliance/inventory"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/performance"
	"github.com/tschleining/rackos/internal/appliance/pki"
	"github.com/tschleining/rackos/internal/appliance/retention"
	"github.com/tschleining/rackos/internal/appliance/session"

	"google.golang.org/grpc"
)

const version = "0.1.0-dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewTextHandler(
		os.Stdout,
		&slog.HandlerOptions{
			Level: cfg.LogLevel,
		},
	))

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)

	err = run(ctx, cfg, logger)
	stop()

	if err != nil {
		logger.Error("RackOS appliance failed", "error", err)
		os.Exit(1)
	}
}

func run(
	ctx context.Context,
	cfg config.Config,
	logger *slog.Logger,
) (runErr error) {
	if err := cfg.ValidateManagement(); err != nil {
		return fmt.Errorf(
			"validate management configuration: %w",
			err,
		)
	}

	if err := cfg.PerformanceRetention.Validate(); err != nil {
		return fmt.Errorf(
			"validate performance retention configuration: %w",
			err,
		)
	}

	monitoringPolicy, err := cfg.MonitoringDestinationPolicy()
	if err != nil {
		return fmt.Errorf(
			"validate monitoring configuration: %w",
			err,
		)
	}

	connectorPolicy, err := cfg.ConnectorDestinationPolicy()
	if err != nil {
		return fmt.Errorf(
			"validate connector configuration: %w",
			err,
		)
	}

	discoveryNetworks, err := cfg.DiscoveryNetworks()
	if err != nil {
		return fmt.Errorf(
			"validate discovery configuration: %w",
			err,
		)
	}

	discoveryEngine, err := discovery.NewEngine(
		discoveryNetworks,
	)

	if err != nil {
		return fmt.Errorf(
			"initialize discovery engine: %w",
			err,
		)
	}

	logger.Info("Starting RackOS appliance",
		"version", version,
	)

	logger.Debug("Configuration loaded",
		"http_addr", cfg.HTTPAddr,
		"grpc_addr", cfg.GRPCAddr,
		"data_dir", cfg.DataDir,
		"log_level", cfg.LogLevel.String(),
		"performance_retention_enabled",
		cfg.PerformanceRetention.Enabled(),
		"performance_retention",
		cfg.PerformanceRetention.RetentionDuration.String(),
		"performance_cleanup_interval",
		cfg.PerformanceRetention.CleanupInterval.String(),
		"performance_cleanup_batch_size",
		cfg.PerformanceRetention.BatchSize,
	)

	logger.Info("Initializing database",
		"data_dir", cfg.DataDir,
	)

	db, err := database.Open(ctx, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("initialize database: %w", err)
	}

	defer func() {
		if err := db.Close(); err != nil {
			logger.Error("Failed to close database",
				"error", err,
			)
			return
		}

		logger.Info("Database closed")
	}()

	logger.Info("Database initialized")

	administratorRepository := admin.NewRepository(db)

	if err := requireAdministrator(
		ctx,
		administratorRepository,
	); err != nil {
		if errors.Is(
			err,
			ErrAdministratorNotInitialized,
		) {
			logger.Warn(
				"Administrator setup required",
				"data_dir", cfg.DataDir,
				"instructions",
				"Initialize the administrator with rackosctl before restarting the appliance",
			)
		}

		return fmt.Errorf(
			"validate administrator setup: %w",
			err,
		)
	}

	logger.Info("Administrator account initialized")

	// Require reauthentication after daemon startup.
	// Do not accept management requests until persisted
	// sessions have been invalidated successfully.
	sessionRepository := session.NewRepository(db)

	invalidatedSessions, err :=
		sessionRepository.InvalidateOnStartup(ctx)
	if err != nil {
		return fmt.Errorf(
			"initialize administrator sessions: %w",
			err,
		)
	}

	logger.Info(
		"Administrator session management initialized",
		"invalidated_sessions", invalidatedSessions,
		"maximum_active_sessions", session.MaxActiveSessions,
		"idle_timeout", session.IdleTimeout.String(),
		"absolute_lifetime", session.AbsoluteLifetime.String(),
		"cleanup_interval", session.CleanupInterval.String(),
	)

	installationID, err := identity.LoadOrCreate(ctx, db)
	if err != nil {
		return fmt.Errorf("initialize appliance identity: %w", err)
	}

	logger.Info("Appliance identity initialized",
		"installation_id", installationID,
	)

	logger.Info("Initializing appliance PKI")

	bindIP, err := grpcserver.BindIP(cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf(
			"validate gRPC address: %w", err,
		)
	}

	tlsNames := []string{bindIP.String()}

	if value, ok := os.LookupEnv(
		"RACKOS_GRPC_TLS_NAMES",
	); ok {
		tlsNames = append(
			tlsNames,
			strings.Split(value, ",")...,
		)
	}

	tlsConfig, err := pki.LoadOrCreate(
		cfg.DataDir,
		installationID,
		tlsNames...,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize appliance PKI: %w", err,
		)
	}

	logger.Info("Appliance PKI initialized",
		"minimum_tls_version", "1.3",
		"automatic_certificate_renewal", true,
	)

	logger.Info(
		"gRPC certificate identities configured",
		"names", tlsNames,
	)

	if !bindIP.IsLoopback() {
		logger.Warn(
			"Remote agent connections enabled",
			"address", cfg.GRPCAddr,
		)
	}

	deviceRepository := devices.NewRepository(db)

	performanceRepository := performance.NewRepository(db)

	inventoryRepository := inventory.NewRepository(db)

	monitoringRepository := monitoring.NewRepository(db)

	monitoringAdministrativeRepository :=
		monitoring.NewAdministrativeRepository(
			monitoringRepository,
			sessionRepository,
		)

	monitoringService, err := monitoring.NewService(
		monitoringRepository,
		monitoringPolicy,
		logger,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize monitoring service: %w",
			err,
		)
	}

	logger.Info(
		"Appliance monitoring service initialized",
		"maximum_concurrent_executions",
		monitoring.MaxConcurrentExecutions,
		"reconcile_interval",
		monitoring.SchedulerReconcileInterval.String(),
		"destination_networks_configured",
		cfg.MonitoringAllowedNetworks != "",
	)

	connectorRepository := connectors.NewRepository(db)

	connectorAdministrativeRepository :=
		connectors.NewAdministrativeRepository(
			connectorRepository,
			sessionRepository,
		)

	connectorKeyRepository :=
		connectors.NewCredentialKeyRepository(db)

	proxmoxCollector := proxmox.NewPersistentCollector(
		connectorPolicy,
		connectorKeyRepository,
	)

	connectorRunner := connectors.NewCollectionRunner(
		connectorRepository,
		proxmoxCollector,
	)

	connectorScheduler := connectors.NewScheduler(
		connectorRepository,
		connectorRunner,
		logger,
	)

	logger.Info(
		"Appliance connector service initialized",
		"maximum_concurrent_executions",
		connectors.DefaultCollectionWorkers,
		"reconcile_interval",
		connectors.DefaultReconciliationInterval.String(),
		"destination_networks_configured",
		cfg.ConnectorAllowedNetworks != "",
	)

	discoveryRepository := discovery.NewRepository(db)

	discoveryService, err := discovery.NewService(
		ctx,
		discoveryRepository,
		discoveryEngine,
	)

	if err != nil {
		return fmt.Errorf(
			"initialize discovery service: %w",
			err,
		)
	}

	// Join outstanding discovery work before the
	// deferred database closure.
	defer func() {
		if err := discoveryService.Shutdown(
			context.Background(),
		); err != nil {
			runErr = errors.Join(
				runErr,
				fmt.Errorf(
					"discovery shutdown failed: %w",
					err,
				),
			)
		}
	}()

	discoveryAdministrativeService :=
		discovery.NewAdministrativeService(
			discoveryService,
			sessionRepository,
		)

	logger.Info(
		"Appliance discovery service initialized",
		"destination_networks_configured",
		len(discoveryNetworks) != 0,
		"maximum_concurrent_hosts",
		discovery.MaxConcurrentHosts,
	)

	enrollmentRepository := enrollment.NewAdministrativeRepository(
		db,
		sessionRepository,
	)

	retentionWorker, err := retention.NewWorker(
		cfg.PerformanceRetention,
		performanceRepository,
		logger,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize performance retention worker: %w",
			err,
		)
	}

	httpServer, err := httpserver.NewAuthenticatedManagementServerWithConnectors(
		cfg.HTTPAddr,
		version,
		db.PingContext,
		deviceRepository,
		performanceRepository,
		inventoryRepository,
		administratorRepository,
		sessionRepository,
		enrollmentRepository,
		monitoringAdministrativeRepository,
		connectorRepository,
		connectorAdministrativeRepository,
		discoveryAdministrativeService,
	)

	if err != nil {
		return fmt.Errorf(
			"initialize authenticated management server: %w",
			err,
		)
	}

	logger.Info(
		"Administrator authentication enforced",
		"session_required", true,
	)

	consoleEnabled, err :=
		httpserver.EnableWebConsole(httpServer)
	if err != nil {
		return fmt.Errorf(
			"initialize web console: %w",
			err,
		)
	}

	logger.Info(
		"Web console configuration",
		"embedded", consoleEnabled,
	)

	managementTLSConfig, err :=
		pki.LoadOrCreateManagement(
			cfg.DataDir,
			installationID,
			cfg.HTTPAddr,
		)
	if err != nil {
		return fmt.Errorf(
			"initialize management TLS: %w",
			err,
		)
	}

	httpServer.TLSConfig = managementTLSConfig

	logger.Info(
		"Management TLS initialized",
		"minimum_tls_version", "1.3",
		"ca_certificate",
		pki.ManagementCAPath(cfg.DataDir),
	)

	logger.Info("Device management API initialized")

	logger.Info("Performance management API initialized")

	logger.Info("Inventory management API initialized")

	logger.Info("Enrollment management API initialized")

	logger.Info("Monitoring management API initialized")

	logger.Info("Connector management API initialized")

	agentIssuer, err := pki.LoadAgentIssuer(
		cfg.DataDir,
		installationID,
	)

	if err != nil {
		return fmt.Errorf(
			"initialize agent certificate issuer: %w",
			err,
		)
	}

	certificateRegistry :=
		credentials.NewCertificateRegistry(
			db,
			agentIssuer,
		)

	agentTLSConfig, err :=
		agentIssuer.ClientAuthenticationTLS(
			tlsConfig,
		)

	if err != nil {
		return fmt.Errorf(
			"initialize agent client authentication: %w",
			err,
		)
	}

	agentService :=
		agentservice.NewWithCertificateRegistry(
			db,
			installationID,
			certificateRegistry,
		)

	grpcServer := grpcserver.New(
		agentTLSConfig,
		agentService,
	)

	logger.Info(
		"Agent certificate service initialized",
		"certificate_lifetime",
		pki.AgentCertificateLifetime.String(),
		"renewal_window",
		pki.AgentCertificateRenewBefore.String(),
	)

	logger.Info("Agent service initialized",
		"heartbeat_interval_seconds",
		agentservice.HeartbeatIntervalSeconds,
	)

	httpListener, err := httpserver.Listen(cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on HTTP address: %w", err)
	}
	defer httpListener.Close()

	grpcListener, err := grpcserver.Listen(cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen on gRPC address: %w", err)
	}
	defer grpcListener.Close()

	sessionMaintenanceCtx, cancelSessionMaintenance :=
		context.WithCancel(ctx)

	sessionMaintenanceDone := make(chan struct{})

	go func() {
		defer close(sessionMaintenanceDone)

		sessionRepository.RunMaintenance(
			sessionMaintenanceCtx,
			logger,
		)
	}()

	// Always join the worker before closing SQLite.
	defer func() {
		cancelSessionMaintenance()
		<-sessionMaintenanceDone
	}()

	// Start retention only after both network
	// listeners have been initialized successfully.
	retentionCtx, cancelRetention := context.WithCancel(ctx)

	retentionDone := make(chan struct{})

	// Always join the worker before the deferred
	// database closure, including unexpected exits.
	defer func() {
		cancelRetention()
		<-retentionDone
	}()

	if cfg.PerformanceRetention.Enabled() {
		go func() {
			defer close(retentionDone)

			if err := retentionWorker.Run(
				retentionCtx,
			); err != nil {
				logger.Error(
					"Performance retention worker exited unexpectedly",
					"error", err,
				)
			}
		}()
	} else {
		close(retentionDone)

		logger.Info(
			"Performance retention disabled",
		)
	}

	// Start appliance-native monitoring only after
	// appliance initialization and listener setup
	// have completed successfully.
	monitoringCtx, cancelMonitoring :=
		context.WithCancel(ctx)

	monitoringDone := make(chan struct{})

	// Written exclusively by the monitoring goroutine.
	// Read only after monitoringDone has been closed.
	var monitoringRunErr error

	// Always join monitoring before releasing SQLite,
	// including unexpected appliance exit paths.
	defer func() {
		cancelMonitoring()
		<-monitoringDone
	}()

	go func() {
		defer close(monitoringDone)

		err := monitoringService.Run(monitoringCtx)

		contextErr := monitoringCtx.Err()

		// A normal cancellation or parent deadline
		// is not an unexpected service failure.
		if err != nil &&
			contextErr != nil &&
			errors.Is(err, contextErr) {
			return
		}

		// Any other termination, including an
		// unexpected nil return, is a service failure.
		//
		// Do not expose internal execution diagnostics.
		monitoringRunErr = errors.New(
			"monitoring service stopped unexpectedly",
		)

		logger.Error(
			"Appliance monitoring service stopped unexpectedly",
		)
	}()

	logger.Info(
		"Appliance monitoring service started",
	)

	// Start connector scheduling only after appliance
	// initialization and network listener setup have
	// completed successfully.
	connectorLifecycle := startConnectorService(
		ctx,
		connectorScheduler.Run,
		logger,
	)

	// Always cancel and join connector execution before
	// the deferred database closure, including unexpected
	// appliance exit paths.
	defer connectorLifecycle.stop()

	logger.Info(
		"Appliance connector service started",
	)

	type serverResult struct {
		name string
		err  error
	}

	serverResults := make(chan serverResult, 2)

	go func() {
		serveErr := httpServer.ServeTLS(
			httpListener,
			"",
			"",
		)

		serverResults <- serverResult{
			name: "HTTPS",
			err:  serveErr,
		}
	}()

	go func() {
		serverResults <- serverResult{
			name: "gRPC",
			err:  grpcServer.Serve(grpcListener),
		}
	}()

	logger.Info("Management server listening",
		"address", httpListener.Addr().String(),
		"tls", true,
		"minimum_tls_version", "1.3",
		"authentication_required", true,
	)

	logger.Info("gRPC server listening",
		"address", grpcListener.Addr().String(),
		"tls", true,
	)

	logger.Info("RackOS appliance is running")

	remaining := 2

	select {
	case result := <-serverResults:
		remaining--

		if result.err != nil {
			runErr = fmt.Errorf(
				"%s server stopped unexpectedly: %w",
				result.name,
				result.err,
			)
		} else {
			runErr = fmt.Errorf(
				"%s server stopped unexpectedly",
				result.name,
			)
		}

	case <-monitoringDone:
	// Monitoring termination initiates coordinated
	// appliance shutdown.
	//
	// Its final error is collected after all
	// services have been stopped.

	case <-connectorLifecycle.done:
	// Unexpected connector scheduler termination
	// initiates coordinated appliance shutdown.
	//
	// Its final error is collected after all
	// services have been stopped.

	case <-ctx.Done():
	}

	logger.Info("Shutting down RackOS appliance")
	cancelSessionMaintenance()

	// Cancel connector execution even when shutdown
	// originates from another appliance service rather
	// than the parent context.
	connectorLifecycle.cancel()

	// Cancel monitoring even when shutdown originates
	// from a network server failure rather than the
	// appliance parent context.
	cancelMonitoring()

	// Cancel retention even when shutdown was
	// caused by a network server failure rather
	// than cancellation of the parent context.
	cancelRetention()

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	grpcShutdown := make(chan error, 1)

	go func() {
		grpcShutdown <- grpcServer.Shutdown(shutdownCtx)
	}()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		_ = httpServer.Close()

		runErr = errors.Join(
			runErr,
			fmt.Errorf("HTTP shutdown failed: %w", err),
		)
	} else {
		logger.Info("HTTP server stopped")
	}

	if err := <-grpcShutdown; err != nil {
		runErr = errors.Join(runErr, err)
	} else {
		logger.Info("gRPC server stopped")
	}

	for i := 0; i < remaining; i++ {
		result := <-serverResults

		if result.err == nil ||
			errors.Is(result.err, http.ErrServerClosed) ||
			errors.Is(result.err, grpc.ErrServerStopped) {
			continue
		}

		runErr = errors.Join(
			runErr,
			fmt.Errorf(
				"%s server failed: %w",
				result.name,
				result.err,
			),
		)
	}

	// Wait for retention to finish before allowing
	// run to return and close the SQLite database.
	<-retentionDone

	// Monitoring retains ownership of outstanding
	// executions until network operations and result
	// publication have finished.
	//
	// Cancellation alone does not establish that
	// monitoring has completed.
	<-monitoringDone

	logger.Info(
		"Appliance monitoring service stopped",
	)

	// Connector execution retains ownership until
	// all collection workers have returned.
	//
	// Wait for completion before permitting the
	// deferred SQLite database closure.
	connectorLifecycle.stop()

	logger.Info(
		"Appliance connector service stopped",
	)

	// Preserve network server failures and unexpected
	// background service termination.
	runErr = errors.Join(
		runErr,
		monitoringRunErr,
		connectorLifecycle.err,
	)

	if runErr != nil {
		return runErr
	}

	logger.Info("Network services stopped")

	return nil
}
