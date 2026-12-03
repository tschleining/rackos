package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestConnectorKeyInitializationMigration(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	var started int

	if err := db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started); err != nil {
		t.Fatal(err)
	}

	if started != 0 {
		t.Fatal("fresh database is not uninitialized")
	}

	connectorSchemaExec(t, db, `
		UPDATE connector_key_initialization
		SET started = 1
		WHERE id = 1
	`)

	for _, query := range []string{
		`UPDATE connector_key_initialization SET started = 0`,
		`UPDATE connector_key_initialization SET started = 2`,
		`DELETE FROM connector_key_initialization`,
		`INSERT OR REPLACE INTO connector_key_initialization VALUES (1, 0)`,
		`INSERT INTO connector_key_initialization VALUES (2, 0)`,
	} {
		if _, err := db.Exec(query); err == nil {
			t.Fatal("invalid initialization marker mutation accepted")
		}
	}

	if err := db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started); err != nil {
		t.Fatal(err)
	}

	if started != 1 {
		t.Fatal("initialization marker was reset")
	}
}

func TestConnectorKeyInitializationMigrationUpgradeFrom16(
	t *testing.T,
) {
	dir := t.TempDir()

	oldDB, err := sql.Open(
		"sqlite",
		filepath.Join(dir, Filename),
	)

	if err != nil {
		t.Fatal(err)
	}

	defer oldDB.Close()

	oldDB.SetMaxOpenConns(1)

	connectorSchemaExec(
		t,
		oldDB,
		"PRAGMA foreign_keys = ON",
	)

	for _, migration := range migrations[:16] {
		connectorSchemaExec(t, oldDB, migration)
	}

	seedConnectorSchemaKey(t, oldDB)

	connectorSchemaExec(
		t,
		oldDB,
		"PRAGMA user_version = 16",
	)

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(context.Background(), dir)

	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	var started int
	var reservations int64

	if err := db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started); err != nil {
		t.Fatal(err)
	}

	if err := db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations); err != nil {
		t.Fatal(err)
	}

	if started != 1 || reservations != 5 {
		t.Fatal("upgrade lost existing key lifecycle state")
	}

	assertConnectorSchemaForeignKeys(t, db)
}
