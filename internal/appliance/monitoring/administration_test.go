package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type administrativeMonitoringFixture struct {
	db             *sql.DB
	repository     *Repository
	administrative *AdministrativeRepository
	sessions       *session.Repository
	account        admin.Administrator
	issued         session.IssuedSession
}

func newAdministrativeMonitoringFixture(
	t *testing.T,
) *administrativeMonitoringFixture {
	t.Helper()

	ctx := context.Background()

	repository, db := testMonitoringRepository(t)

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

	return &administrativeMonitoringFixture{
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

func (f *administrativeMonitoringFixture) create(
	t *testing.T,
) CheckStatus {
	t.Helper()

	status, err := f.administrative.CreateCheck(
		context.Background(),
		f.issued.Token(),
		f.issued.Session,
		testCheckConfig(TypeTCP),
	)
	if err != nil {
		t.Fatal(err)
	}

	return status
}

func (f *administrativeMonitoringFixture) assertAuditCount(
	t *testing.T,
	expected int,
) {
	t.Helper()

	var count int

	err := f.db.QueryRow(`
		SELECT COUNT(*)
		FROM audit_events
		WHERE target_kind = 'monitoring_check'
	`).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d monitoring audit events, got %d",
			expected,
			count,
		)
	}
}

func (f *administrativeMonitoringFixture) assertEvent(
	t *testing.T,
	event audit.EventType,
	checkID string,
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
		  AND target_kind = 'monitoring_check'
		  AND target_id = ?
		  AND outcome = 'success'
	`,
		string(event),
		f.account.ID,
		checkID,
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

func (f *administrativeMonitoringFixture) assertSessionUnchanged(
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
		t.Fatal("monitoring mutation changed session activity")
	}
}

func TestAdministrativeMonitoringLifecycle(t *testing.T) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	token := f.issued.Token()
	expected := f.issued.Session

	cfg := testCheckConfig(TypeTCP)

	// Administrative creation must not accept
	// implicit activation.
	cfg.Enabled = true

	created, err := f.administrative.CreateCheck(
		ctx,
		token,
		expected,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	id := created.Check.ID

	if !ValidCheckID(id) ||
		created.Check.Revision != 1 ||
		created.Check.Config.Enabled ||
		created.State != StateDisabled ||
		created.LatestResult != nil {
		t.Fatal("incorrect administrative creation")
	}

	f.assertEvent(
		t,
		audit.EventMonitoringCheckCreated,
		id,
		1,
	)

	enabled, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		1,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	if enabled.Check.Revision != 2 ||
		!enabled.Check.Config.Enabled ||
		enabled.State != StateUnknown {
		t.Fatal("incorrect enabled monitoring status")
	}

	f.assertEvent(
		t,
		audit.EventMonitoringCheckEnabled,
		id,
		1,
	)

	// Configuration replacement must preserve
	// the currently enabled state.
	cfg = enabled.Check.Config

	cfg.Name = "Updated infrastructure"
	cfg.Enabled = false

	updated, err := f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		id,
		2,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if updated.Check.Revision != 3 ||
		!updated.Check.Config.Enabled ||
		updated.Check.Config.Name != cfg.Name ||
		updated.State != StateUnknown {
		t.Fatal("incorrect administrative configuration update")
	}

	f.assertEvent(
		t,
		audit.EventMonitoringCheckUpdated,
		id,
		1,
	)

	disabled, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		3,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if disabled.Check.Revision != 4 ||
		disabled.Check.Config.Enabled ||
		disabled.State != StateDisabled {
		t.Fatal("incorrect disabled monitoring status")
	}

	f.assertEvent(
		t,
		audit.EventMonitoringCheckDisabled,
		id,
		1,
	)

	stored, err := f.repository.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if stored != disabled.Check {
		t.Fatal("mutation response differs from stored configuration")
	}

	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		id,
		4,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.repository.Get(ctx, id)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatal("deleted monitoring check remained available")
	}

	f.assertEvent(
		t,
		audit.EventMonitoringCheckDeleted,
		id,
		1,
	)

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 5)
	f.assertSessionUnchanged(t)
}

func TestAdministrativeMonitoringNoOp(t *testing.T) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	created := f.create(t)

	id := created.Check.ID
	revision := created.Check.Revision

	token := f.issued.Token()
	expected := f.issued.Session

	cfg := created.Check.Config

	// The enabled field is not controlled by
	// administrative configuration replacement.
	cfg.Enabled = true

	unchanged, err := f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		id,
		revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged.Check != created.Check ||
		unchanged.State != created.State {
		t.Fatal("identical update modified monitoring state")
	}

	unchanged, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		revision,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged.Check != created.Check {
		t.Fatal("identical disable modified monitoring configuration")
	}

	f.assertAuditCount(t, 1)
	f.assertSessionUnchanged(t)

	// Even a no-op requires the current revision.
	enabled, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	status, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		revision,
		true,
	)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf(
			"expected revision conflict, got %v",
			err,
		)
	}

	if status != (CheckStatus{}) {
		t.Fatal("stale operation returned successful status")
	}

	stored, err := f.repository.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if stored != enabled.Check {
		t.Fatal("stale operation changed stored configuration")
	}

	f.assertAuditCount(t, 2)
}

func TestAdministrativeMonitoringRevisionConflicts(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	created := f.create(t)

	token := f.issued.Token()
	expected := f.issued.Session
	id := created.Check.ID

	enabled, err := f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		1,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := enabled.Check.Config
	cfg.Name = "Stale replacement"

	status, err := f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		id,
		1,
		cfg,
	)

	if !errors.Is(err, ErrRevisionConflict) ||
		status != (CheckStatus{}) {
		t.Fatal("stale configuration update was accepted")
	}

	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		1,
		false,
	)

	if !errors.Is(err, ErrRevisionConflict) ||
		status != (CheckStatus{}) {
		t.Fatal("stale disable was accepted")
	}

	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		id,
		1,
	)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale deletion was accepted")
	}

	stored, err := f.repository.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if stored != enabled.Check {
		t.Fatal("revision conflict changed persisted configuration")
	}

	f.assertAuditCount(t, 2)
}

func TestAdministrativeMonitoringRejectsInvalidConfiguration(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	token := f.issued.Token()
	expected := f.issued.Session

	cfg := testCheckConfig(TypeTCP)
	cfg.Port = 0

	status, err := f.administrative.CreateCheck(
		ctx,
		token,
		expected,
		cfg,
	)

	if !errors.Is(err, ErrInvalidCheckConfig) ||
		status != (CheckStatus{}) {
		t.Fatal("invalid creation configuration was accepted")
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 0)

	created := f.create(t)

	status, err = f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		created.Check.ID,
		created.Check.Revision,
		cfg,
	)

	if !errors.Is(err, ErrInvalidCheckConfig) ||
		status != (CheckStatus{}) {
		t.Fatal("invalid replacement configuration was accepted")
	}

	stored, err := f.repository.Get(
		ctx,
		created.Check.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != created.Check {
		t.Fatal("invalid replacement changed configuration")
	}

	f.assertAuditCount(t, 1)
}

func TestAdministrativeMonitoringMissingCheck(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	token := f.issued.Token()
	expected := f.issued.Session

	status, err := f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		missingCheckID,
		1,
		testCheckConfig(TypeTCP),
	)

	if !errors.Is(err, ErrCheckNotFound) ||
		status != (CheckStatus{}) {
		t.Fatal("incorrect missing configuration update response")
	}

	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		missingCheckID,
		1,
		true,
	)

	if !errors.Is(err, ErrCheckNotFound) ||
		status != (CheckStatus{}) {
		t.Fatal("incorrect missing enabled-state response")
	}

	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		missingCheckID,
		1,
	)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatal("incorrect missing deletion response")
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 0)
}
