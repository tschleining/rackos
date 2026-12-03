package audit

import (
	"context"
	"errors"
	"testing"
	"time"
)

const testConnectorAuditID = "00000000-0000-4000-8000-000000000001"

func TestAuditConnectorChanges(t *testing.T) {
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
		EventConnectorCreated,
		EventConnectorUpdated,
		EventConnectorEnabled,
		EventConnectorDisabled,
		EventConnectorCredentialsProvisioned,
		EventConnectorCredentialsReplaced,
		EventConnectorCredentialsRemoved,
		EventConnectorDeleted,
	}

	for _, event := range events {
		if err := repository.RecordConnectorChange(
			ctx,
			event,
			testAdministratorID,
			testConnectorAuditID,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, len(events))

	for _, event := range events {
		var count int

		err := db.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM audit_events
			WHERE occurred_at = ?
			  AND event_type = ?
			  AND actor_kind = 'administrator'
			  AND actor_id = ?
			  AND target_kind = 'connector'
			  AND target_id = ?
			  AND outcome = 'success'
		`,
			now.UnixMilli(),
			string(event),
			testAdministratorID,
			testConnectorAuditID,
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

	err = db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT id)
		FROM audit_events
	`).Scan(&distinct)

	if err != nil {
		t.Fatal(err)
	}

	if distinct != len(events) {
		t.Fatal("connector audit identities were reused")
	}
}
func TestAuditConnectorChangeRollback(t *testing.T) {
	ctx := context.Background()
	db := openAuditTestDatabase(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	repository := NewTxRepository(tx)

	err = repository.RecordConnectorChange(
		ctx,
		EventConnectorCredentialsReplaced,
		testAdministratorID,
		testConnectorAuditID,
	)
	if err != nil {
		t.Fatal(err)
	}

	var count int

	err = tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM audit_events
		WHERE target_kind = 'connector'
		  AND target_id = ?
	`, testConnectorAuditID).Scan(&count)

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
func TestAuditConnectorChangeRejectsInvalid(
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
		name     string
		event    EventType
		actorID  string
		targetID string
	}{
		{
			"empty event",
			"",
			testAdministratorID,
			testConnectorAuditID,
		},
		{
			"unsupported event",
			"connector.executed",
			testAdministratorID,
			testConnectorAuditID,
		},
		{
			"unrelated event",
			EventAdminCreated,
			testAdministratorID,
			testConnectorAuditID,
		},
		{
			"missing administrator",
			EventConnectorCreated,
			"",
			testConnectorAuditID,
		},
		{
			"invalid administrator",
			EventConnectorCreated,
			"invalid",
			testConnectorAuditID,
		},
		{
			"missing connector",
			EventConnectorCreated,
			testAdministratorID,
			"",
		},
		{
			"malformed connector",
			EventConnectorCreated,
			testAdministratorID,
			"invalid",
		},
		{
			"uppercase connector",
			EventConnectorCreated,
			testAdministratorID,
			"AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
		},
		{
			"incorrect UUID version",
			EventConnectorCreated,
			testAdministratorID,
			"00000000-0000-1000-8000-000000000001",
		},
		{
			"incorrect UUID variant",
			EventConnectorCreated,
			testAdministratorID,
			"00000000-0000-4000-0000-000000000001",
		},
		{
			"session identity",
			EventConnectorCreated,
			testAdministratorID,
			"11111111111111111111111111111111",
		},
		{
			"trailing whitespace",
			EventConnectorCreated,
			testAdministratorID,
			testConnectorAuditID + " ",
		},
		{
			"embedded null",
			EventConnectorCreated,
			testAdministratorID,
			testConnectorAuditID + "\x00",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := repository.RecordConnectorChange(
				ctx,
				tt.event,
				tt.actorID,
				tt.targetID,
			)

			if !errors.Is(err, ErrInvalidEvent) {
				t.Fatal("invalid connector audit event accepted")
			}
		})
	}

	repository.now = func() time.Time {
		return time.UnixMilli(0)
	}

	err = repository.RecordConnectorChange(
		ctx,
		EventConnectorCreated,
		testAdministratorID,
		testConnectorAuditID,
	)

	if !errors.Is(err, ErrInvalidEvent) {
		t.Fatal("invalid audit timestamp accepted")
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, 0)
}
func TestAuditConnectorChangeRequiresTransaction(
	t *testing.T,
) {
	for _, repository := range []*Repository{
		nil,
		NewTxRepository(nil),
	} {
		err := repository.RecordConnectorChange(
			context.Background(),
			EventConnectorCreated,
			testAdministratorID,
			testConnectorAuditID,
		)

		if !errors.Is(err, ErrTransactionRequired) {
			t.Fatal("audit event accepted without transaction")
		}
	}
}

func TestAuditConnectorChangeCanceledContext(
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

	err = NewTxRepository(tx).RecordConnectorChange(
		ctx,
		EventConnectorCredentialsProvisioned,
		testAdministratorID,
		testConnectorAuditID,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled connector audit event accepted")
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	assertAuditCount(t, db, 0)
}
