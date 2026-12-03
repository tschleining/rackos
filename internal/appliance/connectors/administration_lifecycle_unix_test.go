//go:build linux || darwin

package connectors

import (
	"context"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/audit"
)

const administrativeLifecycleTestCredential = "synthetic administrative lifecycle credential"

func newProvisionedAdministrativeConnectorFixture(
	t *testing.T,
) (
	*administrativeConnectorFixture,
	ConnectorCredentialState,
) {
	t.Helper()

	repository := openInitializedConnectorRepository(t)

	f := newAdministrativeConnectorFixtureWithRepository(
		t,
		repository,
		repository.db,
	)

	created := f.create(t)

	provisioned := replaceTestRepositoryCredentials(
		t,
		repository,
		created,
		administrativeLifecycleTestCredential,
	)

	if !provisioned.Provisioned ||
		provisioned.Connector.Config.Enabled {
		t.Fatal("incorrect provisioned connector fixture")
	}

	return f, provisioned
}
func TestAdministrativeConnectorProvisionedLifecycle(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	token := f.issued.Token()
	expected := f.issued.Session
	id := provisioned.Connector.ID

	enabled, err := f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !enabled.Connector.Config.Enabled ||
		!enabled.Provisioned ||
		enabled.Generation != provisioned.Generation ||
		enabled.Connector.Revision !=
			provisioned.Connector.Revision+1 {
		t.Fatal("incorrect administrative enablement")
	}

	f.assertEvent(
		t,
		audit.EventConnectorEnabled,
		id,
		1,
	)

	// Repeated enablement must be a no-op.
	unchanged, err :=
		f.administrative.SetConnectorEnabled(
			ctx,
			token,
			expected,
			id,
			enabled.Connector.Revision,
			true,
		)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged != enabled {
		t.Fatal("repeated enablement changed state")
	}

	f.assertAuditCount(t, 2)

	// Ordinary updates must preserve enabled state
	// and the active credential generation.
	cfg := enabled.Connector.Config
	cfg.Name = "Updated enabled connector"
	cfg.Enabled = false

	updated, err := f.administrative.UpdateConnector(
		ctx,
		token,
		expected,
		id,
		enabled.Connector.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !updated.Connector.Config.Enabled ||
		updated.Generation != enabled.Generation ||
		!updated.Provisioned {
		t.Fatal("ordinary update modified credential lifecycle")
	}

	f.assertEvent(
		t,
		audit.EventConnectorUpdated,
		id,
		1,
	)

	// Credential-sensitive endpoint changes
	// cannot be performed through ordinary updates.
	cfg = updated.Connector.Config

	if cfg.Port == 8006 {
		cfg.Port = 8007
	} else {
		cfg.Port = 8006
	}

	result, err := f.administrative.UpdateConnector(
		ctx,
		token,
		expected,
		id,
		updated.Connector.Revision,
		cfg,
	)

	if !errors.Is(
		err,
		ErrCredentialReplacementRequired,
	) || result != (ConnectorCredentialState{}) {
		t.Fatal("credential-sensitive endpoint change accepted")
	}

	f.assertStoredState(t, updated)
	f.assertAuditCount(t, 3)

	disabled, err := f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		updated.Connector.Revision,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if disabled.Connector.Config.Enabled ||
		!disabled.Provisioned ||
		disabled.Generation != provisioned.Generation ||
		disabled.Connector.Revision !=
			updated.Connector.Revision+1 {
		t.Fatal("disable modified credential provisioning")
	}

	f.assertEvent(
		t,
		audit.EventConnectorDisabled,
		id,
		1,
	)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeLifecycleTestCredential,
	)

	requireEncryptionReservationCount(t, f.db, 1)

	f.assertStoredState(t, disabled)
	f.assertAuditCount(t, 4)
	f.assertSessionUnchanged(t)

	// Delete the provisioned connector.
	err = f.administrative.DeleteConnector(
		ctx,
		token,
		expected,
		id,
		disabled.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		0, 0, 0, 0,
	)

	// Deletion must never refund encryption
	// reservations.
	requireEncryptionReservationCount(t, f.db, 1)

	f.assertConnectorCount(t, 0)
	f.assertAuditCount(t, 5)

	f.assertEvent(
		t,
		audit.EventConnectorDeleted,
		id,
		1,
	)

	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorLifecycleAuditRollback(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	token := f.issued.Token()
	expected := f.issued.Session
	id := provisioned.Connector.ID

	// Make connector audit storage unavailable.
	_, err := f.db.Exec(`
		CREATE TRIGGER test_reject_connector_lifecycle_audit
		BEFORE INSERT ON audit_events
		WHEN NEW.target_kind = 'connector'
		BEGIN
			SELECT RAISE(
				ABORT,
				'synthetic connector lifecycle audit failure'
			);
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	result, err := f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
		true,
	)

	if err != ErrConnectorAuditFailure ||
		result != (ConnectorCredentialState{}) {
		t.Fatal("enablement succeeded without audit recording")
	}

	f.assertStoredState(t, provisioned)
	f.assertAuditCount(t, 1)

	_, err = f.db.Exec(`
		DROP TRIGGER test_reject_connector_lifecycle_audit
	`)
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Publish a successful resource snapshot
	// through the production collection repository.
	collection := publicationTestResult(
		enabled,
		0,
		CollectionSuccess,
	)

	sequence, err := f.repository.PublishCollection(
		ctx,
		collection,
	)
	if err != nil {
		t.Fatal(err)
	}

	requirePublishedSnapshot(
		t,
		f.repository,
		id,
		sequence,
		1,
	)

	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		1, 1, 1, 1,
	)

	// Simulate another audit storage failure
	// after collection data has been persisted.
	_, err = f.db.Exec(`
		CREATE TRIGGER test_reject_connector_lifecycle_audit
		BEFORE INSERT ON audit_events
		WHEN NEW.target_kind = 'connector'
		BEGIN
			SELECT RAISE(
				ABORT,
				'synthetic connector lifecycle audit failure'
			);
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	result, err = f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		enabled.Connector.Revision,
		false,
	)

	if err != ErrConnectorAuditFailure ||
		result != (ConnectorCredentialState{}) {
		t.Fatal("disable succeeded without audit recording")
	}

	err = f.administrative.DeleteConnector(
		ctx,
		token,
		expected,
		id,
		enabled.Connector.Revision,
	)

	if err != ErrConnectorAuditFailure {
		t.Fatal("deletion succeeded without audit recording")
	}

	// Cascading deletion must have been
	// completely rolled back.
	f.assertStoredState(t, enabled)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeLifecycleTestCredential,
	)

	requirePublishedSnapshot(
		t,
		f.repository,
		id,
		sequence,
		1,
	)

	requirePublicationHistoryCount(
		t,
		f.repository,
		id,
		1,
	)

	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		1, 1, 1, 1,
	)

	f.assertConnectorCount(t, 1)
	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)

	requireEncryptionReservationCount(t, f.db, 1)

	// Recover audit availability.
	_, err = f.db.Exec(`
		DROP TRIGGER test_reject_connector_lifecycle_audit
	`)
	if err != nil {
		t.Fatal(err)
	}

	err = f.administrative.DeleteConnector(
		ctx,
		token,
		expected,
		id,
		enabled.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		0, 0, 0, 0,
	)

	requireEncryptionReservationCount(t, f.db, 1)

	f.assertConnectorCount(t, 0)
	f.assertAuditCount(t, 3)

	f.assertEvent(
		t,
		audit.EventConnectorDeleted,
		id,
		1,
	)

	f.assertSessionUnchanged(t)
}
