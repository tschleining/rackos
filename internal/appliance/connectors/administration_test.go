package connectors

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type administrativeConnectorFixture struct {
	db             *sql.DB
	repository     *Repository
	administrative *AdministrativeRepository
	sessions       *session.Repository
	account        admin.Administrator
	issued         session.IssuedSession
}

func newAdministrativeConnectorFixture(
	t *testing.T,
) *administrativeConnectorFixture {
	t.Helper()

	repository, db := openTestConnectorRepository(t)

	return newAdministrativeConnectorFixtureWithRepository(
		t,
		repository,
		db,
	)
}

func newAdministrativeConnectorFixtureWithRepository(
	t *testing.T,
	repository *Repository,
	db *sql.DB,
) *administrativeConnectorFixture {
	t.Helper()

	ctx := context.Background()

	administrators := admin.NewRepository(db)
	sessions := session.NewRepository(db)

	account, err := administrators.CreateInitial(
		ctx,
		"admin",
		admin.PasswordDigest{
			Scheme: admin.PasswordScheme,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	issued, err := sessions.Issue(
		ctx,
		account,
	)
	if err != nil {
		t.Fatal(err)
	}

	return &administrativeConnectorFixture{
		db:         db,
		repository: repository,

		administrative: NewAdministrativeRepository(
			repository,
			sessions,
		),

		sessions: sessions,
		account:  account,
		issued:   issued,
	}
}

func (f *administrativeConnectorFixture) create(
	t *testing.T,
) ConnectorCredentialState {
	t.Helper()

	state, err := f.administrative.CreateConnector(
		context.Background(),
		f.issued.Token(),
		f.issued.Session,
		testRepositoryConnectorConfig(),
	)
	if err != nil {
		t.Fatal(err)
	}

	return state
}

func (f *administrativeConnectorFixture) assertAuditCount(
	t *testing.T,
	expected int,
) {
	t.Helper()

	var count int

	err := f.db.QueryRow(`
		SELECT COUNT(*)
		FROM audit_events
		WHERE target_kind = 'connector'
	`).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d connector audit events, got %d",
			expected,
			count,
		)
	}
}

