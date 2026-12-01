package monitoring

import (
	"context"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestAdministrativeMonitoringAuthorization(
	t *testing.T,
) {
	tests := []struct {
		name string

		invalidate func(
			*testing.T,
			*administrativeMonitoringFixture,
			*string,
			*session.Session,
		)
	}{
		{
			name: "malformed token",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				*token = "invalid-token"
			},
		},
		{
			name: "missing authenticated session",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				*expected = session.Session{}
			},
		},
		{
			name: "mismatched session identity",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				expected.ID =
					"11111111111111111111111111111111"
			},
		},
		{
			name: "mismatched administrator identity",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				expected.AdministratorID = missingCheckID
			},
		},
		{
			name: "revoked session",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				revoked, err := f.sessions.Revoke(
					context.Background(),
					*token,
				)
				if err != nil {
					t.Fatal(err)
				}

				if !revoked {
					t.Fatal("test session was not revoked")
				}
			},
		},
		{
			name: "disabled administrator",

			invalidate: func(
				t *testing.T,
				f *administrativeMonitoringFixture,
				token *string,
				expected *session.Session,
			) {
				_, err := f.db.Exec(`
					UPDATE administrators
					SET disabled_at = updated_at
					WHERE id = ?
				`, f.account.ID)

				if err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()

			f := newAdministrativeMonitoringFixture(t)

			created := f.create(t)

			token := f.issued.Token()
			expected := f.issued.Session

			tt.invalidate(
				t,
				f,
				&token,
				&expected,
			)

			cfg := created.Check.Config
			cfg.Name = "Unauthorized replacement"

			status, err := f.administrative.CreateCheck(
				ctx,
				token,
				expected,
				cfg,
			)

			if !errors.Is(err, session.ErrInvalidSession) ||
				status != (CheckStatus{}) {
				t.Fatalf(
					"unauthorized creation: %v",
					err,
				)
			}

			status, err = f.administrative.UpdateCheck(
				ctx,
				token,
				expected,
				created.Check.ID,
				created.Check.Revision,
				cfg,
			)

			if !errors.Is(err, session.ErrInvalidSession) ||
				status != (CheckStatus{}) {
				t.Fatalf(
					"unauthorized update: %v",
					err,
				)
			}

			status, err = f.administrative.SetCheckEnabled(
				ctx,
				token,
				expected,
				created.Check.ID,
				created.Check.Revision,
				true,
			)

			if !errors.Is(err, session.ErrInvalidSession) ||
				status != (CheckStatus{}) {
				t.Fatalf(
					"unauthorized enable: %v",
					err,
				)
			}

			// Authorization is also required for a
			// mutation that would otherwise be a no-op.
			status, err = f.administrative.SetCheckEnabled(
				ctx,
				token,
				expected,
				created.Check.ID,
				created.Check.Revision,
				false,
			)

			if !errors.Is(err, session.ErrInvalidSession) ||
				status != (CheckStatus{}) {
				t.Fatalf(
					"unauthorized no-op: %v",
					err,
				)
			}

			err = f.administrative.DeleteCheck(
				ctx,
				token,
				expected,
				created.Check.ID,
				created.Check.Revision,
			)

			if !errors.Is(err, session.ErrInvalidSession) {
				t.Fatalf(
					"unauthorized deletion: %v",
					err,
				)
			}

			stored, err := f.repository.Get(
				ctx,
				created.Check.ID,
			)
			if err != nil {
				t.Fatal(err)
			}

			if stored != created.Check {
				t.Fatal("unauthorized operation changed stored configuration")
			}

			assertCheckCount(t, f.db, 1)
			f.assertAuditCount(t, 1)
		})
	}
}

