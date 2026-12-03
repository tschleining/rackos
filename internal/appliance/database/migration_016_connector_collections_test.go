package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func openConnectorCollectionSchemaDB(t *testing.T) *sql.DB {
	t.Helper()

	db := openConnectorSchemaTestDB(t)

	seedConnectorSchemaConfig(t, db)

	return db
}

func insertConnectorCollectionResult(
	t *testing.T,
	executor connectorSchemaExecutor,
	classification string,
	count any,
) int64 {
	t.Helper()

	result, err := executor.Exec(`
		INSERT INTO connector_collection_results (
			connector_id,
			revision,
			started_at,
			completed_at,
			duration_ms,
			classification,
			resource_count
		)
		VALUES (?, 1, ?, ?, 125, ?, ?)
	`,
		connectorMigrationTestID,
		connectorMigrationTestTimestamp,
		connectorMigrationTestTimestamp+125,
		classification,
		count,
	)

	if err != nil {
		t.Fatal(err)
	}

	sequence, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	if sequence < 1 {
		t.Fatal("invalid collection publication sequence")
	}

	return sequence
}

func insertConnectorResourceSnapshot(
	t *testing.T,
	executor connectorSchemaExecutor,
	sequence int64,
) {
	t.Helper()

	connectorSchemaExec(
		t,
		executor,
		`
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, ?)
		`,
		connectorMigrationTestID,
		sequence,
	)
}

func insertConnectorResourceNode(
	t *testing.T,
	executor connectorSchemaExecutor,
	sequence int64,
) {
	t.Helper()

	connectorSchemaExec(
		t,
		executor,
		`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state,
			cpu_utilization,
			cpu_count,
			memory_used_bytes,
			memory_total_bytes
		)
		VALUES (
			?, ?,
			'node',
			'pve01',
			'pve01',
			'online',
			0.25,
			8,
			4294967296,
			17179869184
		)
		`,
		connectorMigrationTestID,
		sequence,
	)
}

func seedConnectorResourceSnapshot(
	t *testing.T,
	db *sql.DB,
) int64 {
	t.Helper()

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	sequence := insertConnectorCollectionResult(
		t,
		tx,
		"success",
		1,
	)

	insertConnectorResourceSnapshot(t, tx, sequence)

	insertConnectorResourceNode(t, tx, sequence)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	return sequence
}

func assertConnectorSnapshot(
	t *testing.T,
	db *sql.DB,
	expectedSequence int64,
	expectedCount int,
) {
	t.Helper()

	var sequence int64

	err := db.QueryRow(`
		SELECT collection_sequence
		FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&sequence)

	if err != nil {
		t.Fatal(err)
	}

	if sequence != expectedSequence {
		t.Fatal("incorrect retained snapshot sequence")
	}

	var count int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_resources
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expectedCount {
		t.Fatalf(
			"expected %d retained resources, got %d",
			expectedCount,
			count,
		)
	}

	assertConnectorSchemaForeignKeys(t, db)
}
func TestConnectorCollectionMigrationFreshDatabase(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	for _, table := range []string{
		"connector_collection_results",
		"connector_resource_snapshots",
		"connector_resources",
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

func TestConnectorCollectionMigrationUpgradeFromVersion15(
	t *testing.T,
) {
	dataDir := t.TempDir()

	oldDB, err := sql.Open(
		"sqlite",
		filepath.Join(dataDir, Filename),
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

	for _, migration := range migrations[:15] {
		connectorSchemaExec(t, oldDB, migration)
	}

	seedConnectorSchemaKey(t, oldDB)
	seedConnectorSchemaConfig(t, oldDB)

	connectorSchemaExec(
		t,
		oldDB,
		"PRAGMA user_version = 15",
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
		t.Fatal("collection schema upgrade failed")
	}

	var name string

	err = db.QueryRow(`
		SELECT name
		FROM connectors
		WHERE id = ?
	`,
		connectorMigrationTestID,
	).Scan(&name)

	if err != nil || name != "Test Proxmox" {
		t.Fatal("existing connector configuration changed")
	}

	var reservations int64

	err = db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil || reservations != 5 {
		t.Fatal("existing key usage accounting changed")
	}

	var count int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_collection_results
	`).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("migration fabricated collection history")
	}

	assertConnectorSchemaForeignKeys(t, db)
}
func TestConnectorCollectionMigrationClassifications(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	previous := insertConnectorCollectionResult(
		t,
		db,
		"success",
		0,
	)

	for _, classification := range []string{
		"timeout",
		"network_failure",
		"tls_verification_failure",
		"policy_denied",
		"authentication_failed",
		"authorization_denied",
		"http_status_failure",
		"invalid_response",
		"resource_limit",
		"credential_unavailable",
		"trust_unavailable",
		"internal_failure",
	} {
		sequence := insertConnectorCollectionResult(
			t,
			db,
			classification,
			nil,
		)

		if sequence <= previous {
			t.Fatal("publication sequence did not advance")
		}

		previous = sequence
	}

	assertConnectorSchemaForeignKeys(t, db)
}

