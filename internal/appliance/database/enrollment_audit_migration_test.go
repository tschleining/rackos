package database

import (
	"context"
	"testing"
)

func TestEnrollmentAuditMigrationUpgrade(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	oldDB, err := openRawExistingTestDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer oldDB.Close()

	for i := 0; i < 10; i++ {
		if _, err := oldDB.ExecContext(
			ctx, migrations[i],
		); err != nil {
			t.Fatalf(
				"apply migration %d: %v",
				i+1,
				err,
			)
		}
	}

	_, err = oldDB.ExecContext(
		ctx,
		auditMigrationInsertSQL,
		auditMigrationTestID,
		adminMigrationTestID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := oldDB.ExecContext(
		ctx,
		"PRAGMA user_version = 10",
	); err != nil {
		t.Fatal(err)
	}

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
		FROM audit_events
		WHERE id = ?
		  AND occurred_at = 1800000000000
		  AND event_type = 'admin.created'
		  AND actor_kind = 'local_operator'
		  AND actor_id IS NULL
		  AND target_kind = 'administrator'
		  AND target_id = ?
		  AND outcome = 'success'
	`, auditMigrationTestID, adminMigrationTestID)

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

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*) FROM audit_events
	`)
}

func TestEnrollmentAuditTargetConstraints(t *testing.T) {
	db := openInventoryTestDB(t)

	const eventID = "11111111111111111111111111111111"

	const requestID = "22222222222222222222222222222222"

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
	`, eventID, adminMigrationTestID, requestID)

	for _, invalid := range []any{
		nil,
		"",
		"invalid",
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		[]byte(requestID),
		adminMigrationTestID,
	} {
		inventoryAssertConstraint(t, db, `
			UPDATE audit_events
			SET target_id = ?
			WHERE id = ?
		`, invalid, eventID)
	}

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE id = ?
		  AND target_kind = 'enrollment_request'
		  AND target_id = ?
	`, eventID, requestID)
}
