//go:build linux || darwin

package connectors

import (
	"context"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// newObservedAdministrativeConnectorFixture
// constructs an enabled, provisioned connector
// with a successfully published resource snapshot.
func newObservedAdministrativeConnectorFixture(
	t *testing.T,
) (
	*administrativeConnectorFixture,
	ConnectorCredentialState,
	int64,
) {
	t.Helper()

	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	enabled, err := f.administrative.SetConnectorEnabled(
		ctx,
		f.issued.Token(),
		f.issued.Session,
		provisioned.Connector.ID,
		provisioned.Connector.Revision,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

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
		enabled.Connector.ID,
		sequence,
		1,
	)

	return f, enabled, sequence
}
func TestAdministrativeConnectorCredentialRemoval(
	t *testing.T,
) {
	ctx := context.Background()

	f, enabled, _ :=
		newObservedAdministrativeConnectorFixture(t)

	id := enabled.Connector.ID
	token := f.issued.Token()
	expected := f.issued.Session

	removed, err := f.administrative.RemoveCredentials(
		ctx,
		token,
		expected,
		id,
		enabled.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if removed.Provisioned ||
		removed.Connector.Config.Enabled ||
		removed.Generation != enabled.Generation ||
		removed.Connector.Revision !=
			enabled.Connector.Revision+1 {
		t.Fatal("incorrect credential removal transition")
	}

	f.assertStoredState(t, removed)

	// The protected record and resource snapshot
	// must no longer exist.
	//
	// Historical collection metadata remains.
	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		0, 1, 0, 0,
	)

	observation := requireConnectorObservation(
		t,
		f.repository,
		id,
	)

	if observation.Snapshot != nil ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Availability != "disabled" {
		t.Fatal("credential removal retained active observations")
	}

	requirePublicationHistoryCount(
		t,
		f.repository,
		id,
		1,
	)

	requireEncryptionReservationCount(t, f.db, 1)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsRemoved,
		id,
		1,
	)

	f.assertAuditCount(t, 3)
	f.assertSessionUnchanged(t)

	// Removed credentials cannot support
	// subsequent connector enablement.
	result, err := f.administrative.SetConnectorEnabled(
		ctx,
		token,
		expected,
		id,
		removed.Connector.Revision,
		true,
	)

	if !errors.Is(
		err,
		ErrConnectorCredentialRequired,
	) || result != (ConnectorCredentialState{}) {
		t.Fatal("connector enabled after credential removal")
	}

	f.assertStoredState(t, removed)
	f.assertAuditCount(t, 3)
}
func TestAdministrativeConnectorCredentialRemovalNoOp(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	id := provisioned.Connector.ID
	token := f.issued.Token()
	expected := f.issued.Session

	removed, err := f.administrative.RemoveCredentials(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Repeating removal against the current
	// revision must preserve persistent state.
	unchanged, err :=
		f.administrative.RemoveCredentials(
			ctx,
			token,
			expected,
			id,
			removed.Connector.Revision,
		)
	if err != nil {
		t.Fatal(err)
	}

	if unchanged != removed {
		t.Fatal("no-op credential removal modified state")
	}

	f.assertAuditCount(t, 2)

	// A stale revision must fail even though
	// credentials are already absent.
	result, err := f.administrative.RemoveCredentials(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
	)

	if !errors.Is(
		err,
		ErrConnectorRevisionConflict,
	) || result != (ConnectorCredentialState{}) {
		t.Fatal("stale credential removal accepted")
	}

	f.assertStoredState(t, removed)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsRemoved,
		id,
		1,
	)

	requireEncryptionReservationCount(t, f.db, 1)

	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorCredentialRemovalAuthorization(
	t *testing.T,
) {
	for _, provisioned := range []bool{false, true} {
		name := "unprovisioned"

		if provisioned {
			name = "provisioned"
		}

		t.Run(name, func(t *testing.T) {
			ctx := context.Background()

			var f *administrativeConnectorFixture
			var current ConnectorCredentialState

			if provisioned {
				f, current =
					newProvisionedAdministrativeConnectorFixture(t)
			} else {
				f = newAdministrativeConnectorFixture(t)
				current = f.create(t)
			}

			id := current.Connector.ID
			token := f.issued.Token()
			expected := f.issued.Session

			// A malformed token must not authorize
			// removal, including no-op removal.
			result, err :=
				f.administrative.RemoveCredentials(
					ctx,
					"invalid-token",
					expected,
					id,
					current.Connector.Revision,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("invalid token authorized removal")
			}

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

			result, err =
				f.administrative.RemoveCredentials(
					ctx,
					token,
					expected,
					id,
					current.Connector.Revision,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("revoked session authorized removal")
			}

			f.assertStoredState(t, current)
			f.assertAuditCount(t, 1)

			if provisioned {
				requireRepositoryCredential(
					t,
					f.repository,
					id,
					administrativeLifecycleTestCredential,
				)

				requireEncryptionReservationCount(
					t,
					f.db,
					1,
				)
			}
		})
	}
}
func TestAdministrativeConnectorCredentialRemovalRollback(
	t *testing.T,
) {
	tests := []struct {
		name    string
		trigger string
		wantErr error
	}{
		{
			name: "audit insertion failure",

			trigger: `
				CREATE TRIGGER test_credential_removal_failure
				BEFORE INSERT ON audit_events
				WHEN NEW.event_type =
					'connector.credentials.removed'
				BEGIN
					SELECT RAISE(
						ABORT,
						'synthetic audit failure'
					);
				END
			`,

			wantErr: ErrConnectorAuditFailure,
		},
		{
			name: "final session authorization failure",

			trigger: `
				CREATE TRIGGER test_credential_removal_failure
				AFTER INSERT ON audit_events
				WHEN NEW.event_type =
					'connector.credentials.removed'
				BEGIN
					DELETE FROM administrator_sessions
					WHERE administrator_id = NEW.actor_id;
				END
			`,

			wantErr: session.ErrInvalidSession,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()

			f, enabled, sequence :=
				newObservedAdministrativeConnectorFixture(t)

			id := enabled.Connector.ID

			_, err := f.db.Exec(tt.trigger)
			if err != nil {
				t.Fatal(err)
			}

			result, err :=
				f.administrative.RemoveCredentials(
					ctx,
					f.issued.Token(),
					f.issued.Session,
					id,
					enabled.Connector.Revision,
				)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf(
					"expected %v, got %v",
					tt.wantErr,
					err,
				)
			}

			if result != (ConnectorCredentialState{}) {
				t.Fatal("failed removal returned successful state")
			}

			// Configuration, credentials, collection
			// history, and resource snapshots must
			// all survive failed removal.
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

			requireRepositoryRecordCounts(
				t,
				f.repository,
				id,
				1, 1, 1, 1,
			)

			requireEncryptionReservationCount(
				t,
				f.db,
				1,
			)

			f.assertAuditCount(t, 2)
			f.assertSessionUnchanged(t)

			// Recover after removing the synthetic
			// transaction failure.
			_, err = f.db.Exec(`
				DROP TRIGGER test_credential_removal_failure
			`)
			if err != nil {
				t.Fatal(err)
			}

			removed, err :=
				f.administrative.RemoveCredentials(
					ctx,
					f.issued.Token(),
					f.issued.Session,
					id,
					enabled.Connector.Revision,
				)
			if err != nil {
				t.Fatal(err)
			}

			if removed.Provisioned ||
				removed.Connector.Config.Enabled {
				t.Fatal("credential removal did not recover")
			}

			requireRepositoryRecordCounts(
				t,
				f.repository,
				id,
				0, 1, 0, 0,
			)

			requireEncryptionReservationCount(
				t,
				f.db,
				1,
			)

			f.assertStoredState(t, removed)
			f.assertAuditCount(t, 3)
			f.assertSessionUnchanged(t)
		})
	}
}