func TestConnectorCollectionMigrationInvalidResults(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := insertConnectorCollectionResult(
		t,
		db,
		"success",
		1,
	)

	tests := []struct {
		name   string
		update string
	}{
		{"invalid revision", `revision = 0`},
		{"fractional revision", `revision = 1.5`},
		{"negative timestamp", `started_at = -1`},
		{"reversed timestamps", `completed_at = started_at - 1`},
		{"invalid timestamp", `completed_at = 253402300800000`},
		{"negative duration", `duration_ms = -1`},
		{"fractional duration", `duration_ms = 1.5`},
		{"duration overflow", `duration_ms = 9223372036855`},
		{"unknown classification", `classification = 'unknown'`},
		{"canceled classification", `classification = 'canceled'`},
		{"missing success count", `resource_count = NULL`},
		{"negative resource count", `resource_count = -1`},
		{"fractional resource count", `resource_count = 1.5`},
		{"excessive resource count", `resource_count = 4097`},
		{"failure with resources", `classification = 'timeout'`},
		{
			"failure with zero count",
			`classification = 'timeout', resource_count = 0`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.Exec(
				"UPDATE connector_collection_results SET "+
					tt.update+
					" WHERE sequence = ?",
				sequence,
			)

			if err == nil {
				t.Fatal("invalid collection result accepted")
			}
		})
	}
}

func TestConnectorCollectionMigrationUnknownConnector(t *testing.T) {
	db := openConnectorSchemaTestDB(t)

	_, err := db.Exec(`
		INSERT INTO connector_collection_results (
			connector_id,
			revision,
			started_at,
			completed_at,
			duration_ms,
			classification
		)
		VALUES (?, 1, ?, ?, 0, 'timeout')
	`,
		connectorMigrationTestID,
		connectorMigrationTestTimestamp,
		connectorMigrationTestTimestamp,
	)

	if err == nil {
		t.Fatal("collection without an owning connector accepted")
	}
}
func TestConnectorCollectionMigrationRejectsFailedSnapshot(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := insertConnectorCollectionResult(
		t,
		db,
		"timeout",
		nil,
	)

	_, err := db.Exec(`
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, ?)
	`,
		connectorMigrationTestID,
		sequence,
	)

	if err == nil {
		t.Fatal("failed result became a successful snapshot")
	}
}

func TestConnectorCollectionMigrationRejectsMissingResult(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	_, err := db.Exec(`
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, 999)
	`,
		connectorMigrationTestID,
	)

	if err == nil {
		t.Fatal("snapshot without collection history accepted")
	}
}

func TestConnectorCollectionMigrationRejectsCrossConnectorSnapshot(
	t *testing.T,
) {
	db := openConnectorCollectionSchemaDB(t)

	const otherID = "00000000-0000-4000-8000-000000000002"

	connectorSchemaExec(
		t,
		db,
		`
		INSERT INTO connectors (
			id,
			revision,
			name,
			type,
			address,
			port,
			interval_seconds,
			timeout_seconds,
			created_at,
			updated_at
		)
		VALUES (?, 1, 'Other Proxmox', 'proxmox',
			'192.168.1.21', 8006, 60, 15, ?, ?)
		`,
		otherID,
		connectorMigrationTestTimestamp,
		connectorMigrationTestTimestamp,
	)

	sequence := insertConnectorCollectionResult(
		t,
		db,
		"success",
		0,
	)

	_, err := db.Exec(`
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, ?)
	`,
		otherID,
		sequence,
	)

	if err == nil {
		t.Fatal("snapshot referenced another connector's result")
	}
}

func TestConnectorCollectionMigrationRejectsMixedSnapshotResources(
	t *testing.T,
) {
	db := openConnectorCollectionSchemaDB(t)

	first := seedConnectorResourceSnapshot(t, db)

	second := insertConnectorCollectionResult(
		t,
		db,
		"success",
		1,
	)

	_, err := db.Exec(`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state
		)
		VALUES (?, ?, 'node', 'pve02', 'pve02', 'online')
	`,
		connectorMigrationTestID,
		second,
	)

	if err == nil {
		t.Fatal("resource from another snapshot was accepted")
	}

	assertConnectorSnapshot(t, db, first, 1)
}