func TestAdministrativeMonitoringAuditFailureRollback(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	created := f.create(t)

	token := f.issued.Token()
	expected := f.issued.Session

	enabled, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		created.Check.ID,
		created.Check.Revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Store a real result before testing rollback
	// of cascading configuration deletion.
	resultID, err := generateID()
	if err != nil {
		t.Fatal(err)
	}

	published, err := f.repository.PublishResult(
		ctx,
		ExecutionResult{
			ID:       resultID,
			CheckID:  enabled.Check.ID,
			Revision: enabled.Check.Revision,

			StartedAt:   enabled.Check.UpdatedAt,
			CompletedAt: enabled.Check.UpdatedAt,

			Classification: ResultSuccess,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	// All monitoring audit writes now fail.
	// Other administrative audit events are unaffected.
	_, err = f.db.Exec(`
		CREATE TRIGGER test_reject_monitoring_audit
		BEFORE INSERT ON audit_events
		WHEN NEW.target_kind = 'monitoring_check'
		BEGIN
			SELECT RAISE(
				ABORT,
				'test monitoring audit failure'
			);
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	cfg := enabled.Check.Config
	cfg.Name = "Rollback test replacement"

	status, err := f.administrative.CreateCheck(
		ctx,
		token,
		expected,
		cfg,
	)

	if err == nil || status != (CheckStatus{}) {
		t.Fatal("creation succeeded without audit recording")
	}

	status, err = f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		enabled.Check.ID,
		enabled.Check.Revision,
		cfg,
	)

	if err == nil || status != (CheckStatus{}) {
		t.Fatal("configuration update succeeded without audit recording")
	}

	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		enabled.Check.ID,
		enabled.Check.Revision,
		false,
	)

	if err == nil || status != (CheckStatus{}) {
		t.Fatal("disable succeeded without audit recording")
	}

	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		enabled.Check.ID,
		enabled.Check.Revision,
	)

	if err == nil {
		t.Fatal("deletion succeeded without audit recording")
	}

	stored, err := f.repository.Get(
		ctx,
		enabled.Check.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != enabled.Check {
		t.Fatal("audit failure did not roll back configuration changes")
	}

	history, err := f.repository.ListResults(
		ctx,
		enabled.Check.ID,
		HistoryQuery{},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history.Results) != 1 ||
		history.Results[0] != published {
		t.Fatal("failed deletion lost execution history")
	}

	assertCheckCount(t, f.db, 1)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)

	// No-op mutations do not require an audit
	// insertion, but must remain authorized.
	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		enabled.Check.ID,
		enabled.Check.Revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	if status.Check != enabled.Check ||
		status.State != StateHealthy ||
		status.LatestResult == nil ||
		*status.LatestResult != published {
		t.Fatal("no-op did not preserve existing execution status")
	}

	f.assertAuditCount(t, 2)

	// Recover after audit storage becomes available.
	_, err = f.db.Exec(`
		DROP TRIGGER test_reject_monitoring_audit
	`)
	if err != nil {
		t.Fatal(err)
	}

	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		enabled.Check.ID,
		enabled.Check.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 3)

	var count int

	err = f.db.QueryRow(`
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
	`, enabled.Check.ID).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("successful deletion retained execution history")
	}
}

func TestAdministrativeMonitoringFinalAuthorization(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	// Simulate authorization becoming invalid inside
	// the administrative write transaction.
	//
	// This test-only trigger removes the session
	// after the monitoring audit insertion. The final
	// session validation must roll back both changes.
	_, err := f.db.Exec(`
		CREATE TRIGGER test_invalidate_monitoring_session
		AFTER INSERT ON audit_events
		WHEN NEW.target_kind = 'monitoring_check'
		BEGIN
			DELETE FROM administrator_sessions
			WHERE administrator_id = NEW.actor_id;
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	status, err := f.administrative.CreateCheck(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		testCheckConfig(TypeTCP),
	)

	if !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf(
			"expected final authorization failure, got %v",
			err,
		)
	}

	if status != (CheckStatus{}) {
		t.Fatal("failed authorization returned successful status")
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 0)

	// The test-triggered session deletion must also
	// have been rolled back.
	f.assertSessionUnchanged(t)
}

func TestAdministrativeMonitoringCanceledContext(
	t *testing.T,
) {
	f := newAdministrativeMonitoringFixture(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	status, err := f.administrative.CreateCheck(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		testCheckConfig(TypeTCP),
	)

	if !errors.Is(err, context.Canceled) ||
		status != (CheckStatus{}) {
		t.Fatalf(
			"unexpected canceled mutation result: %v",
			err,
		)
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 0)
}

func TestAdministrativeMonitoringMissingDependencies(
	t *testing.T,
) {
	tests := []*AdministrativeRepository{
		nil,
		{},
		NewAdministrativeRepository(nil, nil),
		NewAdministrativeRepository(
			NewRepository(nil),
			nil,
		),
	}

	for _, repository := range tests {
		status, err := repository.CreateCheck(
			context.Background(),
			"",
			session.Session{},
			testCheckConfig(TypeTCP),
		)

		if !errors.Is(
			err,
			ErrAdministrativeRepositoryUnavailable,
		) {
			t.Fatalf(
				"unexpected missing dependency error: %v",
				err,
			)
		}

		if status != (CheckStatus{}) {
			t.Fatal("missing dependencies returned successful status")
		}
	}
}
