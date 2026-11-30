package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/config"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

// seedDaemonMonitoringChecks creates independent
// enabled and disabled monitoring configurations
// in an isolated appliance database.
func seedDaemonMonitoringChecks(
	t *testing.T,
	dataDir string,
) (monitoring.Check, monitoring.Check) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := monitoring.NewRepository(db)

	cfg := monitoring.DefaultCheckConfig(
		monitoring.TypeTCP,
	)

	cfg.Name = "Enabled daemon monitoring check"
	cfg.Address = netip.MustParseAddr(
		"192.168.1.10",
	)
	cfg.Port = 443
	cfg.Enabled = true

	enabled, err := repository.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	cfg.Name = "Disabled daemon monitoring check"
	cfg.Enabled = false

	disabled, err := repository.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	return enabled, disabled
}

// requireDaemonMonitoringNoResults verifies that
// a persisted check has not been executed.
func requireDaemonMonitoringNoResults(
	t *testing.T,
	repository *monitoring.Repository,
	id string,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	page, err := repository.ListResults(
		ctx,
		id,
		monitoring.HistoryQuery{},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(page.Results) != 0 ||
		page.NextCursor != 0 {
		t.Fatalf(
			"unexpected monitoring execution history: %+v",
			page,
		)
	}
}

func TestDaemonMonitoringInvalidPolicy(t *testing.T) {
	tests := []string{
		"0.0.0.0/0",
		"192.168.1.1/24",
		"192.168.0.0/16,192.168.1.0/24",
		"192.168.1.0/24,",
		"fc00::/7",
	}

	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			cfg := newAdministratorTestConfig(t)

			cfg.MonitoringAllowedNetworks = value

			logger := slog.New(
				slog.NewTextHandler(
					io.Discard,
					nil,
				),
			)

			err := run(
				context.Background(),
				cfg,
				logger,
			)

			if !errors.Is(
				err,
				monitoring.ErrInvalidNetworkPolicy,
			) {
				t.Fatalf(
					"expected invalid monitoring policy, got %v",
					err,
				)
			}

			if !strings.Contains(
				err.Error(),
				"validate monitoring configuration",
			) {
				t.Fatal("missing monitoring validation context")
			}

			_, err = os.Stat(
				filepath.Join(
					cfg.DataDir,
					database.Filename,
				),
			)

			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf(
					"invalid monitoring policy initialized database: %v",
					err,
				)
			}
		})
	}
}

func TestDaemonMonitoringAdministratorRequired(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	enabled, disabled :=
		seedDaemonMonitoringChecks(
			t,
			cfg.DataDir,
		)

	var output bytes.Buffer

	logger := slog.New(
		slog.NewTextHandler(&output, nil),
	)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	err := run(ctx, cfg, logger)

	if !errors.Is(
		err,
		ErrAdministratorNotInitialized,
	) {
		t.Fatalf(
			"expected administrator setup rejection, got %v",
			err,
		)
	}

	logs := output.String()

	for _, message := range []string{
		"Appliance monitoring service initialized",
		"Appliance monitoring service started",
		"RackOS appliance is running",
	} {
		if strings.Contains(logs, message) {
			t.Fatalf(
				"monitoring reached startup without administrator: %s",
				message,
			)
		}
	}

	if !strings.Contains(logs, "Database closed") {
		t.Fatal("database was not closed")
	}

	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := monitoring.NewRepository(db)

	requireDaemonMonitoringNoResults(
		t,
		repository,
		enabled.ID,
	)

	requireDaemonMonitoringNoResults(
		t,
		repository,
		disabled.ID,
	)
}