func TestConnectorCollectionMigrationDuplicateResource(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := seedConnectorResourceSnapshot(t, db)

	_, err := db.Exec(`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state
		)
		VALUES (?, ?, 'node', 'pve01', 'duplicate', 'online')
	`,
		connectorMigrationTestID,
		sequence,
	)

	if err == nil {
		t.Fatal("duplicate resource identity accepted")
	}

	assertConnectorSnapshot(t, db, sequence, 1)
}
func TestConnectorCollectionMigrationInvalidResources(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := seedConnectorResourceSnapshot(t, db)

	tests := []struct {
		name   string
		update string
	}{
		{"unknown kind", `kind = 'unsupported'`},
		{"empty external identity", `external_id = ''`},
		{"empty name", `name = ''`},
		{"invalid node state", `state = 'running'`},
		{"invalid node association", `node_id = 'other-node'`},
		{"node sharing flag", `shared_storage = 1`},
		{"negative CPU utilization", `cpu_utilization = -0.1`},
		{"excessive CPU utilization", `cpu_utilization = 1.1`},
		{"zero CPU count", `cpu_count = 0`},
		{"fractional CPU count", `cpu_count = 1.5`},
		{"negative memory usage", `memory_used_bytes = -1`},
		{"negative memory capacity", `memory_total_bytes = -1`},
		{"fractional memory usage", `memory_used_bytes = 1.5`},
		{"negative disk usage", `disk_used_bytes = -1`},
		{"negative disk capacity", `disk_total_bytes = -1`},
		{"negative uptime", `uptime_seconds = -1`},
		{"fractional uptime", `uptime_seconds = 0.5`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.Exec(
				"UPDATE connector_resources SET "+
					tt.update+
					" WHERE connector_id = ? AND kind = 'node'",
				connectorMigrationTestID,
			)

			if err == nil {
				t.Fatal("invalid resource representation accepted")
			}
		})
	}

	assertConnectorSnapshot(t, db, sequence, 1)
}

func TestConnectorCollectionMigrationOptionalMeasurements(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := insertConnectorCollectionResult(
		t,
		db,
		"success",
		1,
	)

	insertConnectorResourceSnapshot(t, db, sequence)

	const exactBytes int64 = 9007199254740993

	connectorSchemaExec(
		t,
		db,
		`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state,
			node_id,
			cpu_utilization,
			memory_total_bytes,
			uptime_seconds
		)
		VALUES (
			?, ?, 'virtual_machine', '100',
			'web-server', 'stopped', 'pve01',
			0.0, ?, 0
		)
		`,
		connectorMigrationTestID,
		sequence,
		exactBytes,
	)

	var cpu sql.NullFloat64
	var cpuCount sql.NullInt64
	var memoryUsed sql.NullInt64
	var memoryTotal sql.NullInt64
	var diskUsed sql.NullInt64
	var uptime sql.NullInt64

	err := db.QueryRow(`
		SELECT
			cpu_utilization,
			cpu_count,
			memory_used_bytes,
			memory_total_bytes,
			disk_used_bytes,
			uptime_seconds
		FROM connector_resources
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(
		&cpu,
		&cpuCount,
		&memoryUsed,
		&memoryTotal,
		&diskUsed,
		&uptime,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !cpu.Valid || cpu.Float64 != 0 {
		t.Fatal("explicit zero CPU measurement was lost")
	}

	if cpuCount.Valid || memoryUsed.Valid || diskUsed.Valid {
		t.Fatal("missing measurements became explicit values")
	}

	if !memoryTotal.Valid || memoryTotal.Int64 != exactBytes {
		t.Fatal("integer measurement precision was lost")
	}

	if !uptime.Valid || uptime.Int64 != 0 {
		t.Fatal("explicit zero uptime was lost")
	}
}

func TestConnectorCollectionMigrationStorageMeasurements(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	sequence := insertConnectorCollectionResult(
		t,
		db,
		"success",
		1,
	)

	insertConnectorResourceSnapshot(t, db, sequence)

	connectorSchemaExec(
		t,
		db,
		`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state,
			node_id,
			shared_storage,
			disk_used_bytes,
			disk_total_bytes
		)
		VALUES (
			?, ?, 'storage',
			'pve01/local-lvm',
			'local-lvm',
			'available',
			'pve01',
			0,
			53687091200,
			214748364800
		)
		`,
		connectorMigrationTestID,
		sequence,
	)

	for _, update := range []string{
		`cpu_utilization = 0`,
		`cpu_count = 1`,
		`memory_used_bytes = 0`,
		`memory_total_bytes = 1`,
		`uptime_seconds = 0`,
		`shared_storage = 2`,
		`state = 'running'`,
	} {
		_, err := db.Exec(
			"UPDATE connector_resources SET "+
				update+
				" WHERE connector_id = ?",
			connectorMigrationTestID,
		)

		if err == nil {
			t.Fatal("invalid storage measurement accepted")
		}
	}

	assertConnectorSnapshot(t, db, sequence, 1)
}
func TestConnectorCollectionMigrationFailurePreservesSnapshot(
	t *testing.T,
) {
	db := openConnectorCollectionSchemaDB(t)

	success := seedConnectorResourceSnapshot(t, db)

	for _, classification := range []string{
		"timeout",
		"network_failure",
		"authentication_failed",
		"invalid_response",
	} {
		sequence := insertConnectorCollectionResult(
			t,
			db,
			classification,
			nil,
		)

		if sequence <= success {
			t.Fatal("failure publication sequence did not advance")
		}

		assertConnectorSnapshot(t, db, success, 1)
	}
}

func TestConnectorCollectionMigrationProtectsRetainedHistory(
	t *testing.T,
) {
	db := openConnectorCollectionSchemaDB(t)

	success := seedConnectorResourceSnapshot(t, db)

	failure := insertConnectorCollectionResult(
		t,
		db,
		"timeout",
		nil,
	)

	// Unreferenced history can be pruned.
	connectorSchemaExec(
		t,
		db,
		`
		DELETE FROM connector_collection_results
		WHERE sequence = ?
		`,
		failure,
	)

	// The retained successful snapshot pins its
	// corresponding collection history record.
	_, err := db.Exec(`
		DELETE FROM connector_collection_results
		WHERE sequence = ?
	`,
		success,
	)

	if err == nil {
		t.Fatal("retained snapshot history was deleted")
	}

	assertConnectorSnapshot(t, db, success, 1)
}

func TestConnectorCollectionMigrationSnapshotReplacement(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	first := seedConnectorResourceSnapshot(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	second := insertConnectorCollectionResult(
		t,
		tx,
		"success",
		1,
	)

	connectorSchemaExec(
		t,
		tx,
		`
		DELETE FROM connector_resource_snapshots
		WHERE connector_id = ?
		`,
		connectorMigrationTestID,
	)

	insertConnectorResourceSnapshot(t, tx, second)

	connectorSchemaExec(
		t,
		tx,
		`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state
		)
		VALUES (?, ?, 'node', 'pve02', 'pve02', 'online')
		`,
		connectorMigrationTestID,
		second,
	)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertConnectorSnapshot(t, db, second, 1)

	var resourceID string

	err = db.QueryRow(`
		SELECT external_id
		FROM connector_resources
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&resourceID)

	if err != nil || resourceID != "pve02" {
		t.Fatal("old resource survived snapshot replacement")
	}

	// The previously pinned result may now be pruned.
	connectorSchemaExec(
		t,
		db,
		`
		DELETE FROM connector_collection_results
		WHERE sequence = ?
		`,
		first,
	)
}

