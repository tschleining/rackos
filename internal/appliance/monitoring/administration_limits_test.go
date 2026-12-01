package monitoring

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestAdministrativeMonitoringCapacity(t *testing.T) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	cfg := testCheckConfig(TypeTCP)

	// Fill the repository using trusted internal
	// operations to isolate the administrative
	// capacity enforcement test.
	for i := 0; i < MaxChecks; i++ {
		if _, err := f.repository.Create(
			ctx,
			cfg,
		); err != nil {
			t.Fatal(err)
		}
	}

	status, err := f.administrative.CreateCheck(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		cfg,
	)

	if !errors.Is(err, ErrCheckLimit) {
		t.Fatalf(
			"expected monitoring capacity error, got %v",
			err,
		)
	}

	if status != (CheckStatus{}) {
		t.Fatal("capacity failure returned successful status")
	}

	assertCheckCount(t, f.db, MaxChecks)
	f.assertAuditCount(t, 0)
	f.assertSessionUnchanged(t)
}

func TestAdministrativeMonitoringRevisionExhaustion(
	t *testing.T,
) {
	ctx := context.Background()

	f := newAdministrativeMonitoringFixture(t)

	created := f.create(t)

	id := created.Check.ID

	// Simulate a persisted configuration that has
	// exhausted its signed 64-bit revision range.
	_, err := f.db.Exec(`
		UPDATE monitoring_checks
		SET revision = ?
		WHERE id = ?
	`,
		int64(math.MaxInt64),
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	token := f.issued.Token()
	expected := f.issued.Session

	cfg := created.Check.Config
	cfg.Name = "Exhausted revision replacement"

	status, err := f.administrative.UpdateCheck(
		ctx,
		token,
		expected,
		id,
		math.MaxInt64,
		cfg,
	)

	if !errors.Is(err, ErrRevisionExhausted) ||
		status != (CheckStatus{}) {
		t.Fatal("revision exhaustion did not reject replacement")
	}

	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		math.MaxInt64,
		true,
	)

	if !errors.Is(err, ErrRevisionExhausted) ||
		status != (CheckStatus{}) {
		t.Fatal("revision exhaustion did not reject enable")
	}

	// No-op operations do not consume revisions.
	status, err = f.administrative.SetCheckEnabled(
		ctx,
		token,
		expected,
		id,
		math.MaxInt64,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if status.Check.Revision != math.MaxInt64 ||
		status.Check.Config.Enabled ||
		status.State != StateDisabled {
		t.Fatal("incorrect exhausted revision no-op")
	}

	f.assertAuditCount(t, 1)

	// Deletion does not require another revision.
	err = f.administrative.DeleteCheck(
		ctx,
		token,
		expected,
		id,
		math.MaxInt64,
	)
	if err != nil {
		t.Fatal(err)
	}

	assertCheckCount(t, f.db, 0)
	f.assertAuditCount(t, 2)
}