const (
	administrativeProvisioningTestCredential = "synthetic initial administrative credential"

	administrativeReplacementTestCredential = "synthetic replacement administrative credential"
)

func TestAdministrativeConnectorCredentialProvisioning(
	t *testing.T,
) {
	ctx := context.Background()

	repository := openInitializedConnectorRepository(t)

	f := newAdministrativeConnectorFixtureWithRepository(
		t,
		repository,
		repository.db,
	)

	created := f.create(t)

	id := created.Connector.ID

	requireEncryptionReservationCount(t, f.db, 0)

	cfg := created.Connector.Config

	// Credential provisioning cannot implicitly
	// enable the connector.
	cfg.Enabled = true

	plaintext := []byte(
		administrativeProvisioningTestCredential,
	)
	defer clear(plaintext)

	provisioned, err :=
		f.administrative.ReplaceCredentials(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			id,
			created.Connector.Revision,
			cfg,
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			plaintext,
		)
	if err != nil {
		t.Fatal(err)
	}

	if !provisioned.Provisioned ||
		provisioned.Connector.Config.Enabled ||
		provisioned.Generation != 1 ||
		provisioned.Connector.Revision !=
			created.Connector.Revision+1 {
		t.Fatal("incorrect administrative provisioning")
	}

	f.assertStoredState(t, provisioned)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeProvisioningTestCredential,
	)

	requireEncryptionReservationCount(t, f.db, 1)

	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		1, 0, 0, 0,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsProvisioned,
		id,
		1,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsReplaced,
		id,
		0,
	)

	f.assertAuditCount(t, 2)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorCredentialReplacement(
	t *testing.T,
) {
	ctx := context.Background()

	f, enabled, _ :=
		newObservedAdministrativeConnectorFixture(t)

	id := enabled.Connector.ID

	requireEncryptionReservationCount(t, f.db, 1)

	cfg := enabled.Connector.Config

	// An endpoint change is permitted through
	// credential replacement rather than ordinary
	// configuration mutation.
	if cfg.Port == 8006 {
		cfg.Port = 8007
	} else {
		cfg.Port = 8006
	}

	plaintext := []byte(
		administrativeReplacementTestCredential,
	)
	defer clear(plaintext)

	replaced, err :=
		f.administrative.ReplaceCredentials(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			id,
			enabled.Connector.Revision,
			cfg,
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			plaintext,
		)
	if err != nil {
		t.Fatal(err)
	}

	if !replaced.Provisioned ||
		replaced.Connector.Config.Enabled ||
		replaced.Generation != enabled.Generation+1 ||
		replaced.Connector.Revision !=
			enabled.Connector.Revision+1 ||
		replaced.Connector.Config.Port != cfg.Port {
		t.Fatal("incorrect administrative credential replacement")
	}

	f.assertStoredState(t, replaced)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeReplacementTestCredential,
	)

	// Old resource data must be invalidated,
	// but historical collection metadata survives.
	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		1, 1, 0, 0,
	)

	requirePublicationHistoryCount(
		t,
		f.repository,
		id,
		1,
	)

	requireEncryptionReservationCount(t, f.db, 2)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsReplaced,
		id,
		1,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsProvisioned,
		id,
		0,
	)

	f.assertAuditCount(t, 3)
	f.assertSessionUnchanged(t)

	// Collection eligibility must be restored
	// through explicit administrative enablement.
	reenabled, err :=
		f.administrative.SetConnectorEnabled(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			id,
			replaced.Connector.Revision,
			true,
		)
	if err != nil {
		t.Fatal(err)
	}

	if !reenabled.Connector.Config.Enabled ||
		reenabled.Generation != replaced.Generation {
		t.Fatal("replaced credentials could not be enabled")
	}

	f.assertStoredState(t, reenabled)
	f.assertAuditCount(t, 4)

	requireEncryptionReservationCount(t, f.db, 2)
}
func TestAdministrativeConnectorCredentialReprovisioning(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	id := provisioned.Connector.ID
	token := f.issued.Token()
	expected := f.issued.Session

	removed, err := f.administrative.RemoveCredentials(
		ctx,
		token,
		expected,
		id,
		provisioned.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if removed.Provisioned ||
		removed.Generation != provisioned.Generation {
		t.Fatal("incorrect credential removal state")
	}

	plaintext := []byte(
		administrativeReplacementTestCredential,
	)
	defer clear(plaintext)

	reprovisioned, err :=
		f.administrative.ReplaceCredentials(
			ctx,
			token,
			expected,
			id,
			removed.Connector.Revision,
			removed.Connector.Config,
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			plaintext,
		)
	if err != nil {
		t.Fatal(err)
	}

	if !reprovisioned.Provisioned ||
		reprovisioned.Connector.Config.Enabled ||
		reprovisioned.Generation !=
			provisioned.Generation+1 ||
		reprovisioned.Connector.Revision !=
			removed.Connector.Revision+1 {
		t.Fatal("incorrect credential reprovisioning")
	}

	f.assertStoredState(t, reprovisioned)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeReplacementTestCredential,
	)

	requireEncryptionReservationCount(t, f.db, 2)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsProvisioned,
		id,
		1,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsReplaced,
		id,
		0,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsRemoved,
		id,
		1,
	)

	f.assertAuditCount(t, 3)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorCredentialPreparationAuthorization(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	id := provisioned.Connector.ID

	plaintext := []byte(
		administrativeReplacementTestCredential,
	)
	defer clear(plaintext)

	tests := []struct {
		name     string
		token    string
		expected session.Session
	}{
		{
			name:     "invalid token",
			token:    "invalid-token",
			expected: f.issued.Session,
		},
		{
			name:     "missing session",
			token:    f.issued.Token(),
			expected: session.Session{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err :=
				f.administrative.ReplaceCredentials(
					ctx,
					tt.token,
					tt.expected,
					id,
					provisioned.Connector.Revision,
					provisioned.Connector.Config,
					CertificateTrustConfig{
						Mode: TrustModeSystem,
					},
					plaintext,
				)

			if !errors.Is(
				err,
				session.ErrInvalidSession,
			) || result != (ConnectorCredentialState{}) {
				t.Fatal("unauthorized credential preparation accepted")
			}

			requireEncryptionReservationCount(
				t,
				f.db,
				1,
			)

			f.assertStoredState(t, provisioned)
			f.assertAuditCount(t, 1)
		})
	}

	revoked, err := f.sessions.Revoke(
		ctx,
		f.issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if !revoked {
		t.Fatal("test session was not revoked")
	}

	result, err :=
		f.administrative.ReplaceCredentials(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			id,
			provisioned.Connector.Revision,
			provisioned.Connector.Config,
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			plaintext,
		)

	if !errors.Is(
		err,
		session.ErrInvalidSession,
	) || result != (ConnectorCredentialState{}) {
		t.Fatal("revoked session authorized credential preparation")
	}

	requireEncryptionReservationCount(t, f.db, 1)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeLifecycleTestCredential,
	)

	f.assertStoredState(t, provisioned)
	f.assertAuditCount(t, 1)
}
func TestAdministrativeConnectorCredentialPreparationRevisionConflict(
	t *testing.T,
) {
	ctx := context.Background()

	f, provisioned :=
		newProvisionedAdministrativeConnectorFixture(t)

	id := provisioned.Connector.ID

	plaintext := []byte(
		administrativeReplacementTestCredential,
	)
	defer clear(plaintext)

	result, err :=
		f.administrative.ReplaceCredentials(
			ctx,
			f.issued.Token(),
			f.issued.Session,
			id,
			provisioned.Connector.Revision-1,
			provisioned.Connector.Config,
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			plaintext,
		)

	if !errors.Is(
		err,
		ErrConnectorRevisionConflict,
	) || result != (ConnectorCredentialState{}) {
		t.Fatal("stale credential preparation accepted")
	}

	// An already stale revision must be rejected
	// before consuming an encryption reservation.
	requireEncryptionReservationCount(t, f.db, 1)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		administrativeLifecycleTestCredential,
	)

	f.assertStoredState(t, provisioned)
	f.assertAuditCount(t, 1)
	f.assertSessionUnchanged(t)
}
func TestAdministrativeConnectorCredentialReplacementRollback(
	t *testing.T,
) {
	tests := []struct {
		name            string
		trigger         string
		wantErr         error
		sessionRevoked  bool
		revisionChanged bool
	}{
		{
			name: "session revoked during reservation",

			trigger: `
				CREATE TRIGGER test_replacement_failure
				AFTER UPDATE OF encryption_reservations
				ON connector_key_metadata
				WHEN NEW.encryption_reservations >
					OLD.encryption_reservations
				BEGIN
					DELETE FROM administrator_sessions;
				END
			`,

			wantErr:        session.ErrInvalidSession,
			sessionRevoked: true,
		},
		{
			name: "revision changed during reservation",

			trigger: `
				CREATE TRIGGER test_replacement_failure
				AFTER UPDATE OF encryption_reservations
				ON connector_key_metadata
				WHEN NEW.encryption_reservations >
					OLD.encryption_reservations
				BEGIN
					UPDATE connectors
					SET revision = revision + 1,
						name = 'Intervening configuration';
				END
			`,

			wantErr:         ErrConnectorRevisionConflict,
			revisionChanged: true,
		},
		{
			name: "audit insertion failure",

			trigger: `
				CREATE TRIGGER test_replacement_failure
				BEFORE INSERT ON audit_events
				WHEN NEW.event_type =
					'connector.credentials.replaced'
				BEGIN
					SELECT RAISE(
						ABORT,
						'synthetic credential replacement audit failure'
					);
				END
			`,

			wantErr: ErrConnectorAuditFailure,
		},
		{
			name: "final session authorization failure",

			trigger: `
				CREATE TRIGGER test_replacement_failure
				AFTER INSERT ON audit_events
				WHEN NEW.event_type =
					'connector.credentials.replaced'
				BEGIN
					DELETE FROM administrator_sessions
					WHERE administrator_id = NEW.actor_id;
				END
			`,

			wantErr: session.ErrInvalidSession,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()

			f, enabled, sequence :=
				newObservedAdministrativeConnectorFixture(t)

			id := enabled.Connector.ID

			requireEncryptionReservationCount(
				t,
				f.db,
				1,
			)

			_, err := f.db.Exec(tt.trigger)
			if err != nil {
				t.Fatal(err)
			}

			cfg := enabled.Connector.Config

			// Attempt a credential-sensitive
			// endpoint replacement.
			if cfg.Port == 8006 {
				cfg.Port = 8007
			} else {
				cfg.Port = 8006
			}

			plaintext := []byte(
				administrativeReplacementTestCredential,
			)
			defer clear(plaintext)

			result, err :=
				f.administrative.ReplaceCredentials(
					ctx,
					f.issued.Token(),
					f.issued.Session,
					id,
					enabled.Connector.Revision,
					cfg,
					CertificateTrustConfig{
						Mode: TrustModeSystem,
					},
					plaintext,
				)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf(
					"expected %v, got %v",
					tt.wantErr,
					err,
				)
			}

			if result != (ConnectorCredentialState{}) {
				t.Fatal("failed replacement returned successful state")
			}

			// The independently committed reservation
			// must not be refunded.
			requireEncryptionReservationCount(
				t,
				f.db,
				2,
			)

			expectedState := enabled

			if tt.revisionChanged {
				expectedState.Connector.Revision++

				expectedState.Connector.Config.Name =
					"Intervening configuration"
			}

			f.assertStoredState(
				t,
				expectedState,
			)

			// Original credentials must remain usable
			// with their original credential binding.
			requireRepositoryCredential(
				t,
				f.repository,
				id,
				administrativeLifecycleTestCredential,
			)

			// Failed credential replacement must not
			// invalidate previously persisted resources.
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

			f.assertEvent(
				t,
				audit.EventConnectorCredentialsReplaced,
				id,
				0,
			)

			if tt.sessionRevoked {
				_, err := f.sessions.Validate(
					ctx,
					f.issued.Token(),
				)

				if !errors.Is(
					err,
					session.ErrInvalidSession,
				) {
					t.Fatal("revoked session remained valid")
				}
			} else {
				f.assertSessionUnchanged(t)
			}
		})
	}
}
func TestAdministrativeConnectorConcurrentCredentialReplacement(
	t *testing.T,
) {
	ctx := context.Background()

	f, enabled, _ :=
		newObservedAdministrativeConnectorFixture(t)

	id := enabled.Connector.ID

	token := f.issued.Token()
	expected := f.issued.Session

	type replacementResult struct {
		state      ConnectorCredentialState
		credential string
		err        error
	}

	start := make(chan struct{})

	results := make(
		chan replacementResult,
		2,
	)

	credentials := []string{
		"synthetic concurrent replacement one",
		"synthetic concurrent replacement two",
	}

	for _, credential := range credentials {
		go func(credential string) {
			<-start

			plaintext := []byte(credential)
			defer clear(plaintext)

			state, err :=
				f.administrative.ReplaceCredentials(
					ctx,
					token,
					expected,
					id,
					enabled.Connector.Revision,
					enabled.Connector.Config,
					CertificateTrustConfig{
						Mode: TrustModeSystem,
					},
					plaintext,
				)

			results <- replacementResult{
				state:      state,
				credential: credential,
				err:        err,
			}
		}(credential)
	}

	// Release both requests against the same
	// authoritative starting revision.
	close(start)

	first := <-results
	second := <-results

	var winner replacementResult

	successes := 0
	conflicts := 0

	for _, result := range []replacementResult{
		first,
		second,
	} {
		switch {
		case result.err == nil:
			successes++
			winner = result

		case errors.Is(
			result.err,
			ErrConnectorRevisionConflict,
		):
			conflicts++

			if result.state !=
				(ConnectorCredentialState{}) {
				t.Fatal("conflicting request returned successful state")
			}

		default:
			t.Fatalf(
				"unexpected replacement error: %v",
				result.err,
			)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatalf(
			"expected one success and one conflict, got %d successes and %d conflicts",
			successes,
			conflicts,
		)
	}

	if !winner.state.Provisioned ||
		winner.state.Connector.Config.Enabled ||
		winner.state.Generation !=
			enabled.Generation+1 ||
		winner.state.Connector.Revision !=
			enabled.Connector.Revision+1 {
		t.Fatal("incorrect winning replacement state")
	}

	f.assertStoredState(
		t,
		winner.state,
	)

	requireRepositoryCredential(
		t,
		f.repository,
		id,
		winner.credential,
	)

	// Only the successful replacement invalidates
	// the previous resource snapshot.
	requireRepositoryRecordCounts(
		t,
		f.repository,
		id,
		1, 1, 0, 0,
	)

	requirePublicationHistoryCount(
		t,
		f.repository,
		id,
		1,
	)

	f.assertEvent(
		t,
		audit.EventConnectorCredentialsReplaced,
		id,
		1,
	)

	f.assertAuditCount(t, 3)
	f.assertConnectorCount(t, 1)
	f.assertSessionUnchanged(t)

	var reservations int64

	err := f.db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	// Depending on execution ordering, the losing
	// request may encounter the revision conflict
	// before or after reserving encryption.
	//
	// One initial reservation and at least one
	// replacement reservation must exist.
	if reservations != 2 && reservations != 3 {
		t.Fatalf(
			"unexpected encryption reservation count: %d",
			reservations,
		)
	}
}
