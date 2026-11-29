package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/auth"
	"github.com/tschleining/rackos/internal/appliance/config"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/pki"
)

// seedDaemonAdministrator creates a real test
// administrator in an isolated appliance database.
//
// This helper must never be used by production
// startup or against a development database.
func seedDaemonAdministrator(
	t *testing.T,
	dataDir string,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.Open(
		ctx,
		dataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := admin.NewRepository(db)

	// Synthetic credential for isolated tests only.
	password := []byte(
		"violet-orbit-frost-lantern-72",
	)
	defer clear(password)

	digest, err := auth.HashPassword(
		ctx,
		"admin",
		password,
	)

	clear(password)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(digest.Salt[:])
	defer clear(digest.Hash[:])

	_, err = repository.CreateInitial(
		ctx,
		"admin",
		digest,
	)
	if err != nil {
		t.Fatal(err)
	}
}

func newAdministratorTestConfig(
	t *testing.T,
) config.Config {
	t.Helper()

	cfg := config.Default()

	cfg.DataDir = t.TempDir()

	cfg.HTTPAddr = "127.0.0.1:0"
	cfg.GRPCAddr = "127.0.0.1:0"

	t.Setenv(
		"RACKOS_GRPC_TLS_NAMES",
		"127.0.0.1",
	)

	return cfg
}

func TestDaemonRequiresAdministratorInitialization(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	var output bytes.Buffer

	logger := slog.New(
		slog.NewTextHandler(
			&output,
			nil,
		),
	)

	err := run(
		ctx,
		cfg,
		logger,
	)

	if !errors.Is(
		err,
		ErrAdministratorNotInitialized,
	) {
		t.Fatalf(
			"expected administrator setup error, got %v",
			err,
		)
	}

	// First-run startup must create the
	// database required by the offline CLI.
	info, err := os.Stat(
		filepath.Join(
			cfg.DataDir,
			database.Filename,
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() {
		t.Fatal("missing appliance database")
	}

	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatalf(
			"first-run database is not ready for administrator setup: %v",
			err,
		)
	}
	defer db.Close()

	exists, err := admin.NewRepository(db).Exists(
		ctx,
	)
	if err != nil {
		t.Fatal(err)
	}

	if exists {
		t.Fatal(
			"daemon automatically created an administrator",
		)
	}

	// Administrator setup must precede
	// management certificate initialization.
	_, err = os.Stat(
		filepath.Join(
			cfg.DataDir,
			pki.ManagementDirectory,
		),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(
			"uninitialized appliance created management PKI",
		)
	}

	logs := output.String()

	if !strings.Contains(
		logs,
		"Administrator setup required",
	) {
		t.Fatal(
			"missing administrator setup instructions",
		)
	}

	for _, message := range []string{
		"Management server listening",
		"gRPC server listening",
		"RackOS appliance is running",
		"Performance retention worker started",
	} {
		if strings.Contains(logs, message) {
			t.Fatalf(
				"uninitialized appliance reached service startup: %s",
				message,
			)
		}
	}

	if !strings.Contains(
		logs,
		"Database closed",
	) {
		t.Fatal(
			"database was not closed after setup rejection",
		)
	}
}

func TestDaemonPreservesExistingDataDuringAdministratorSetup(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.Open(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}

	const deviceID = "e2a104d8-9c72-4b31-8fa2-63001b24c9e8"

	_, err = devices.NewRepository(db).Create(
		ctx,
		deviceID,
		devices.DeviceInfo{
			Hostname:     "existing-device.local",
			OS:           "linux",
			Architecture: "arm64",
			AgentVersion: "0.1.0-test",
		},
	)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(
		slog.NewTextHandler(
			io.Discard,
			nil,
		),
	)

	err = run(
		ctx,
		cfg,
		logger,
	)

	if !errors.Is(
		err,
		ErrAdministratorNotInitialized,
	) {
		t.Fatalf(
			"expected administrator setup error, got %v",
			err,
		)
	}

	db, err = database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	device, err := devices.NewRepository(db).Get(
		ctx,
		deviceID,
	)
	if err != nil {
		t.Fatalf(
			"existing device was lost: %v",
			err,
		)
	}

	if device.Hostname != "existing-device.local" {
		t.Fatal(
			"administrator setup modified existing device data",
		)
	}

	exists, err := admin.NewRepository(db).Exists(
		ctx,
	)
	if err != nil {
		t.Fatal(err)
	}

	if exists {
		t.Fatal(
			"daemon unexpectedly initialized administrator",
		)
	}
}

func TestDaemonStartsAfterAdministratorInitialization(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	seedDaemonAdministrator(
		t,
		cfg.DataDir,
	)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	started := false

	output := &retentionTestLogWriter{
		onWrite: func(line string) {
			if strings.Contains(
				line,
				"RackOS appliance is running",
			) {
				started = true
				cancel()
			}
		},
	}

	logger := slog.New(
		slog.NewTextHandler(
			output,
			nil,
		),
	)

	if err := run(
		ctx,
		cfg,
		logger,
	); err != nil {
		t.Fatal(err)
	}

	if !started {
		t.Fatal(
			"initialized appliance did not complete startup",
		)
	}

	logs := output.String()

	if !strings.Contains(
		logs,
		"Administrator account initialized",
	) {
		t.Fatal(
			"missing administrator initialization confirmation",
		)
	}

	if strings.Contains(
		logs,
		"Administrator setup required",
	) {
		t.Fatal(
			"initialized appliance requested administrator setup",
		)
	}
}

func TestDaemonRejectsInactiveAdministrator(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	seedDaemonAdministrator(
		t,
		cfg.DataDir,
	)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an inactive administrator
	// using isolated test database state.
	_, err = db.ExecContext(
		ctx,
		`UPDATE administrators
		 SET disabled_at = updated_at`,
	)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer

	logger := slog.New(
		slog.NewTextHandler(
			&output,
			nil,
		),
	)

	err = run(
		ctx,
		cfg,
		logger,
	)

	if !errors.Is(
		err,
		ErrAdministratorInactive,
	) {
		t.Fatalf(
			"expected inactive administrator error, got %v",
			err,
		)
	}

	if strings.Contains(
		output.String(),
		"RackOS appliance is running",
	) {
		t.Fatal(
			"inactive administrator permitted daemon startup",
		)
	}
}

func TestAdministratorSetupRejectsRepositoryFailure(
	t *testing.T,
) {
	ctx := context.Background()

	db, err := database.Open(
		ctx,
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}

	repository := admin.NewRepository(db)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	err = requireAdministrator(
		ctx,
		repository,
	)

	if err == nil {
		t.Fatal(
			"administrator lookup failure permitted startup",
		)
	}

	if errors.Is(
		err,
		ErrAdministratorNotInitialized,
	) {
		t.Fatal(
			"repository failure was treated as an uninitialized appliance",
		)
	}

	if !strings.Contains(
		err.Error(),
		"inspect administrator account",
	) {
		t.Fatal(
			"missing administrator lookup error context",
		)
	}
}
