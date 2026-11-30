package database

import (
	"context"
	"database/sql"
	"testing"
)

const (
	monitoringTestCheckID = "00000000-0000-4000-8000-000000000001"

	monitoringTestResultID = "00000000-0000-4000-8000-000000000002"

	monitoringTestSecondResultID = "00000000-0000-4000-8000-000000000003"

	monitoringTestTimestamp int64 = 1800000000000
)

func insertMonitoringTestCheck(
	t *testing.T,
	db *sql.DB,
) {
	t.Helper()

	inventoryExec(t, db, `
		INSERT INTO monitoring_checks (
			id,
			revision,
			name,
			type,
			address,
			port,
			path,
			server_name,
			interval_seconds,
			timeout_seconds,
			enabled,
			created_at,
			updated_at
		) VALUES (
			?,
			1,
			'Test infrastructure',
			'https',
			'192.168.1.10',
			443,
			'/health',
			'nas.home.arpa',
			60,
			5,
			1,
			?,
			?
		)
	`,
		monitoringTestCheckID,
		monitoringTestTimestamp,
		monitoringTestTimestamp,
	)
}

func insertMonitoringTestResult(
	t *testing.T,
	db *sql.DB,
	id string,
	checkID string,
	revision int64,
) {
	t.Helper()

	inventoryExec(t, db, `
		INSERT INTO monitoring_results (
			id,
			check_id,
			revision,
			started_at,
			completed_at,
			duration_millis,
			classification,
			http_status
		) VALUES (?, ?, ?, ?, ?, 100, 'success', 200)
	`,
		id,
		checkID,
		revision,
		monitoringTestTimestamp,
		monitoringTestTimestamp+100,
	)
}

func TestMonitoringMigrationFreshInstallation(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	assertInventorySchemaVersion(
		t, db, len(migrations),
	)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE type = 'table'
		  AND name IN (
			'monitoring_checks',
			'monitoring_results'
		  )
	`)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM pragma_table_list
		WHERE name IN (
			'monitoring_checks',
			'monitoring_results'
		)
		  AND strict = 1
	`)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE type = 'index'
		  AND name IN (
			'idx_monitoring_results_history',
			'idx_monitoring_results_revision'
		  )
	`)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_checks
	`)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_results
	`)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM pragma_foreign_key_list('monitoring_results')
		WHERE "table" = 'monitoring_checks'
		  AND "from" = 'check_id'
		  AND "to" = 'id'
		  AND on_delete = 'CASCADE'
	`)
}

func createMonitoringVersionTwelveDatabase(
	t *testing.T,
	dir string,
) {
	t.Helper()

	db, err := openRawExistingTestDatabase(dir)

	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	for i := 0; i < 12; i++ {
		inventoryExec(t, db, migrations[i])
	}

	inventoryExec(t, db, `
		PRAGMA user_version = 12
	`)
}

func TestMonitoringMigrationUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	createMonitoringVersionTwelveDatabase(t, dir)

	oldDB, err := openRawExistingTestDatabase(dir)

	if err != nil {
		t.Fatal(err)
	}

	defer oldDB.Close()

	const deviceID = "00000000-0000-4000-8000-000000000010"

	insertInventoryTestDevice(t, oldDB, deviceID)
	insertInventoryTestSnapshot(t, oldDB, deviceID)

	inventoryExec(t, oldDB, `
		INSERT INTO appliance_metadata (
			key,
			value
		) VALUES (
			'monitoring-upgrade-test',
			'preserved'
		)
	`)

	inventoryExec(t, oldDB, `
		UPDATE enrollment_clock
		SET high_water = ?
		WHERE id = 1
	`, monitoringTestTimestamp)

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	assertInventorySchemaVersion(
		t, db, len(migrations),
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM devices
		WHERE id = ?
	`, deviceID)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM device_inventory
		WHERE device_id = ?
	`, deviceID)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM appliance_metadata
		WHERE key = 'monitoring-upgrade-test'
		  AND value = 'preserved'
	`)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM enrollment_clock
		WHERE id = 1
		  AND high_water = ?
	`, monitoringTestTimestamp)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_checks
	`)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_results
	`)

	// Verify that monitoring data survives reopening.
	insertMonitoringTestCheck(t, db)

	insertMonitoringTestResult(
		t,
		db,
		monitoringTestResultID,
		monitoringTestCheckID,
		1,
	)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer reopened.Close()

	assertInventorySchemaVersion(
		t, reopened, len(migrations),
	)

	inventoryAssertCount(t, reopened, 1, `
		SELECT COUNT(*)
		FROM monitoring_checks
		WHERE id = ?
		  AND revision = 1
	`, monitoringTestCheckID)

	inventoryAssertCount(t, reopened, 1, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE id = ?
		  AND check_id = ?
		  AND classification = 'success'
		  AND http_status = 200
	`,
		monitoringTestResultID,
		monitoringTestCheckID,
	)
}

func TestMonitoringCheckConstraints(t *testing.T) {
	db := openInventoryTestDB(t)

	insertMonitoringTestCheck(t, db)

	tests := []struct {
		name  string
		query string
	}{
		{"invalid identity", "id = 'invalid'"},
		{"invalid revision", "revision = 0"},
		{"empty name", "name = ''"},
		{"invalid type", "type = 'icmp'"},
		{"invalid address", "address = 'hostname'"},
		{"zero port", "port = 0"},
		{"oversized port", "port = 65536"},
		{"relative path", "path = 'health'"},
		{"empty HTTPS path", "path = ''"},
		{"short interval", "interval_seconds = 29"},
		{"long interval", "interval_seconds = 86401"},
		{"fractional interval", "interval_seconds = 60.5"},
		{"zero timeout", "timeout_seconds = 0"},
		{"long timeout", "timeout_seconds = 11"},
		{"invalid enabled", "enabled = 2"},
		{"invalid timestamp", "created_at = 0"},
		{"timestamp regression", "updated_at = created_at - 1"},
		{"TCP with HTTP settings", "type = 'tcp'"},
		{"HTTP with TLS settings", "type = 'http'"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventoryAssertConstraint(
				t,
				db,
				"UPDATE monitoring_checks SET "+
					tc.query+
					" WHERE id = ?",
				monitoringTestCheckID,
			)
		})
	}

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM monitoring_checks
		WHERE id = ?
		  AND revision = 1
		  AND type = 'https'
		  AND enabled = 1
	`, monitoringTestCheckID)
}

