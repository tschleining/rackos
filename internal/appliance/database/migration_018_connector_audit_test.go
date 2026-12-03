package database

import (
	"context"
	"testing"
)

const (
	connectorAuditMigrationEventID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	connectorAuditMigrationExistingEventID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	connectorAuditMigrationAdministratorID = "00000000-0000-4000-8000-000000000001"

	connectorAuditMigrationTargetID = "00000000-0000-4000-8000-000000000002"
)

const connectorAuditMigrationInsertSQL = `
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
		'connector.created',
		'administrator',
		?,
		'connector',
		?,
		'success'
	)
`

// An existing monitoring audit event verifies that
// migration 018 preserves historical audit targets.
const connectorAuditMigrationExistingInsertSQL = `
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

func createConnectorAuditVersionSeventeenDatabase(
	t *testing.T,
	dir string,
) {
	t.Helper()

	db, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	db.SetMaxOpenConns(1)

	inventoryExec(
		t,
		db,
		"PRAGMA foreign_keys = ON",
	)

	for i := 0; i < 17; i++ {
		inventoryExec(t, db, migrations[i])
	}

	inventoryExec(
		t,
		db,
		"PRAGMA user_version = 17",
	)

	inventoryExec(
		t,
		db,
		connectorAuditMigrationExistingInsertSQL,
		connectorAuditMigrationExistingEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	assertInventorySchemaVersion(t, db, 17)
}

func TestConnectorAuditMigrationFreshInstallation(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	assertInventorySchemaVersion(
		t,
		db,
		len(migrations),
	)

	inventoryExec(
		t,
		db,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND occurred_at = 1800000000000
		  AND event_type = 'connector.created'
		  AND actor_kind = 'administrator'
		  AND actor_id = ?
		  AND target_kind = 'connector'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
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

	inventoryAssertCount(t, db, 0, `
		SELECT COUNT(*)
		FROM pragma_foreign_key_list('audit_events')
	`)
}

func TestConnectorAuditMigrationTargetConstraints(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	inventoryExec(
		t,
		db,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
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
			[]byte(connectorAuditMigrationTargetID),
		},
		{
			"trailing whitespace",
			connectorAuditMigrationTargetID + " ",
		},
		{
			"embedded null",
			connectorAuditMigrationTargetID + "\x00",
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
				connectorAuditMigrationEventID,
			)
		})
	}

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND target_kind = 'connector'
		  AND target_id = ?
	`,
		connectorAuditMigrationEventID,
		connectorAuditMigrationTargetID,
	)
}

func TestConnectorAuditMigrationUpgrade(
	t *testing.T,
) {
	ctx := context.Background()
	dir := t.TempDir()

	createConnectorAuditVersionSeventeenDatabase(
		t,
		dir,
	)

	db, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Connector audit targets must not be accepted
	// by the preceding schema.
	inventoryAssertConstraint(
		t,
		db,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()

	assertInventorySchemaVersion(
		t,
		upgraded,
		len(migrations),
	)

	// Existing audit metadata must remain intact.
	inventoryAssertCount(t, upgraded, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND occurred_at = 1800000000000
		  AND event_type = 'monitoring.check.created'
		  AND actor_kind = 'administrator'
		  AND actor_id = ?
		  AND target_kind = 'monitoring_check'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		connectorAuditMigrationExistingEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	inventoryAssertCount(t, upgraded, 1, `
		SELECT COUNT(*) FROM audit_events
	`)

	// Audit migration must not initialize
	// connector credential encryption.
	inventoryAssertCount(t, upgraded, 1, `
		SELECT COUNT(*)
		FROM connector_key_initialization
		WHERE id = 1 AND started = 0
	`)

	inventoryAssertCount(t, upgraded, 0, `
		SELECT COUNT(*)
		FROM connector_key_metadata
	`)

	inventoryExec(
		t,
		upgraded,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	inventoryAssertCount(t, upgraded, 2, `
		SELECT COUNT(*) FROM audit_events
	`)

	inventoryAssertCount(t, upgraded, 0, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE name = 'audit_events_new'
	`)

	if err := upgraded.Close(); err != nil {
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

	inventoryAssertCount(t, reopened, 2, `
		SELECT COUNT(*) FROM audit_events
	`)
}

func TestConnectorAuditMigrationRollback(
	t *testing.T,
) {
	ctx := context.Background()
	dir := t.TempDir()

	createConnectorAuditVersionSeventeenDatabase(
		t,
		dir,
	)

	db, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Force migration failure during final
	// audit index reconstruction.
	inventoryExec(t, db, `
		DROP INDEX idx_audit_events_target
	`)

	inventoryExec(t, db, `
		CREATE INDEX idx_audit_events_target
		ON connectors(id)
	`)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	failed, err := Open(ctx, dir)

	if err == nil {
		failed.Close()
		t.Fatal("expected connector audit migration failure")
	}

	reopened, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	assertInventorySchemaVersion(
		t,
		reopened,
		17,
	)

	inventoryAssertCount(t, reopened, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND event_type = 'monitoring.check.created'
		  AND target_kind = 'monitoring_check'
		  AND target_id = ?
	`,
		connectorAuditMigrationExistingEventID,
		connectorAuditMigrationTargetID,
	)

	inventoryAssertCount(t, reopened, 0, `
		SELECT COUNT(*)
		FROM sqlite_master
		WHERE name = 'audit_events_new'
	`)

	// The original schema constraint must
	// remain intact following rollback.
	inventoryAssertConstraint(
		t,
		reopened,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	// Repair the deliberately conflicting index.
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

	inventoryExec(
		t,
		reopened,
		connectorAuditMigrationInsertSQL,
		connectorAuditMigrationEventID,
		connectorAuditMigrationAdministratorID,
		connectorAuditMigrationTargetID,
	)

	inventoryAssertCount(t, reopened, 2, `
		SELECT COUNT(*) FROM audit_events
	`)
}