func TestConnectorCollectionMigrationEmptySnapshot(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	seedConnectorResourceSnapshot(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	empty := insertConnectorCollectionResult(
		t,
		tx,
		"success",
		0,
	)

	connectorSchemaExec(
		t,
		tx,
		`
		DELETE FROM connector_resource_snapshots
		WHERE connector_id = ?
		`,
		connectorMigrationTestID,
	)

	insertConnectorResourceSnapshot(t, tx, empty)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertConnectorSnapshot(t, db, empty, 0)
}
func TestConnectorCollectionMigrationSnapshotRollback(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	first := seedConnectorResourceSnapshot(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	second := insertConnectorCollectionResult(
		t,
		tx,
		"success",
		1,
	)

	connectorSchemaExec(
		t,
		tx,
		`
		DELETE FROM connector_resource_snapshots
		WHERE connector_id = ?
		`,
		connectorMigrationTestID,
	)

	insertConnectorResourceSnapshot(t, tx, second)

	// Simulate invalid data encountered during
	// replacement of the previous snapshot.
	_, err = tx.Exec(`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state
		)
		VALUES (?, ?, 'node', 'pve02', '', 'online')
	`,
		connectorMigrationTestID,
		second,
	)

	if err == nil {
		t.Fatal("invalid replacement resource accepted")
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	assertConnectorSnapshot(t, db, first, 1)

	var count int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_collection_results
		WHERE connector_id = ?
	`,
		connectorMigrationTestID,
	).Scan(&count)

	if err != nil || count != 1 {
		t.Fatal("rolled-back collection remained in history")
	}
}

func TestConnectorCollectionMigrationConnectorDeletion(t *testing.T) {
	db := openConnectorCollectionSchemaDB(t)

	seedConnectorResourceSnapshot(t, db)

	insertConnectorCollectionResult(
		t,
		db,
		"timeout",
		nil,
	)

	connectorSchemaExec(
		t,
		db,
		`
		DELETE FROM connectors
		WHERE id = ?
		`,
		connectorMigrationTestID,
	)

	for _, table := range []string{
		"connector_collection_results",
		"connector_resource_snapshots",
		"connector_resources",
	} {
		var count int

		err := db.QueryRow(
			"SELECT COUNT(*) FROM " + table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatalf("connector deletion left records in %s", table)
		}
	}

	assertConnectorSchemaForeignKeys(t, db)
}