func TestDaemonMonitoringListenerFailure(t *testing.T) {
	tests := []struct {
		name     string
		http     bool
		expected string
	}{
		{
			name:     "management listener",
			http:     true,
			expected: "listen on HTTP address",
		},
		{
			name:     "agent listener",
			expected: "listen on gRPC address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newAdministratorTestConfig(t)

			seedDaemonAdministrator(
				t,
				cfg.DataDir,
			)

			enabled, disabled :=
				seedDaemonMonitoringChecks(
					t,
					cfg.DataDir,
				)

			listener, err := net.Listen(
				"tcp",
				"127.0.0.1:0",
			)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			if tt.http {
				cfg.HTTPAddr =
					listener.Addr().String()
			} else {
				cfg.GRPCAddr =
					listener.Addr().String()
			}

			var output bytes.Buffer

			logger := slog.New(
				slog.NewTextHandler(
					&output,
					nil,
				),
			)

			ctx, cancel := context.WithTimeout(
				context.Background(),
				30*time.Second,
			)
			defer cancel()

			err = run(ctx, cfg, logger)

			if err == nil ||
				!strings.Contains(
					err.Error(),
					tt.expected,
				) {
				t.Fatalf(
					"unexpected listener failure: %v",
					err,
				)
			}

			logs := output.String()

			if strings.Contains(
				logs,
				"Appliance monitoring service started",
			) {
				t.Fatal("monitoring started during failed initialization")
			}

			if strings.Contains(
				logs,
				"RackOS appliance is running",
			) {
				t.Fatal("failed appliance reported readiness")
			}

			if !strings.Contains(
				logs,
				"Database closed",
			) {
				t.Fatal("failed startup did not close database")
			}

			db, err := database.OpenExisting(
				ctx,
				cfg.DataDir,
			)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			repository := monitoring.NewRepository(db)

			requireDaemonMonitoringNoResults(
				t,
				repository,
				enabled.ID,
			)

			requireDaemonMonitoringNoResults(
				t,
				repository,
				disabled.ID,
			)
		})
	}
}

// runDaemonMonitoringLifecycle starts the real
// appliance and waits for a newly published result.
//
// The destination must remain outside the permitted
// networks so the test never initiates an external
// monitoring connection.
func runDaemonMonitoringLifecycle(
	t *testing.T,
	cfg config.Config,
	enabled monitoring.Check,
	disabled monitoring.Check,
	previousSequence int64,
) monitoring.Result {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)

	ready := make(chan struct{})

	output := &retentionTestLogWriter{
		onWrite: func(line string) {
			if strings.Contains(
				line,
				"RackOS appliance is running",
			) {
				close(ready)
			}
		},
	}

	logger := slog.New(
		slog.NewTextHandler(
			output,
			&slog.HandlerOptions{
				Level: slog.LevelDebug,
			},
		),
	)

	done := make(chan struct{})

	var runErr error

	go func() {
		defer close(done)

		runErr = run(ctx, cfg, logger)
	}()

	// Join the daemon even when an assertion
	// fails before normal shutdown.
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-ready:

	case <-done:
		t.Fatalf(
			"daemon exited during startup: %v",
			runErr,
		)

	case <-ctx.Done():
		t.Fatal("daemon startup timed out")
	}

	// Inspect the live appliance using a separate
	// database handle without applying migrations.
	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := monitoring.NewRepository(db)

	ticker := time.NewTicker(
		10 * time.Millisecond,
	)
	defer ticker.Stop()

	var result monitoring.Result

	// Observe actual publication rather than
	// sleeping for an assumed execution duration.
	for {
		status, err := repository.GetStatus(
			ctx,
			enabled.ID,
		)
		if err != nil {
			t.Fatal(err)
		}

		if status.LatestResult != nil &&
			status.LatestResult.Sequence >
				previousSequence {
			result = *status.LatestResult

			if status.State != monitoring.StateUnknown {
				t.Fatalf(
					"policy denial established incorrect health: %s",
					status.State,
				)
			}

			if result.Classification !=
				monitoring.ResultPolicyDenied {
				t.Fatalf(
					"unexpected execution classification: %s",
					result.Classification,
				)
			}

			if result.CheckID != enabled.ID ||
				result.Revision != enabled.Revision ||
				result.HTTPStatus != 0 {
				t.Fatal("incorrect persisted monitoring result")
			}

			break
		}

		select {
		case <-done:
			t.Fatalf(
				"daemon exited before monitoring publication: %v",
				runErr,
			)

		case <-ctx.Done():
			t.Fatal("monitoring result was not published")

		case <-ticker.C:
		}
	}

	disabledStatus, err := repository.GetStatus(
		ctx,
		disabled.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if disabledStatus.State != monitoring.StateDisabled ||
		disabledStatus.LatestResult != nil {
		t.Fatal("disabled check produced monitoring state")
	}

	requireDaemonMonitoringNoResults(
		t,
		repository,
		disabled.ID,
	)

	// Stop the appliance while monitoring is
	// operating under the production lifecycle.
	cancel()

	select {
	case <-done:
		if runErr != nil {
			t.Fatalf(
				"daemon shutdown failed: %v",
				runErr,
			)
		}

	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not complete shutdown")
	}

	// All daemon logging has completed. Reading
	// the captured buffer is now synchronized.
	logs := output.String()

	for _, message := range []string{
		"Appliance monitoring service initialized",
		"Appliance monitoring service started",
		"RackOS appliance is running",
		"Shutting down RackOS appliance",
		"Appliance monitoring service stopped",
		"Database closed",
	} {
		if !strings.Contains(logs, message) {
			t.Fatalf(
				"missing lifecycle event: %s",
				message,
			)
		}
	}

	if strings.Contains(
		logs,
		"Appliance monitoring service stopped unexpectedly",
	) {
		t.Fatal("normal shutdown reported a monitoring failure")
	}

	initialized := strings.Index(
		logs,
		"Appliance monitoring service initialized",
	)

	started := strings.Index(
		logs,
		"Appliance monitoring service started",
	)

	running := strings.Index(
		logs,
		"RackOS appliance is running",
	)

	shuttingDown := strings.Index(
		logs,
		"Shutting down RackOS appliance",
	)

	stopped := strings.Index(
		logs,
		"Appliance monitoring service stopped",
	)

	closed := strings.Index(
		logs,
		"Database closed",
	)

	if !(initialized < started &&
		started < running &&
		running < shuttingDown &&
		shuttingDown < stopped &&
		stopped < closed) {
		t.Fatalf(
			"incorrect monitoring lifecycle ordering:\n%s",
			logs,
		)
	}

	return result
}