func (f *administrativeConnectorFixture) assertEvent(
	t *testing.T,
	event audit.EventType,
	id string,
	expected int,
) {
	t.Helper()

	var count int

	err := f.db.QueryRow(`
		SELECT COUNT(*)
		FROM audit_events
		WHERE event_type = ?
		  AND actor_kind = 'administrator'
		  AND actor_id = ?
		  AND target_kind = 'connector'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		string(event),
		f.account.ID,
		id,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d %s events, got %d",
			expected,
			event,
			count,
		)
	}
}

func (f *administrativeConnectorFixture) assertConnectorCount(
	t *testing.T,
	expected int,
) {
	t.Helper()

	states, err := f.repository.List(
		context.Background(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(states) != expected {
		t.Fatalf(
			"expected %d connectors, got %d",
			expected,
			len(states),
		)
	}
}

func (f *administrativeConnectorFixture) assertStoredState(
	t *testing.T,
	expected ConnectorCredentialState,
) {
	t.Helper()

	stored, err := f.repository.Get(
		context.Background(),
		expected.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != expected {
		t.Fatal("incorrect persisted connector state")
	}
}

func (f *administrativeConnectorFixture) assertSessionUnchanged(
	t *testing.T,
) {
	t.Helper()

	current, err := f.sessions.Validate(
		context.Background(),
		f.issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != f.issued.Session {
		t.Fatal("connector mutation changed session activity")
	}
}
func TestAdministrativeConnectorCreation(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	cfg := testRepositoryConnectorConfig()

	// Administrative creation must not permit
	// implicit activation.
	cfg.Enabled = true

	created, err := f.administrative.CreateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !ValidConnectorID(created.Connector.ID) ||
		created.Connector.Revision != 1 ||
		created.Connector.Config.Enabled ||
		created.Provisioned ||
		created.Generation != 0 {
		t.Fatal("incorrect administrative connector creation")
	}

	f.assertStoredState(t, created)

	f.assertEvent(
		t,
		audit.EventConnectorCreated,
		created.Connector.ID,
		1,
	)

	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 1)
	f.assertSessionUnchanged(t)

	var started int64

	err = f.db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started)

	if err != nil {
		t.Fatal(err)
	}

	if started != 0 {
		t.Fatal("connector creation initialized credential encryption")
	}
}

func TestAdministrativeConnectorUpdate(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	cfg := created.Connector.Config
	cfg.Name = "Updated Proxmox connector"

	// Ordinary configuration updates must
	// preserve the authoritative enabled state.
	cfg.Enabled = true

	updated, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if updated.Connector.ID != created.Connector.ID ||
		updated.Connector.Revision !=
			created.Connector.Revision+1 ||
		updated.Connector.Config.Name != cfg.Name ||
		updated.Connector.Config.Enabled ||
		updated.Generation != created.Generation ||
		updated.Provisioned != created.Provisioned {
		t.Fatal("incorrect administrative connector update")
	}

	f.assertStoredState(t, updated)

	f.assertEvent(
		t,
		audit.EventConnectorUpdated,
		updated.Connector.ID,
		1,
	)

	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorNoOpUpdate(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	cfg := created.Connector.Config

	// The supplied enabled value is not an
	// ordinary configuration update field.
	cfg.Enabled = true

	unchanged, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged != created {
		t.Fatal("no-op update modified connector state")
	}

	f.assertStoredState(t, created)

	f.assertEvent(
		t,
		audit.EventConnectorUpdated,
		created.Connector.ID,
		0,
	)

	f.assertAuditCount(t, 1)
	f.assertSessionUnchanged(t)
}

func TestAdministrativeConnectorRevisionConflict(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	cfg := created.Connector.Config
	cfg.Name = "Current connector configuration"

	updated, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Even an otherwise identical update must
	// supply the authoritative current revision.
	result, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)

	if !errors.Is(
		err,
		ErrConnectorRevisionConflict,
	) {
		t.Fatalf(
			"expected revision conflict, got %v",
			err,
		)
	}

	if result != (ConnectorCredentialState{}) {
		t.Fatal("stale mutation returned successful state")
	}

	f.assertStoredState(t, updated)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorAuthorization(
	t *testing.T,
) {
	tests := []string{
		"invalid token",
		"missing session",
		"mismatched session identity",
		"revoked session",
		"disabled administrator",
	}

	for _, name := range tests {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()

			f := newAdministrativeConnectorFixture(t)

			created := f.create(t)

			token := f.issued.Token()
			expected := f.issued.Session

			switch name {
			case "invalid token":
				token = "invalid-token"

			case "missing session":
				expected = session.Session{}

			case "mismatched session identity":
				expected.ID =
					"11111111111111111111111111111111"

			case "revoked session":
				revoked, err := f.sessions.Revoke(
					ctx,
					token,
				)
				if err != nil {
					t.Fatal(err)
				}

				if !revoked {
					t.Fatal("test session was not revoked")
				}

			case "disabled administrator":
				_, err := f.db.Exec(`
					UPDATE administrators
					SET disabled_at = updated_at
					WHERE id = ?
				`, f.account.ID)

				if err != nil {
					t.Fatal(err)
				}
			}

			cfg := created.Connector.Config

			result, err :=
				f.administrative.CreateConnector(
					ctx,
					token,
					expected,
					cfg,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("unauthorized creation was accepted")
			}

			// Authorization is required even
			// for an otherwise identical update.
			result, err =
				f.administrative.UpdateConnector(
					ctx,
					token,
					expected,
					created.Connector.ID,
					created.Connector.Revision,
					cfg,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("unauthorized no-op was accepted")
			}

			cfg.Name = "Unauthorized configuration"

			result, err =
				f.administrative.UpdateConnector(
					ctx,
					token,
					expected,
					created.Connector.ID,
					created.Connector.Revision,
					cfg,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("unauthorized update was accepted")
			}

			f.assertStoredState(t, created)
			f.assertConnectorCount(t, 1)
			f.assertAuditCount(t, 1)
		})
	}
}
func TestAdministrativeConnectorAuditFailureRollback(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	// Simulate unavailable connector audit
	// storage without affecting unrelated
	// administrative audit events.
	_, err := f.db.Exec(`
		CREATE TRIGGER test_reject_connector_audit
		BEFORE INSERT ON audit_events
		WHEN NEW.target_kind = 'connector'
		BEGIN
			SELECT RAISE(
				ABORT,
				'synthetic sensitive audit error'
			);
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	cfg := created.Connector.Config
	cfg.Name = "Uncommitted configuration"

	result, err := f.administrative.CreateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		cfg,
	)

	if err != ErrConnectorAuditFailure ||
		result != (ConnectorCredentialState{}) {
		t.Fatal("creation succeeded without audit recording")
	}

	result, err = f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)

	if err != ErrConnectorAuditFailure ||
		result != (ConnectorCredentialState{}) {
		t.Fatal("update succeeded without audit recording")
	}

	f.assertStoredState(t, created)
	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 1)

	// An authorized no-op does not require
	// an audit insertion.
	result, err = f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		created.Connector.Config,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result != created {
		t.Fatal("no-op update modified connector state")
	}

	// Restore audit availability.
	_, err = f.db.Exec(`
		DROP TRIGGER test_reject_connector_audit
	`)
	if err != nil {
		t.Fatal(err)
	}

	updated, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if updated.Connector.Config.Name != cfg.Name {
		t.Fatal("administrative update did not recover")
	}

	f.assertStoredState(t, updated)
	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorFinalAuthorization(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	// Invalidate the authenticated session
	// within the mutation transaction after
	// recording its audit event.
	_, err := f.db.Exec(`
		CREATE TRIGGER test_invalidate_connector_session
		AFTER INSERT ON audit_events
		WHEN NEW.target_kind = 'connector'
		BEGIN
			DELETE FROM administrator_sessions
			WHERE administrator_id = NEW.actor_id;
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	result, err := f.administrative.CreateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		testRepositoryConnectorConfig(),
	)

	if !errors.Is(
		err,
		session.ErrInvalidSession,
	) {
		t.Fatalf(
			"expected final authorization failure, got %v",
			err,
		)
	}

	if result != (ConnectorCredentialState{}) {
		t.Fatal("failed authorization returned successful state")
	}

	f.assertConnectorCount(t, 0)
	f.assertAuditCount(t, 0)

	// The trigger's session deletion must
	// also have been rolled back.
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorCanceledContext(
	t *testing.T,
) {
	f := newAdministrativeConnectorFixture(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	result, err := f.administrative.CreateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		testRepositoryConnectorConfig(),
	)

	if !errors.Is(err, context.Canceled) ||
		result != (ConnectorCredentialState{}) {
		t.Fatal("canceled administrative creation was accepted")
	}

	f.assertConnectorCount(t, 0)
	f.assertAuditCount(t, 0)
}

func TestAdministrativeConnectorUnavailable(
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
		result, err := repository.CreateConnector(
			context.Background(),
			"",
			session.Session{},
			testRepositoryConnectorConfig(),
		)

		if !errors.Is(
			err,
			ErrAdministrativeRepositoryUnavailable,
		) || result != (ConnectorCredentialState{}) {
			t.Fatal("unavailable repository accepted mutation")
		}
	}
}
func TestAdministrativeConnectorRequiresCredentials(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	result, err := f.administrative.SetConnectorEnabled(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		true,
	)

	if !errors.Is(
		err,
		ErrConnectorCredentialRequired,
	) {
		t.Fatalf(
			"expected credential requirement, got %v",
			err,
		)
	}

	if result != (ConnectorCredentialState{}) {
		t.Fatal("failed enablement returned successful state")
	}

	f.assertStoredState(t, created)
	f.assertAuditCount(t, 1)

	f.assertEvent(
		t,
		audit.EventConnectorEnabled,
		created.Connector.ID,
		0,
	)

	f.assertSessionUnchanged(t)
}

func TestAdministrativeConnectorNoOpDisable(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	unchanged, err :=
		f.administrative.SetConnectorEnabled(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			created.Connector.ID,
			created.Connector.Revision,
			false,
		)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged != created {
		t.Fatal("no-op disable modified connector state")
	}

	f.assertStoredState(t, created)
	f.assertAuditCount(t, 1)

	f.assertEvent(
		t,
		audit.EventConnectorDisabled,
		created.Connector.ID,
		0,
	)

	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorDeletion(t *testing.T) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	id := created.Connector.ID

	err := f.administrative.DeleteConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		id,
		created.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.repository.Get(ctx, id)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("deleted connector remained persisted")
	}

	f.assertConnectorCount(t, 0)
	f.assertAuditCount(t, 2)

	f.assertEvent(
		t,
		audit.EventConnectorCreated,
		id,
		1,
	)

	f.assertEvent(
		t,
		audit.EventConnectorDeleted,
		id,
		1,
	)

	// Repeated deletion cannot create another
	// successful administrative audit event.
	err = f.administrative.DeleteConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		id,
		created.Connector.Revision,
	)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("repeated deletion returned incorrect result")
	}

	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorLifecycleRevisionConflict(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeConnectorFixture(t)

	created := f.create(t)

	cfg := created.Connector.Config
	cfg.Name = "Current configuration"

	updated, err := f.administrative.UpdateConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		created.Connector.ID,
		created.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	id := created.Connector.ID
	staleRevision := created.Connector.Revision

	for _, enabled := range []bool{true, false} {
		result, err :=
			f.administrative.SetConnectorEnabled(
				ctx,
				f.issued.Token(),
				f.issued.Session,
				id,
				staleRevision,
				enabled,
			)

		if !errors.Is(
			err,
			ErrConnectorRevisionConflict,
		) || result != (ConnectorCredentialState{}) {
			t.Fatal("stale enabled-state mutation accepted")
		}
	}

	err = f.administrative.DeleteConnector(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		id,
		staleRevision,
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("stale deletion accepted")
	}

	f.assertStoredState(t, updated)
	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorLifecycleAuthorization(
	t *testing.T,
) {
	tests := []string{
		"invalid token",
		"missing session",
		"mismatched session",
		"revoked session",
		"disabled administrator",
	}

	for _, name := range tests {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()

			f := newAdministrativeConnectorFixture(t)

			created := f.create(t)

			token := f.issued.Token()
			expected := f.issued.Session

			switch name {
			case "invalid token":
				token = "invalid-token"

			case "missing session":
				expected = session.Session{}

			case "mismatched session":
				expected.ID =
					"11111111111111111111111111111111"

			case "revoked session":
				revoked, err := f.sessions.Revoke(
					ctx,
					token,
				)
				if err != nil {
					t.Fatal(err)
				}

				if !revoked {
					t.Fatal("test session was not revoked")
				}

			case "disabled administrator":
				_, err := f.db.Exec(`
					UPDATE administrators
					SET disabled_at = updated_at
					WHERE id = ?
				`, f.account.ID)

				if err != nil {
					t.Fatal(err)
				}
			}

			for _, enabled := range []bool{true, false} {
				result, err :=
					f.administrative.SetConnectorEnabled(
						ctx,
						token,
						expected,
						created.Connector.ID,
						created.Connector.Revision,
						enabled,
					)

				if !errors.Is(
					err,
					session.ErrInvalidSession,
				) || result != (ConnectorCredentialState{}) {
					t.Fatal("unauthorized lifecycle mutation accepted")
				}
			}

			err := f.administrative.DeleteConnector(
				ctx,
				token,
				expected,
				created.Connector.ID,
				created.Connector.Revision,
			)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) {
				t.Fatal("unauthorized deletion accepted")
			}

			f.assertStoredState(t, created)
			f.assertConnectorCount(t, 1)
			f.assertAuditCount(t, 1)
		})
	}
}
