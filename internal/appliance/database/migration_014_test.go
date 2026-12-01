package database

import (
	"context"
	"database/sql"
	"testing"
)

const monitoringAuditTestEventID = "dddddddddddddddddddddddddddddddd"

const monitoringAuditTestEnrollmentEventID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

const monitoringAuditTestEnrollmentID = "ffffffffffffffffffffffffffffffff"

const monitoringAuditInsertSQL = `
	INSERT INTO audit_events (
		id,
		occurred_at,
		event_type,
		actor_kind,
		actor_id,
		target_kind,
		target_id,
		outcome
	)
	VALUES (
		?,
		1800000000000,
		'monitoring.check.created',
		'administrator',
		?,
		'monitoring_check',
		?,
		'success'
	)
`

// createMonitoringAuditVersionThirteenDatabase
// constructs the immediately preceding database
// schema with existing audit and monitoring records.
func createMonitoringAuditVersionThirteenDatabase(
	t *testing.T,
	dir string,
) {
	t.Helper()

	db, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for i := 0; i < 13; i++ {
		inventoryExec(t, db, migrations[i])
	}

	inventoryExec(
		t,
		db,
		auditMigrationInsertSQL,
		auditMigrationTestID,
		adminMigrationTestID,
	)

	inventoryExec(t, db, `
		INSERT INTO audit_events (
			id,
			occurred_at,
			event_type,
			actor_kind,
			actor_id,
			target_kind,
			target_id,
			outcome
		)
		VALUES (
			?,
			1800000000000,
			'enrollment.approved',
			'administrator',
			?,
			'enrollment_request',
			?,
			'success'
		)
	`,
		monitoringAuditTestEnrollmentEventID,
		adminMigrationTestID,
		monitoringAuditTestEnrollmentID,
	)

	insertMonitoringTestCheck(t, db)

	insertMonitoringTestResult(
		t,
		db,
		monitoringTestResultID,
		monitoringTestCheckID,
		1,
	)

	inventoryExec(
		t,
		db,
		"PRAGMA user_version = 13",
	)

	assertInventorySchemaVersion(t, db, 13)
}

func assertMonitoringAuditPreservedRecords(
	t *testing.T,
	db *sql.DB,
) {
	t.Helper()

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND occurred_at = 1800000000000
		  AND event_type = 'admin.created'
		  AND actor_kind = 'local_operator'
		  AND actor_id IS NULL
		  AND target_kind = 'administrator'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		auditMigrationTestID,
		adminMigrationTestID,
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND occurred_at = 1800000000000
		  AND event_type = 'enrollment.approved'
		  AND actor_kind = 'administrator'
		  AND actor_id = ?
		  AND target_kind = 'enrollment_request'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		monitoringAuditTestEnrollmentEventID,
		adminMigrationTestID,
		monitoringAuditTestEnrollmentID,
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM monitoring_checks
		WHERE id = ?
		  AND revision = 1
		  AND enabled = 1
		  AND address = '192.168.1.10'
	`, monitoringTestCheckID)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE id = ?
		  AND check_id = ?
		  AND revision = 1
		  AND classification = 'success'
		  AND http_status = 200
	`,
		monitoringTestResultID,
		monitoringTestCheckID,
	)
}

func TestMonitoringAuditMigrationFreshInstallation(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	assertInventorySchemaVersion(
		t,
		db,
		len(migrations),
	)

	inventoryAssertCount(t, db, 8, `
		SELECT COUNT(*)
		FROM pragma_table_info('audit_events')
	`)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM pragma_index_list('audit_events')
		WHERE name IN (
			'idx_audit_events_occurred_at',
			'idx_audit_events_target'
		)
	`)

	// Historical audit identities must not acquire
	// foreign keys to current monitoring resources.
	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM pragma_foreign_key_list('audit_events')
	`)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*) FROM audit_events
	`)

	inventoryExec(
		t,
		db,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND event_type = 'monitoring.check.created'
		  AND target_kind = 'monitoring_check'
		  AND target_id = ?
	`,
		monitoringAuditTestEventID,
		monitoringTestCheckID,
	)
}

func TestMonitoringAuditMigrationUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	createMonitoringAuditVersionThirteenDatabase(
		t,
		dir,
	)

	db, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	assertInventorySchemaVersion(
		t,
		db,
		len(migrations),
	)

	assertMonitoringAuditPreservedRecords(
		t,
		db,
	)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*) FROM audit_events
	`)

	inventoryAssertCount(t, db, 2, `
		SELECT COUNT(*)
		FROM pragma_index_list('audit_events')
		WHERE name IN (
			'idx_audit_events_occurred_at',
			'idx_audit_events_target'
		)
	`)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE name = 'audit_events_new'
	`)

	inventoryExec(
		t,
		db,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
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
		t,
		reopened,
		len(migrations),
	)

	assertMonitoringAuditPreservedRecords(
		t,
		reopened,
	)

	inventoryAssertCount(t, reopened, 3, `
		SELECT COUNT(*) FROM audit_events
	`)
}

func TestMonitoringAuditMigrationTargetConstraints(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	inventoryExec(
		t,
		db,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
	)

	tests := []struct {
		name  string
		value any
	}{
		{"null target", nil},
		{"empty target", ""},
		{"malformed identity", "invalid"},
		{
			"uppercase identity",
			"AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
		},
		{
			"incorrect UUID version",
			"00000000-0000-1000-8000-000000000001",
		},
		{
			"incorrect UUID variant",
			"00000000-0000-4000-0000-000000000001",
		},
		{
			"session identity",
			"11111111111111111111111111111111",
		},
		{
			"binary UUID",
			[]byte(monitoringTestCheckID),
		},
		{
			"trailing whitespace",
			monitoringTestCheckID + " ",
		},
		{
			"embedded null",
			monitoringTestCheckID + "\x00",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inventoryAssertConstraint(
				t,
				db,
				`UPDATE audit_events
				 SET target_id = ?
				 WHERE id = ?`,
				tt.value,
				monitoringAuditTestEventID,
			)
		})
	}

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND target_kind = 'monitoring_check'
		  AND target_id = ?
	`,
		monitoringAuditTestEventID,
		monitoringTestCheckID,
	)
}

func TestMonitoringAuditMigrationPreservesDeletedTargets(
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

	inventoryExec(
		t,
		db,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
	)

	inventoryExec(t, db, `
		DELETE FROM monitoring_checks
		WHERE id = ?
	`, monitoringTestCheckID)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_checks
		WHERE id = ?
	`, monitoringTestCheckID)

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
	`, monitoringTestCheckID)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE target_kind = 'monitoring_check'
		  AND target_id = ?
	`, monitoringTestCheckID)
}

func TestMonitoringAuditMigrationRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	createMonitoringAuditVersionThirteenDatabase(
		t,
		dir,
	)

	oldDB, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer oldDB.Close()

	// Force migration 014 to fail during final
	// index reconstruction, after the original
	// audit table would otherwise be replaced.
	inventoryExec(t, oldDB, `
		DROP INDEX idx_audit_events_target
	`)

	inventoryExec(t, oldDB, `
		CREATE INDEX idx_audit_events_target
		ON monitoring_checks(id)
	`)

	if err := oldDB.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(ctx, dir)

	if err == nil {
		db.Close()
		t.Fatal("expected monitoring audit migration failure")
	}

	reopened, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	assertInventorySchemaVersion(
		t,
		reopened,
		13,
	)

	assertMonitoringAuditPreservedRecords(
		t,
		reopened,
	)

	inventoryAssertCount(t, reopened, 0, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE name = 'audit_events_new'
	`)

	inventoryAssertCount(t, reopened, 2, `
		SELECT COUNT(*) FROM audit_events
	`)

	// The original version 13 target constraint
	// must remain intact after rollback.
	inventoryAssertConstraint(
		t,
		reopened,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
	)

	// Remove the conflicting index and restore the
	// original version 13 audit index.
	inventoryExec(t, reopened, `
		DROP INDEX idx_audit_events_target
	`)

	inventoryExec(t, reopened, `
		CREATE INDEX idx_audit_events_target
		ON audit_events(
			target_kind,
			target_id,
			occurred_at,
			id
		)
	`)

	if err := migrate(ctx, reopened); err != nil {
		t.Fatal(err)
	}

	assertInventorySchemaVersion(
		t,
		reopened,
		len(migrations),
	)

	assertMonitoringAuditPreservedRecords(
		t,
		reopened,
	)

	inventoryExec(
		t,
		reopened,
		monitoringAuditInsertSQL,
		monitoringAuditTestEventID,
		adminMigrationTestID,
		monitoringTestCheckID,
	)
}