func TestMonitoringResultConstraints(t *testing.T) {
	db := openInventoryTestDB(t)

	insertMonitoringTestCheck(t, db)

	insertMonitoringTestResult(
		t,
		db,
		monitoringTestResultID,
		monitoringTestCheckID,
		1,
	)

	tests := []struct {
		name  string
		query string
	}{
		{"invalid identity", "id = 'invalid'"},
		{"invalid revision", "revision = 0"},
		{"invalid start", "started_at = 0"},
		{"completion before start", "completed_at = started_at - 1"},
		{"negative duration", "duration_millis = -1"},
		{"invalid classification", "classification = 'other'"},
		{"invalid HTTP status", "http_status = 600"},
		{"invalid success status", "http_status = 404"},
		{"timeout with status", "classification = 'timeout'"},
		{
			"HTTP failure with success status",
			"classification = 'http_status_failure'",
		},
		{
			"HTTP failure without status",
			"classification = 'http_status_failure', http_status = NULL",
		},
		{
			"unknown parent check",
			"check_id = '00000000-0000-4000-8000-000000000099'",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inventoryAssertConstraint(
				t,
				db,
				"UPDATE monitoring_results SET "+
					tc.query+
					" WHERE id = ?",
				monitoringTestResultID,
			)
		})
	}

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE id = ?
		  AND classification = 'success'
		  AND http_status = 200
	`, monitoringTestResultID)
}

func TestMonitoringResultHistoryAndCascade(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	insertMonitoringTestCheck(t, db)

	insertMonitoringTestResult(
		t,
		db,
		monitoringTestResultID,
		monitoringTestCheckID,
		1,
	)

	inventoryExec(t, db, `
		UPDATE monitoring_checks
		SET revision = 2,
		    updated_at = updated_at + 1000
		WHERE id = ?
	`, monitoringTestCheckID)

	insertMonitoringTestResult(
		t,
		db,
		monitoringTestSecondResultID,
		monitoringTestCheckID,
		2,
	)

	// Both configuration revisions retain history.
	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
	`, monitoringTestCheckID)

	var latestID string

	err := db.QueryRow(`
		SELECT r.id
		FROM monitoring_results AS r
		JOIN monitoring_checks AS c
		  ON c.id = r.check_id
		 AND c.revision = r.revision
		WHERE c.id = ?
		ORDER BY r.sequence DESC
		LIMIT 1
	`, monitoringTestCheckID).Scan(&latestID)

	if err != nil {
		t.Fatal(err)
	}

	if latestID != monitoringTestSecondResultID {
		t.Fatal("incorrect latest applicable result")
	}

	inventoryExec(t, db, `
		DELETE FROM monitoring_checks
		WHERE id = ?
	`, monitoringTestCheckID)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
	`, monitoringTestCheckID)
}

func TestMonitoringMigrationRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	createMonitoringVersionTwelveDatabase(t, dir)

	oldDB, err := openRawExistingTestDatabase(dir)

	if err != nil {
		t.Fatal(err)
	}

	defer oldDB.Close()

	// Simulate a conflicting database object that
	// causes migration 013 to fail partway through.
	inventoryExec(t, oldDB, `
		CREATE TABLE monitoring_results (
			conflict_marker TEXT NOT NULL
		)
	`)

	inventoryExec(t, oldDB, `
		INSERT INTO monitoring_results
		VALUES ('preserved')
	`)

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, dir)

	if err == nil {
		db.Close()
		t.Fatal("expected monitoring migration failure")
	}

	reopened, err := openRawExistingTestDatabase(dir)

	if err != nil {
		t.Fatal(err)
	}

	defer reopened.Close()

	assertInventorySchemaVersion(t, reopened, 12)

	// The partially created table must be rolled back.
	inventoryAssertCount(t, reopened, 0, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE name = 'monitoring_checks'
	`)

	// Preexisting data must remain unchanged.
	inventoryAssertCount(t, reopened, 1, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE conflict_marker = 'preserved'
	`)
}
