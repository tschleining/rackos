package database

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const connectorMigrationTestID = "00000000-0000-4000-8000-000000000001"

const connectorMigrationTestTimestamp int64 = 1796126400000

type connectorSchemaExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func connectorSchemaExec(
	t *testing.T,
	executor connectorSchemaExecutor,
	query string,
	args ...any,
) {
	t.Helper()

	if _, err := executor.Exec(
		query,
		args...,
	); err != nil {
		t.Fatal(err)
	}
}

func openConnectorSchemaTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := Open(
		context.Background(),
		t.TempDir(),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	return db
}

func seedConnectorSchemaKey(
	t *testing.T,
	executor connectorSchemaExecutor,
) {
	t.Helper()

	connectorSchemaExec(
		t,
		executor,
		`
		INSERT INTO connector_key_metadata (
			id,
			fingerprint,
			encryption_reservations
		)
		VALUES (1, ?, 5)
		`,
		bytes.Repeat([]byte{0x42}, 32),
	)
}

func seedConnectorSchemaConfig(
	t *testing.T,
	executor connectorSchemaExecutor,
) {
	t.Helper()

	connectorSchemaExec(
		t,
		executor,
		`
		INSERT INTO connectors (
			id,
			revision,
			name,
			type,
			address,
			port,
			server_name,
			interval_seconds,
			timeout_seconds,
			created_at,
			updated_at
		)
		VALUES (
			?,
			1,
			'Test Proxmox',
			'proxmox',
			'192.168.1.20',
			8006,
			'pve01.home.arpa',
			60,
			15,
			?,
			?
		)
		`,
		connectorMigrationTestID,
		connectorMigrationTestTimestamp,
		connectorMigrationTestTimestamp,
	)
}

// This fixture validates the database representation
// only. It is not an authenticated AES-GCM envelope.
func connectorSchemaTestEnvelope() []byte {
	envelope := make([]byte, 30)

	envelope[0] = 1

	return envelope
}

func insertConnectorSchemaCredential(
	t *testing.T,
	executor connectorSchemaExecutor,
	generation int64,
) {
	t.Helper()

	connectorSchemaExec(
		t,
		executor,
		`
		INSERT INTO connector_credentials (
			connector_id,
			generation,
			trust_mode,
			envelope
		)
		VALUES (?, ?, 'system', ?)
		`,
		connectorMigrationTestID,
		generation,
		connectorSchemaTestEnvelope(),
	)
}

