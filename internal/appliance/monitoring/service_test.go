package monitoring

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func testMonitoringServiceLogger() *slog.Logger {
	return slog.New(
		slog.NewTextHandler(io.Discard, nil),
	)
}

func TestMonitoringServiceInvalidDependencies(t *testing.T) {
	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	logger := testMonitoringServiceLogger()

	tests := []struct {
		name       string
		repository *Repository
		logger     *slog.Logger
	}{
		{
			name:   "nil repository",
			logger: logger,
		},
		{
			name:       "uninitialized repository",
			repository: &Repository{},
			logger:     logger,
		},
		{
			name:       "nil database",
			repository: NewRepository(nil),
			logger:     logger,
		},
		{
			name: "uninitialized repository clock",
			repository: &Repository{
				db: db,
			},
			logger: logger,
		},
		{
			name:       "nil logger",
			repository: NewRepository(db),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := NewService(
				tt.repository,
				DestinationPolicy{},
				tt.logger,
			)

			if !errors.Is(
				err,
				ErrInvalidServiceDependencies,
			) {
				t.Fatalf(
					"expected invalid dependencies, got %v",
					err,
				)
			}

			if service != nil {
				t.Fatal("invalid dependencies created a service")
			}
		})
	}
}

func TestMonitoringServiceUninitializedRun(t *testing.T) {
	var nilService *Service

	for _, service := range []*Service{
		nilService,
		&Service{},
	} {
		err := service.Run(context.Background())

		if !errors.Is(
			err,
			ErrInvalidServiceDependencies,
		) {
			t.Fatalf(
				"expected invalid service error, got %v",
				err,
			)
		}
	}
}

func TestMonitoringServiceProductionDependencies(t *testing.T) {
	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := NewRepository(db)
	logger := testMonitoringServiceLogger()

	policy, err := NewDestinationPolicy(
		[]string{"192.168.1.0/24"},
	)
	if err != nil {
		t.Fatal(err)
	}

	service, err := NewService(
		repository,
		policy,
		logger,
	)
	if err != nil {
		t.Fatal(err)
	}

	if service.scheduler.source != repository {
		t.Fatal("incorrect monitoring repository")
	}

	if service.scheduler.logger != logger {
		t.Fatal("incorrect monitoring logger")
	}

	if service.scheduler.reconcileInterval !=
		SchedulerReconcileInterval {
		t.Fatal("production reconciliation interval changed")
	}

	executor, ok :=
		service.scheduler.executor.(*NetworkExecutor)

	if !ok {
		t.Fatal("production network executor was not configured")
	}

	if executor.tlsRoots != nil {
		t.Fatal("production executor overrides system trust roots")
	}

	interfaces := testInterfaceLoader(
		"127.0.0.1/8",
		"192.168.1.5/24",
	)

	executorPolicy := executor.dialer.policy

	if err := policy.authorize(
		netip.MustParseAddr("192.168.1.10"),
		interfaces,
	); err != nil {
		t.Fatal("authorized destination was not preserved")
	}

	for _, address := range []string{
		"192.168.2.10",
		"10.0.0.10",
		"192.168.1.5",
		"192.168.1.0",
		"192.168.1.255",
	} {
		err := executorPolicy.authorize(
			netip.MustParseAddr(address),
			interfaces,
		)

		if !errors.Is(err, ErrDestinationDenied) {
			t.Fatal("destination policy restrictions were not preserved")
		}
	}
}

func TestMonitoringServiceCanceledStartup(t *testing.T) {
	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	service, err := NewService(
		NewRepository(db),
		DestinationPolicy{},
		testMonitoringServiceLogger(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(
			context.Background(),
		)
		cancel()

		err := service.Run(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Fatalf(
				"expected context cancellation, got %v",
				err,
			)
		}

		if service.scheduler.running.Load() {
			t.Fatal("service retained running state")
		}
	})

	t.Run("expired deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(
			context.Background(),
			time.Now().Add(-time.Second),
		)
		defer cancel()

		err := service.Run(ctx)

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf(
				"expected deadline expiration, got %v",
				err,
			)
		}

		if service.scheduler.running.Load() {
			t.Fatal("service retained running state")
		}
	})
}

func TestMonitoringServiceProductionLifecycle(t *testing.T) {
	ctx := context.Background()

	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	repository := NewRepository(db)

	// An empty production policy must deny every
	// destination without initiating a connection.
	service, err := NewService(
		repository,
		DestinationPolicy{},
		testMonitoringServiceLogger(),
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := DefaultCheckConfig(TypeTCP)

	cfg.Name = "Production policy denial"
	cfg.Address = netip.MustParseAddr(
		"192.168.1.10",
	)
	cfg.Port = 443
	cfg.Enabled = true

	check, err := repository.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	// Exercise the public production entry point
	// without modifying scheduler or dialer internals.
	runCtx, cancel := context.WithCancel(ctx)

	run := &schedulerLifecycleRun{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	go func() {
		run.err = service.Run(runCtx)
		close(run.done)
	}()

	t.Cleanup(func() {
		cancel()

		select {
		case <-run.done:

		case <-time.After(5 * time.Second):
			t.Error("monitoring service shutdown timed out")
		}
	})

	awaitSchedulerIntegrationResult(
		t,
		repository,
		run,
		check,
		ResultPolicyDenied,
		StateUnknown,
		0,
	)

	// A second run must not create an additional
	// scheduler while the first remains active.
	secondCtx, cancelSecond := context.WithCancel(ctx)
	cancelSecond()

	err = service.Run(secondCtx)

	if !errors.Is(err, ErrSchedulerAlreadyRunning) {
		t.Fatalf(
			"concurrent service run was not rejected: %v",
			err,
		)
	}

	cancel()

	awaitSchedulerLifecycleExit(
		t,
		run,
		service.scheduler,
		context.Canceled,
	)

	// The service must not close its caller-owned
	// database connection during shutdown.
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf(
			"service closed caller-owned database: %v",
			err,
		)
	}

	status, err := repository.GetStatus(ctx, check.ID)
	if err != nil {
		t.Fatal(err)
	}

	if status.LatestResult == nil ||
		status.LatestResult.Classification != ResultPolicyDenied ||
		status.State != StateUnknown {
		t.Fatal("monitoring result was not preserved")
	}
}

func TestMonitoringServiceRestart(t *testing.T) {
	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	repository := NewRepository(db)

	service, err := NewService(
		repository,
		DestinationPolicy{},
		testMonitoringServiceLogger(),
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"Initial service run",
		"Restarted service run",
	} {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultCheckConfig(TypeTCP)

			cfg.Name = name
			cfg.Address = netip.MustParseAddr(
				"192.168.1.10",
			)
			cfg.Port = 443
			cfg.Enabled = true

			check, err := repository.Create(
				context.Background(),
				cfg,
			)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(
				context.Background(),
			)

			run := &schedulerLifecycleRun{
				cancel: cancel,
				done:   make(chan struct{}),
			}

			go func() {
				run.err = service.Run(ctx)
				close(run.done)
			}()

			t.Cleanup(func() {
				cancel()

				select {
				case <-run.done:

				case <-time.After(5 * time.Second):
					t.Error("service restart shutdown timed out")
				}
			})

			awaitSchedulerIntegrationResult(
				t,
				repository,
				run,
				check,
				ResultPolicyDenied,
				StateUnknown,
				0,
			)

			cancel()

			awaitSchedulerLifecycleExit(
				t,
				run,
				service.scheduler,
				context.Canceled,
			)
		})
	}
}
