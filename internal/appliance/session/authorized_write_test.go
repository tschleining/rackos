package session

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestAuthenticatedWriteTransaction(t *testing.T) {
	ctx := context.Background()

	callbackFailure := errors.New(
		"simulated administrative operation failure",
	)

	tests := []struct {
		name          string
		expireBefore  bool
		expireDuring  bool
		rollbackClock bool
		callbackError error
		wantError     error
		wantCalls     int
		wantRows      int
	}{
		{
			name:      "successful authorized write",
			wantCalls: 1,
			wantRows:  1,
		},
		{
			name:         "session expired before transaction",
			expireBefore: true,
			wantError:    ErrInvalidSession,
		},
		{
			name:         "session expires during transaction",
			expireDuring: true,
			wantError:    ErrInvalidSession,
			wantCalls:    1,
		},
		{
			name:          "clock rollback during transaction",
			rollbackClock: true,
			wantError:     ErrInvalidSession,
			wantCalls:     1,
		},
		{
			name:          "operation failure rolls back",
			callbackError: callbackFailure,
			wantError:     callbackFailure,
			wantCalls:     1,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, repository, account :=
				newSessionTestRepository(t)

			now := account.PasswordChangedAt.Add(
				time.Second,
			)

			repository.now = func() time.Time {
				return now
			}

			issued, err := repository.Issue(
				ctx,
				account,
			)
			if err != nil {
				t.Fatal(err)
			}

			original := issued.Session

			_, err = db.ExecContext(
				ctx,
				`CREATE TABLE authorized_write_probe (
					id INTEGER PRIMARY KEY
				)`,
			)
			if err != nil {
				t.Fatal(err)
			}

			if test.expireBefore {
				now = original.LastActivityAt.Add(
					IdleTimeout,
				)
			}

			var calls int

			err = repository.WithAuthenticatedWrite(
				ctx,
				issued.Token(),
				original,
				func(
					ctx context.Context,
					tx *sql.Tx,
					current Session,
				) error {
					calls++

					if current != original {
						t.Fatal("incorrect authorized session")
					}

					_, err := tx.ExecContext(
						ctx,
						`INSERT INTO authorized_write_probe
						 (id) VALUES (1)`,
					)
					if err != nil {
						return err
					}

					if test.expireDuring {
						now = original.LastActivityAt.Add(
							IdleTimeout,
						)
					}

					if test.rollbackClock {
						now = now.Add(-time.Second)
					}

					return test.callbackError
				},
			)

			if !errors.Is(err, test.wantError) {
				t.Fatalf(
					"expected %v, got %v",
					test.wantError,
					err,
				)
			}

			if calls != test.wantCalls {
				t.Fatalf(
					"expected %d operation calls, got %d",
					test.wantCalls,
					calls,
				)
			}

			var count int

			err = db.QueryRowContext(
				ctx,
				"SELECT COUNT(*) FROM authorized_write_probe",
			).Scan(&count)

			if err != nil {
				t.Fatal(err)
			}

			if count != test.wantRows {
				t.Fatal("incorrect transaction commit or rollback")
			}

			// Administrative mutations must not
			// implicitly renew session activity.
			var lastActivity int64

			err = db.QueryRowContext(
				ctx,
				`SELECT last_activity_at
				 FROM administrator_sessions
				 WHERE id = ?`,
				original.ID,
			).Scan(&lastActivity)

			if err != nil {
				t.Fatal(err)
			}

			if lastActivity !=
				original.LastActivityAt.UnixMilli() {
				t.Fatal("authenticated write renewed session activity")
			}
		})
	}
}