func seedProvisionedConnectorSchema(t *testing.T) *sql.DB {
	t.Helper()

	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaKey(t, db)
	seedConnectorSchemaConfig(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connectors
		SET credential_generation = 1,
			active_credential_generation = 1,
			revision = 2
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	insertConnectorSchemaCredential(t, tx, 1)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	return db
}

func assertConnectorSchemaForeignKeys(t *testing.T, db *sql.DB) {
	t.Helper()

	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	if rows.Next() {
		t.Fatal("connector schema contains foreign key violations")
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
func TestConnectorMigrationFreshDatabase(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	for _, table := range []string{
		"connector_key_metadata",
		"connectors",
		"connector_credentials",
	} {
		var count int

		err := db.QueryRow(
			"SELECT COUNT(*) FROM " + table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatalf("expected empty table: %s", table)
		}
	}

	assertConnectorSchemaForeignKeys(t, db)
}

func TestConnectorMigrationUpgradeFromVersion14(t *testing.T) {
	dataDir := t.TempDir()

	oldDB, err := sql.Open(
		"sqlite",
		filepath.Join(dataDir, Filename),
	)

	if err != nil {
		t.Fatal(err)
	}
	defer oldDB.Close()

	connectorSchemaExec(
		t,
		oldDB,
		"PRAGMA foreign_keys = ON",
	)

	for _, migration := range migrations[:14] {
		connectorSchemaExec(
			t,
			oldDB,
			migration,
		)
	}

	connectorSchemaExec(
		t,
		oldDB,
		`
		INSERT INTO appliance_metadata (key, value)
		VALUES ('installation_id', 'existing-installation')
		`,
	)

	connectorSchemaExec(
		t,
		oldDB,
		"PRAGMA user_version = 14",
	)

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(
		context.Background(),
		dataDir,
	)

	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var version int

	if err := db.QueryRow(
		"PRAGMA user_version",
	).Scan(&version); err != nil {
		t.Fatal(err)
	}

	if version != len(migrations) {
		t.Fatal("database upgrade did not reach current schema")
	}

	var identity string

	if err := db.QueryRow(`
		SELECT value
		FROM appliance_metadata
		WHERE key = 'installation_id'
	`).Scan(&identity); err != nil {
		t.Fatal(err)
	}

	if identity != "existing-installation" {
		t.Fatal("existing appliance identity changed")
	}

	var count int

	if err := db.QueryRow(`
		SELECT COUNT(*) FROM connector_key_metadata
	`).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("migration unexpectedly initialized key metadata")
	}

	_, err = os.Lstat(
		filepath.Join(
			dataDir,
			"connector-secrets",
		),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("migration unexpectedly created key storage")
	}

	assertConnectorSchemaForeignKeys(t, db)
}
func TestConnectorMigrationKeyMetadata(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaKey(t, db)

	connectorSchemaExec(
		t,
		db,
		`
		UPDATE connector_key_metadata
		SET encryption_reservations = 6
		WHERE id = 1
		`,
	)

	var reservations int64

	if err := db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations); err != nil {
		t.Fatal(err)
	}

	if reservations != 6 {
		t.Fatal("encryption reservation count did not advance")
	}

	tests := []struct {
		name  string
		query string
	}{
		{
			"second key",
			`INSERT INTO connector_key_metadata
			 VALUES (2, randomblob(32), 0)`,
		},
		{
			"overwrite key",
			`INSERT OR REPLACE INTO connector_key_metadata
			 VALUES (1, randomblob(32), 0)`,
		},
		{
			"replace fingerprint",
			`UPDATE connector_key_metadata
			 SET fingerprint = randomblob(32)`,
		},
		{
			"reset accounting",
			`UPDATE connector_key_metadata
			 SET encryption_reservations = 0`,
		},
		{
			"exceed encryption budget",
			`UPDATE connector_key_metadata
			 SET encryption_reservations = 1048577`,
		},
		{
			"fractional accounting",
			`UPDATE connector_key_metadata
			 SET encryption_reservations = 6.5`,
		},
		{
			"delete metadata",
			`DELETE FROM connector_key_metadata`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := db.Exec(tt.query); err == nil {
				t.Fatal("invalid key metadata operation accepted")
			}
		})
	}

	var fingerprint []byte

	if err := db.QueryRow(`
		SELECT fingerprint, encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(
		&fingerprint,
		&reservations,
	); err != nil {
		t.Fatal(err)
	}

	if reservations != 6 ||
		!bytes.Equal(
			fingerprint,
			bytes.Repeat([]byte{0x42}, 32),
		) {
		t.Fatal("rejected operation modified key metadata")
	}
}

func TestConnectorMigrationRejectsInvalidInitialKey(t *testing.T) {
	tests := []struct {
		name         string
		fingerprint  any
		reservations int64
	}{
		{
			"missing fingerprint",
			nil,
			0,
		},
		{
			"short fingerprint",
			[]byte{1},
			0,
		},
		{
			"zero fingerprint",
			make([]byte, 32),
			0,
		},
		{
			"oversized fingerprint",
			make([]byte, 33),
			0,
		},
		{
			"negative accounting",
			bytes.Repeat([]byte{0x42}, 32),
			-1,
		},
		{
			"excessive accounting",
			bytes.Repeat([]byte{0x42}, 32),
			1048577,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openConnectorSchemaTestDB(t)

			_, err := db.Exec(`
				INSERT INTO connector_key_metadata (
					id,
					fingerprint,
					encryption_reservations
				)
				VALUES (1, ?, ?)
			`,
				tt.fingerprint,
				tt.reservations,
			)

			if err == nil {
				t.Fatal("invalid initial key metadata accepted")
			}
		})
	}
}
func TestConnectorMigrationConfiguration(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaConfig(t, db)

	var revision int64
	var enabled int
	var generation int64
	var active sql.NullInt64

	err := db.QueryRow(`
		SELECT
			revision,
			enabled,
			credential_generation,
			active_credential_generation
		FROM connectors
		WHERE id = ?
	`,
		connectorMigrationTestID,
	).Scan(
		&revision,
		&enabled,
		&generation,
		&active,
	)

	if err != nil {
		t.Fatal(err)
	}

	if revision != 1 ||
		enabled != 0 ||
		generation != 0 ||
		active.Valid {
		t.Fatal("incorrect initial connector state")
	}

	tests := []struct {
		name  string
		query string
	}{
		{"invalid revision", `revision = 0`},
		{"fractional revision", `revision = 1.5`},
		{"empty name", `name = ''`},
		{"unsupported type", `type = 'unsupported'`},
		{"zero port", `port = 0`},
		{"invalid port", `port = 65536`},
		{"short interval", `interval_seconds = 29`},
		{"long interval", `interval_seconds = 86401`},
		{"zero timeout", `timeout_seconds = 0`},
		{"long timeout", `timeout_seconds = 31`},
		{"timeout equals interval", `interval_seconds = 30, timeout_seconds = 30`},
		{"invalid enabled flag", `enabled = 2`},
		{"enabled without credentials", `enabled = 1`},
		{"negative generation", `credential_generation = -1`},
		{"zero active generation", `active_credential_generation = 0`},
		{"generation mismatch", `credential_generation = 2, active_credential_generation = 1`},
		{"reversed timestamp", `updated_at = 0`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.Exec(
				"UPDATE connectors SET "+
					tt.query+
					" WHERE id = ?",
				connectorMigrationTestID,
			)

			if err == nil {
				t.Fatal("invalid connector configuration accepted")
			}
		})
	}

	assertConnectorSchemaForeignKeys(t, db)
}
func TestConnectorMigrationCredentialAssociation(t *testing.T) {
	db := seedProvisionedConnectorSchema(t)

	var generation int64

	err := db.QueryRow(`
		SELECT generation
		FROM connector_credentials
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&generation)

	if err != nil {
		t.Fatal(err)
	}

	if generation != 1 {
		t.Fatal("incorrect persisted credential generation")
	}

	connectorSchemaExec(
		t,
		db,
		`
		UPDATE connectors
		SET enabled = 1,
			revision = 3
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	assertConnectorSchemaForeignKeys(t, db)
}

func TestConnectorMigrationRejectsMissingCredentialRecord(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaKey(t, db)
	seedConnectorSchemaConfig(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connectors
		SET credential_generation = 1,
			active_credential_generation = 1
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	if err := tx.Commit(); err == nil {
		t.Fatal("provisioned connector committed without credential record")
	}
}

func TestConnectorMigrationRejectsUnexpectedCredentialRecord(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaKey(t, db)
	seedConnectorSchemaConfig(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	insertConnectorSchemaCredential(t, tx, 1)

	if err := tx.Commit(); err == nil {
		t.Fatal("unprovisioned connector accepted credential record")
	}
}

func TestConnectorMigrationRejectsCredentialGenerationMismatch(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaKey(t, db)
	seedConnectorSchemaConfig(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connectors
		SET credential_generation = 2,
			active_credential_generation = 2
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	insertConnectorSchemaCredential(t, tx, 1)

	if err := tx.Commit(); err == nil {
		t.Fatal("mismatched credential generation committed")
	}
}

func TestConnectorMigrationRejectsCredentialWithoutKey(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaConfig(t, db)

	_, err := db.Exec(`
		INSERT INTO connector_credentials (
			connector_id,
			generation,
			trust_mode,
			envelope
		)
		VALUES (?, 1, 'system', ?)
	`,
		connectorMigrationTestID,
		connectorSchemaTestEnvelope(),
	)

	if err == nil {
		t.Fatal("credential without appliance key metadata accepted")
	}
}
func TestConnectorMigrationCredentialReplacement(t *testing.T) {
	db := seedProvisionedConnectorSchema(t)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connectors
		SET revision = 3,
			credential_generation = 2,
			active_credential_generation = 2,
			enabled = 0
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connector_credentials
		SET generation = 2,
			envelope = ?
		WHERE connector_id = ?
		`,
		connectorSchemaTestEnvelope(),
		connectorMigrationTestID,
	)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var generation int64

	if err := db.QueryRow(`
		SELECT generation
		FROM connector_credentials
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&generation); err != nil {
		t.Fatal(err)
	}

	if generation != 2 {
		t.Fatal("credential replacement did not advance generation")
	}

	assertConnectorSchemaForeignKeys(t, db)
}

func TestConnectorMigrationCredentialRemoval(t *testing.T) {
	db := seedProvisionedConnectorSchema(t)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	connectorSchemaExec(
		t,
		tx,
		`
		UPDATE connectors
		SET enabled = 0,
			active_credential_generation = NULL,
			revision = 3
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	connectorSchemaExec(
		t,
		tx,
		`
		DELETE FROM connector_credentials
		WHERE connector_id = ?
		`,
		connectorMigrationTestID,
	)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var generation int64
	var active sql.NullInt64

	err = db.QueryRow(`
		SELECT
			credential_generation,
			active_credential_generation
		FROM connectors
		WHERE id = ?
	`,
		connectorMigrationTestID,
	).Scan(
		&generation,
		&active,
	)

	if err != nil {
		t.Fatal(err)
	}

	if generation != 1 || active.Valid {
		t.Fatal("credential removal lost generation history")
	}

	_, err = db.Exec(`
		UPDATE connectors
		SET credential_generation = 0
		WHERE id = ?
	`,
		connectorMigrationTestID,
	)

	if err == nil {
		t.Fatal("credential generation reset was permitted")
	}

	assertConnectorSchemaForeignKeys(t, db)
}

func TestConnectorMigrationDeleteCascadesCredentials(t *testing.T) {
	db := seedProvisionedConnectorSchema(t)

	connectorSchemaExec(
		t,
		db,
		`
		DELETE FROM connectors
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	var count int

	if err := db.QueryRow(`
		SELECT COUNT(*) FROM connector_credentials
	`).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("connector deletion left credential material")
	}

	var reservations int64

	if err := db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations); err != nil {
		t.Fatal(err)
	}

	if reservations != 5 {
		t.Fatal("connector deletion changed key accounting")
	}

	assertConnectorSchemaForeignKeys(t, db)
}
func TestConnectorMigrationCredentialStorageConstraints(t *testing.T) {
	db := seedProvisionedConnectorSchema(t)

	tests := []struct {
		name  string
		query string
	}{
		{
			"unsupported trust",
			`trust_mode = 'insecure'`,
		},
		{
			"system trust with custom bundle",
			`trust_mode = 'system', ca_bundle = x'01'`,
		},
		{
			"custom trust without bundle",
			`trust_mode = 'custom', ca_bundle = NULL`,
		},
		{
			"empty custom bundle",
			`trust_mode = 'custom', ca_bundle = zeroblob(0)`,
		},
		{
			"oversized custom bundle",
			`trust_mode = 'custom', ca_bundle = zeroblob(262145)`,
		},
		{
			"text custom bundle",
			`trust_mode = 'custom', ca_bundle = 'invalid'`,
		},
		{
			"missing envelope",
			`envelope = NULL`,
		},
		{
			"short envelope",
			`envelope = zeroblob(29)`,
		},
		{
			"oversized envelope",
			`envelope = zeroblob(4126)`,
		},
		{
			"unsupported envelope version",
			`envelope = zeroblob(30)`,
		},
		{
			"invalid key identity",
			`key_id = 2`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.Exec(
				"UPDATE connector_credentials SET "+
					tt.query+
					" WHERE connector_id = ?",
				connectorMigrationTestID,
			)

			if err == nil {
				t.Fatal("invalid credential storage accepted")
			}
		})
	}

	// The schema validates storage representation.
	// Certificate parsing remains the responsibility
	// of the shared certificate trust implementation.
	connectorSchemaExec(
		t,
		db,
		`
		UPDATE connector_credentials
		SET trust_mode = 'custom',
			ca_bundle = ?
		WHERE connector_id = ?
		`,
		[]byte("synthetic certificate bundle"),
		connectorMigrationTestID,
	)

	assertConnectorSchemaForeignKeys(t, db)
}
