//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/database"
)

func createConnectorCommandDatabase(
	t *testing.T,
) string {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "data")

	db, err := database.Open(
		context.Background(),
		dir,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	return dir
}

func requireConnectorCommandInitialized(
	t *testing.T,
	dir string,
) {
	t.Helper()

	ctx := context.Background()

	db, err := database.OpenExisting(
		ctx,
		dir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	repository := connectors.NewCredentialKeyRepository(db)

	protector, err := repository.LoadProtector(ctx)

	if err != nil || protector == nil {
		t.Fatal("initialized credential key could not be loaded")
	}

	var started int64
	var reservations int64

	err = db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started)

	if err != nil {
		t.Fatal(err)
	}

	err = db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if started != 1 || reservations != 0 {
		t.Fatal("incorrect initialized key accounting")
	}
}

func TestConnectorsCommandInitializeKey(t *testing.T) {
	dir := createConnectorCommandDatabase(t)

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	err := run(
		[]string{
			"connectors",
			"init-key",
			"--confirm-offline",
			"--data-dir", dir,
		},
		&stdout,
		&stderr,
	)

	if err != nil {
		t.Fatal(err)
	}

	if stdout.String() !=
		"Connector credential encryption key initialized\n" {
		t.Fatal("unexpected initialization output")
	}

	if stderr.Len() != 0 {
		t.Fatal("unexpected initialization diagnostics")
	}

	requireConnectorCommandInitialized(t, dir)
}

func TestConnectorsCommandInitializeKeyFromEnvironment(
	t *testing.T,
) {
	dir := createConnectorCommandDatabase(t)

	t.Setenv("RACKOS_DATA_DIR", dir)

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	err := run(
		[]string{
			"connectors",
			"init-key",
			"--confirm-offline",
		},
		&stdout,
		&stderr,
	)

	if err != nil {
		t.Fatal(err)
	}

	requireConnectorCommandInitialized(t, dir)
}
func TestConnectorsCommandRejectsReinitialization(
	t *testing.T,
) {
	dir := createConnectorCommandDatabase(t)

	args := []string{
		"connectors",
		"init-key",
		"--confirm-offline",
		"--data-dir", dir,
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	if err := run(
		args,
		&stdout,
		&stderr,
	); err != nil {
		t.Fatal(err)
	}

	before, err := connectors.LoadCredentialKey(dir)
	if err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()

	err = run(
		args,
		&stdout,
		&stderr,
	)

	if !errors.Is(
		err,
		connectors.ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("credential key reinitialization was accepted")
	}

	if stdout.Len() != 0 {
		t.Fatal("rejected reinitialization reported success")
	}

	after, err := connectors.LoadCredentialKey(dir)
	if err != nil {
		t.Fatal(err)
	}

	if before.Fingerprint != after.Fingerprint {
		t.Fatal("reinitialization replaced existing key")
	}

	requireConnectorCommandInitialized(t, dir)
}

func TestConnectorsCommandRejectsMissingInitializedKey(
	t *testing.T,
) {
	dir := createConnectorCommandDatabase(t)

	args := []string{
		"connectors",
		"init-key",
		"--confirm-offline",
		"--data-dir", dir,
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	if err := run(
		args,
		&stdout,
		&stderr,
	); err != nil {
		t.Fatal(err)
	}

	keyDir := filepath.Join(
		dir,
		connectors.CredentialKeyDirectory,
	)

	// Remove only the isolated test fixture's
	// generated credential key directory.
	if err := os.RemoveAll(keyDir); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()

	err := run(
		args,
		&stdout,
		&stderr,
	)

	if !errors.Is(
		err,
		connectors.ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("missing initialized key permitted regeneration")
	}

	if _, err := os.Stat(keyDir); !os.IsNotExist(err) {
		t.Fatal("missing key directory was recreated")
	}

	if stdout.Len() != 0 {
		t.Fatal("failed recovery reported successful initialization")
	}
}
func TestConnectorsCommandDoesNotMigrateDatabase(
	t *testing.T,
) {
	ctx := context.Background()

	dir := createConnectorCommandDatabase(t)

	db, err := database.OpenExisting(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Simulate a database reporting an older
	// schema version without modifying its tables.
	_, err = db.Exec(`
		PRAGMA user_version = 16
	`)
	if err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	err = run(
		[]string{
			"connectors",
			"init-key",
			"--confirm-offline",
			"--data-dir", dir,
		},
		&stdout,
		&stderr,
	)

	if err == nil {
		t.Fatal("outdated database schema was accepted")
	}

	var version int

	err = db.QueryRow(`
		PRAGMA user_version
	`).Scan(&version)

	if err != nil {
		t.Fatal(err)
	}

	if version != 16 {
		t.Fatal("connector command migrated database")
	}

	var started int64

	err = db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started)

	if err != nil {
		t.Fatal(err)
	}

	if started != 0 {
		t.Fatal("rejected database initialized credential state")
	}

	var fingerprint []byte

	err = db.QueryRow(`
		SELECT fingerprint
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&fingerprint)

	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("rejected database acquired key metadata")
	}

	keyDir := filepath.Join(
		dir,
		connectors.CredentialKeyDirectory,
	)

	if _, err := os.Stat(keyDir); !os.IsNotExist(err) {
		t.Fatal("rejected database acquired filesystem key material")
	}

	if stdout.Len() != 0 ||
		strings.Contains(
			stderr.String(),
			"key initialized",
		) {
		t.Fatal("rejected database reported successful initialization")
	}
}