func TestDaemonMonitoringLifecycleAndRestart(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	seedDaemonAdministrator(
		t,
		cfg.DataDir,
	)

	enabled, disabled :=
		seedDaemonMonitoringChecks(
			t,
			cfg.DataDir,
		)

	// First run: no permitted networks.
	first := runDaemonMonitoringLifecycle(
		t,
		cfg,
		enabled,
		disabled,
		0,
	)

	// Second run: configure a valid network policy
	// that does not permit the persisted target.
	cfg.MonitoringAllowedNetworks =
		"10.10.20.0/24"

	second := runDaemonMonitoringLifecycle(
		t,
		cfg,
		enabled,
		disabled,
		first.Sequence,
	)

	if second.ID == first.ID ||
		second.Sequence <= first.Sequence {
		t.Fatal("restart did not publish an independent result")
	}

	if second.StartedAt.Before(first.CompletedAt) {
		t.Fatal("restarted execution overlaps previous execution")
	}

	// Both daemon runs have completed. Reopen the
	// database to verify historical persistence.
	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := monitoring.NewRepository(db)

	current, err := repository.Get(
		ctx,
		enabled.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != enabled {
		t.Fatal("appliance lifecycle changed check configuration")
	}

	page, err := repository.ListResults(
		ctx,
		enabled.ID,
		monitoring.HistoryQuery{},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(page.Results) != 2 ||
		page.NextCursor != 0 {
		t.Fatalf(
			"expected two retained execution results, got %d",
			len(page.Results),
		)
	}

	if page.Results[0] != second ||
		page.Results[1] != first {
		t.Fatal("monitoring history changed across restart")
	}

	requireDaemonMonitoringNoResults(
		t,
		repository,
		disabled.ID,
	)

	var integrity string

	err = db.QueryRowContext(
		ctx,
		"PRAGMA integrity_check",
	).Scan(&integrity)
	if err != nil {
		t.Fatal(err)
	}

	if integrity != "ok" {
		t.Fatalf(
			"database integrity failure: %s",
			integrity,
		)
	}
}
