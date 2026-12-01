package audit

import (
	"context"
	"errors"
	"testing"
	"time"
)

const testMonitoringAuditCheckID = "e2a104d8-9c72-4b31-8fa2-63001b24c9e8"

func TestAuditMonitoringChanges(t *testing.T) {
	ctx := context.Background()
	db := openAuditTestDatabase(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	repository := NewTxRepository(tx)

	now := time.UnixMilli(
		1800000000000,
	).UTC()

	repository.now = func() time.Time {
		return now
	}

	events := []EventType{
		EventMonitoringCheckCreated,
		EventMonitoringCheckUpdated,
		EventMonitoringCheckEnabled,
		EventMonitoringCheckDisabled,
		EventMonitoringCheckDeleted,
	}

	for _, event := range events {
		if err := repository.RecordMonitoringChange(
			ctx,
			event,
			testAdministratorID,
			testMonitoringAuditCheckID,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(
		t,
		db,
		len(events),
	)

	for _, event := range events {
		var count int

		err := db.QueryRowContext(
			ctx,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE occurred_at = ?
			   AND event_type = ?
			   AND actor_kind = 'administrator'
			   AND actor_id = ?
			   AND target_kind = 'monitoring_check'
			   AND target_id = ?
			   AND outcome = 'success'`,
			now.UnixMilli(),
			string(event),
			testAdministratorID,
			testMonitoringAuditCheckID,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 1 {
			t.Fatalf(
				"incorrect audit metadata for %s",
				event,
			)
		}
	}

	var distinct int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(DISTINCT id)
		 FROM audit_events`,
	).Scan(&distinct)

	if err != nil {
		t.Fatal(err)
	}

	if distinct != len(events) {
		t.Fatal("monitoring audit identities were reused")
	}
}

func TestAuditMonitoringChangeRollback(t *testing.T) {
	ctx := context.Background()
	db := openAuditTestDatabase(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	err = NewTxRepository(tx).
		RecordMonitoringChange(
			ctx,
			EventMonitoringCheckCreated,
			testAdministratorID,
			testMonitoringAuditCheckID,
		)

	if err != nil {
		t.Fatal(err)
	}

	var count int

	err = tx.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'monitoring_check'
		   AND target_id = ?`,
		testMonitoringAuditCheckID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("audit event missing from caller transaction")
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, 0)
}

func TestAuditMonitoringChangeRejectsInvalid(
	t *testing.T,
) {
	ctx := context.Background()
	db := openAuditTestDatabase(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	repository := NewTxRepository(tx)

	tests := []struct {
		name    string
		event   EventType
		actorID string
		checkID string
	}{
		{
			name:    "empty event",
			event:   "",
			actorID: testAdministratorID,
			checkID: testMonitoringAuditCheckID,
		},
		{
			name:    "unsupported event",
			event:   "monitoring.check.executed",
			actorID: testAdministratorID,
			checkID: testMonitoringAuditCheckID,
		},
		{
			name:    "unrelated administrative event",
			event:   EventAdminCreated,
			actorID: testAdministratorID,
			checkID: testMonitoringAuditCheckID,
		},
		{
			name:    "missing administrator",
			event:   EventMonitoringCheckCreated,
			checkID: testMonitoringAuditCheckID,
		},
		{
			name:    "invalid administrator",
			event:   EventMonitoringCheckCreated,
			actorID: "invalid",
			checkID: testMonitoringAuditCheckID,
		},
		{
			name:    "missing monitoring identity",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
		},
		{
			name:    "invalid monitoring identity",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
			checkID: "invalid",
		},
		{
			name:    "uppercase monitoring identity",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
			checkID: "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
		},
		{
			name:    "incorrect monitoring UUID version",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
			checkID: "00000000-0000-1000-8000-000000000001",
		},
		{
			name:    "incorrect monitoring UUID variant",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
			checkID: "00000000-0000-4000-0000-000000000001",
		},
		{
			name:    "session identity",
			event:   EventMonitoringCheckCreated,
			actorID: testAdministratorID,
			checkID: "11111111111111111111111111111111",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := repository.RecordMonitoringChange(
				ctx,
				tt.event,
				tt.actorID,
				tt.checkID,
			)

			if !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf(
					"expected invalid audit event, got %v",
					err,
				)
			}
		})
	}

	repository.now = func() time.Time {
		return time.UnixMilli(0)
	}

	err = repository.RecordMonitoringChange(
		ctx,
		EventMonitoringCheckCreated,
		testAdministratorID,
		testMonitoringAuditCheckID,
	)

	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatalf(
			"expected invalid audit timestamp, got %v",
			err,
		)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, 0)
}

func TestAuditMonitoringChangeRequiresTransaction(
	t *testing.T,
) {
	repository := NewTxRepository(nil)

	err := repository.RecordMonitoringChange(
		context.Background(),
		EventMonitoringCheckCreated,
		testAdministratorID,
		testMonitoringAuditCheckID,
	)

	if !errors.Is(err, ErrTransactionRequired) {
		t.Fatalf(
			"expected transaction requirement, got %v",
			err,
		)
	}
}

func TestAuditMonitoringChangeCanceledContext(
	t *testing.T,
) {
	db := openAuditTestDatabase(t)

	tx, err := db.BeginTx(
		context.Background(),
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	err = NewTxRepository(tx).
		RecordMonitoringChange(
			ctx,
			EventMonitoringCheckCreated,
			testAdministratorID,
			testMonitoringAuditCheckID,
		)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf(
			"expected context cancellation, got %v",
			err,
		)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, 0)
}
