package database

import (
	"context"
	"testing"
)

func TestEnrollmentClockMigrationFreshInstallation(
	t *testing.T,
) {
	db := openInventoryTestDB(t)

	assertInventorySchemaVersion(
		t, db, len(migrations),
	)

	inventoryAssertCount(t, db, 1, `
		SELECT COUNT(*)
		FROM enrollment_clock
		WHERE id = 1
		  AND high_water = 0
	`)

	inventoryAssertConstraint(t, db, `
		INSERT INTO enrollment_clock (
			id,
			high_water
		) VALUES (2, 0)
	`)

	inventoryAssertConstraint(t, db, `
		UPDATE enrollment_clock
		SET high_water = -1
		WHERE id = 1
	`)

	inventoryAssertConstraint(t, db, `
		UPDATE enrollment_clock
		SET high_water = 'invalid'
		WHERE id = 1
	`)
}

func TestEnrollmentClockMigrationUpgrade(
	t *testing.T,
) {
	ctx := context.Background()

	tests := []struct {
		name      string
		revokedAt int64
		wantClock int64
	}{
		{
			name:      "latest completion",
			revokedAt: 1800000003500,
			wantClock: 1800000004000,
		},
		{
			name:      "latest revocation",
			revokedAt: 1800000005000,
			wantClock: 1800000005000,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()

			oldDB, err :=
				openRawExistingTestDatabase(dir)

			if err != nil {
				t.Fatal(err)
			}
			defer oldDB.Close()

			// Build an actual version-11 database.
			for i := 0; i < 11; i++ {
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

			const (
				pendingID = "00000000000000000000000000000001"

				completedID = "00000000000000000000000000000002"

				deviceID = "00000000-0000-4000-8000-000000000003"

				administratorID = "00000000-0000-4000-8000-000000000004"
			)

			// Preserve consumed and revoked
			// historical invitations.
			inventoryExec(t, oldDB, `
				INSERT INTO enrollment_tokens (
					id,
					token_hash,
					created_at,
					expires_at,
					used_at,
					revoked_at
				) VALUES
				(
					'pending-invitation',
					zeroblob(32),
					1800000000000,
					1800000900000,
					1800000001000,
					NULL
				),
				(
					'completed-invitation',
					CAST(
						'11111111111111111111111111111111'
						AS BLOB
					),
					1800000000000,
					1800000900000,
					1800000002000,
					NULL
				),
				(
					'revoked-invitation',
					CAST(
						'22222222222222222222222222222222'
						AS BLOB
					),
					1800000000000,
					1800000900000,
					NULL,
					?
				)
			`, test.revokedAt)

			inventoryExec(t, oldDB, `
				INSERT INTO pending_enrollments (
					id,
					invitation_id,
					pending_token_hash,
					hostname,
					os,
					architecture,
					agent_version,
					state,
					created_at,
					expires_at
				) VALUES (
					?,
					'pending-invitation',
					zeroblob(32),
					'pending-host',
					'linux',
					'amd64',
					'0.1.0-test',
					'pending',
					1800000001000,
					1800000001000 + 86400000
				)
			`, pendingID)

			inventoryExec(t, oldDB, `
				INSERT INTO pending_enrollments (
					id,
					invitation_id,
					pending_token_hash,
					hostname,
					os,
					architecture,
					agent_version,
					state,
					created_at,
					expires_at,
					decision_by,
					decision_at,
					completed_device_id,
					completed_at
				) VALUES (
					?,
					'completed-invitation',
					CAST(
						'33333333333333333333333333333333'
						AS BLOB
					),
					'completed-host',
					'linux',
					'amd64',
					'0.1.0-test',
					'completed',
					1800000002000,
					1800000002000 + 86400000,
					?,
					1800000003000,
					?,
					1800000004000
				)
			`, completedID,
				administratorID, deviceID)

			insertInventoryTestDevice(
				t, oldDB, deviceID,
			)

			inventoryExec(t, oldDB, `
				INSERT INTO agent_credentials (
					device_id,
					token_hash,
					created_at
				) VALUES (
					?,
					zeroblob(32),
					1800000004000
				)
			`, deviceID)

			inventoryExec(t, oldDB, `
				INSERT INTO audit_events (
					id,
					occurred_at,
					event_type,
					actor_kind,
					actor_id,
					target_kind,
					target_id,
					outcome
				) VALUES (
					'44444444444444444444444444444444',
					1800000003000,
					'enrollment.approved',
					'administrator',
					?,
					'enrollment_request',
					?,
					'success'
				)
			`, administratorID, completedID)

			inventoryExec(t, oldDB, `
				PRAGMA user_version = 11
			`)

			if err := oldDB.Close(); err != nil {
				t.Fatal(err)
			}

			// The production database opener must
			// apply migration 012 automatically.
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
				FROM enrollment_clock
				WHERE id = 1
				  AND high_water = ?
			`, test.wantClock)

			// Future expiration deadlines must
			// not initialize the clock watermark.
			inventoryAssertCount(t, db, 0, `
				SELECT COUNT(*)
				FROM enrollment_clock
				WHERE high_water >= 1800000900000
			`)

			inventoryAssertCount(t, db, 3, `
				SELECT COUNT(*)
				FROM enrollment_tokens
			`)

			inventoryAssertCount(t, db, 2, `
				SELECT COUNT(*)
				FROM pending_enrollments
			`)

			inventoryAssertCount(t, db, 1, `
				SELECT COUNT(*)
				FROM pending_enrollments
				WHERE id = ?
				  AND state = 'pending'
				  AND hostname = 'pending-host'
				  AND pending_token_hash = zeroblob(32)
				  AND decision_at IS NULL
				  AND completed_at IS NULL
			`, pendingID)

			inventoryAssertCount(t, db, 1, `
				SELECT COUNT(*)
				FROM pending_enrollments
				WHERE id = ?
				  AND state = 'completed'
				  AND decision_by = ?
				  AND decision_at = 1800000003000
				  AND completed_device_id = ?
				  AND completed_at = 1800000004000
			`, completedID,
				administratorID, deviceID)

			inventoryAssertCount(t, db, 1, `
				SELECT COUNT(*)
				FROM enrollment_tokens
				WHERE id = 'revoked-invitation'
				  AND used_at IS NULL
				  AND revoked_at = ?
			`, test.revokedAt)

			inventoryAssertCount(t, db, 1, `
				SELECT COUNT(*)
				FROM agent_credentials AS c
				JOIN devices AS d
				  ON d.id = c.device_id
				WHERE d.id = ?
				  AND c.token_hash = zeroblob(32)
				  AND c.revoked_at IS NULL
			`, deviceID)

			inventoryAssertCount(t, db, 1, `
				SELECT COUNT(*)
				FROM audit_events
				WHERE event_type = 'enrollment.approved'
				  AND target_kind = 'enrollment_request'
				  AND target_id = ?
				  AND actor_id = ?
			`, completedID, administratorID)

			rows, err := db.QueryContext(
				ctx,
				"PRAGMA foreign_key_check",
			)

			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()

			if rows.Next() {
				t.Fatal("migration introduced foreign key violation")
			}

			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
