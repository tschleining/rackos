//go:build linux || darwin

package connectors

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"
)

func openInitializedConnectorRepository(
	t *testing.T,
) *Repository {
	t.Helper()

	keys, db, _ := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, keys)

	return NewRepository(db)
}

func replaceTestRepositoryCredentials(
	t *testing.T,
	r *Repository,
	current ConnectorCredentialState,
	plaintext string,
) ConnectorCredentialState {
	t.Helper()

	cfg := current.Connector.Config
	cfg.Enabled = false

	credential := []byte(plaintext)
	defer clear(credential)

	next, err := r.ReplaceCredentials(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		cfg,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		credential,
	)
	if err != nil {
		t.Fatal(err)
	}

	return next
}

func requireRepositoryCredential(
	t *testing.T,
	r *Repository,
	id string,
	expected string,
) {
	t.Helper()

	ctx := context.Background()

	state, record, err := r.CollectionInput(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	keys := NewCredentialKeyRepository(r.db)

	protector, err := keys.LoadProtector(ctx)
	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.OpenCurrent(
		state,
		record,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(opened.Plaintext)

	if string(opened.Plaintext) != expected {
		t.Fatal("unexpected decrypted credential")
	}
}
func seedRepositoryResourceSnapshot(
	t *testing.T,
	r *Repository,
	state ConnectorCredentialState,
) {
	t.Helper()

	tx, err := r.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	timestamp := state.Connector.UpdatedAt.UnixMilli()

	result, err := tx.Exec(`
		INSERT INTO connector_collection_results (
			connector_id,
			revision,
			started_at,
			completed_at,
			duration_ms,
			classification,
			resource_count
		)
		VALUES (?, ?, ?, ?, 0, 'success', 1)
	`,
		state.Connector.ID,
		state.Connector.Revision,
		timestamp,
		timestamp,
	)
	if err != nil {
		t.Fatal(err)
	}

	sequence, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	_, err = tx.Exec(`
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, ?)
	`,
		state.Connector.ID,
		sequence,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = tx.Exec(`
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state
		)
		VALUES (?, ?, 'node', 'pve01', 'pve01', 'online')
	`,
		state.Connector.ID,
		sequence,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func requireRepositoryRecordCounts(
	t *testing.T,
	r *Repository,
	id string,
	credentials int,
	history int,
	snapshots int,
	resources int,
) {
	t.Helper()

	tests := []struct {
		table string
		count int
	}{
		{"connector_credentials", credentials},
		{"connector_collection_results", history},
		{"connector_resource_snapshots", snapshots},
		{"connector_resources", resources},
	}

	for _, tt := range tests {
		var count int

		err := r.db.QueryRow(
			"SELECT COUNT(*) FROM "+tt.table+
				" WHERE connector_id = ?",
			id,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != tt.count {
			t.Fatalf(
				"%s: expected %d records, got %d",
				tt.table,
				tt.count,
				count,
			)
		}
	}
}
func TestConnectorRepositoryProvisionCredentials(t *testing.T) {
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	next := replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic first credential",
	)

	if next.Connector.Revision != 2 ||
		next.Generation != 1 ||
		!next.Provisioned ||
		next.Connector.Config.Enabled {
		t.Fatal("incorrect initial provisioning state")
	}

	requireRepositoryCredential(
		t,
		r,
		next.Connector.ID,
		"synthetic first credential",
	)

	requireEncryptionReservationCount(t, r.db, 1)
}

func TestConnectorRepositoryReplaceCredentials(t *testing.T) {
	ctx := context.Background()
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic original credential",
	)

	current, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	seedRepositoryResourceSnapshot(t, r, current)

	_, original, err := r.CollectionInput(
		ctx,
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := current.Connector.Config
	cfg.Enabled = false
	cfg.Address = netip.MustParseAddr("192.168.1.42")

	next, err := r.ReplaceCredentials(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		cfg,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		[]byte("synthetic replacement credential"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if next.Connector.Revision != current.Connector.Revision+1 ||
		next.Generation != current.Generation+1 ||
		next.Connector.Config != cfg ||
		!next.Provisioned {
		t.Fatal("incorrect replacement transition")
	}

	requireRepositoryCredential(
		t,
		r,
		next.Connector.ID,
		"synthetic replacement credential",
	)

	// Historical collection metadata survives,
	// but the old authorized snapshot does not.
	requireRepositoryRecordCounts(
		t, r, next.Connector.ID,
		1, 1, 0, 0,
	)

	requireEncryptionReservationCount(t, r.db, 2)

	keys := NewCredentialKeyRepository(r.db)

	protector, err := keys.LoadProtector(ctx)
	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.OpenCurrent(next, original)

	if err == nil {
		clear(opened.Plaintext)
		t.Fatal("obsolete credential record was accepted")
	}
}

func TestConnectorRepositoryReplaceCredentialsRevisionConflict(
	t *testing.T,
) {
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	_, err := r.ReplaceCredentials(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision+1,
		current.Connector.Config,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		[]byte("synthetic credential"),
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("stale credential replacement was accepted")
	}

	requireEncryptionReservationCount(t, r.db, 0)

	requireRepositoryRecordCounts(
		t, r, current.Connector.ID,
		0, 0, 0, 0,
	)
}
func TestConnectorRepositoryPreparedReplacementBecomesObsolete(
	t *testing.T,
) {
	ctx := context.Background()
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	prepared, err := r.prepareCredentialReplacement(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		current.Connector.Config,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		[]byte("synthetic obsolete credential"),
	)
	if err != nil {
		t.Fatal(err)
	}

	requireEncryptionReservationCount(t, r.db, 1)

	cfg := current.Connector.Config
	cfg.Name = "Newer configuration"

	newer, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	_, err = r.replaceCredentialsTx(
		ctx,
		tx,
		prepared,
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("obsolete prepared replacement was accepted")
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(stored, newer) {
		t.Fatal("obsolete replacement changed configuration")
	}

	requireRepositoryRecordCounts(
		t, r, current.Connector.ID,
		0, 0, 0, 0,
	)

	// The discarded encrypted replacement still
	// consumed its encryption reservation.
	requireEncryptionReservationCount(t, r.db, 1)
}

func TestConnectorRepositoryCredentialReplacementRollback(
	t *testing.T,
) {
	ctx := context.Background()
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic original credential",
	)

	seedRepositoryResourceSnapshot(t, r, current)

	// Inject a failure after the configuration
	// and credential replacement statements.
	_, err := r.db.Exec(`
		CREATE TRIGGER test_reject_snapshot_invalidation
		BEFORE DELETE ON connector_resource_snapshots
		BEGIN
			SELECT RAISE(ABORT, 'synthetic failure');
		END
	`)
	if err != nil {
		t.Fatal(err)
	}

	_, err = r.ReplaceCredentials(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		current.Connector.Config,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		[]byte("synthetic failed replacement"),
	)

	if !errors.Is(err, ErrConnectorRepositoryFailure) {
		t.Fatal("injected replacement failure was not rejected")
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(stored, current) {
		t.Fatal("failed replacement changed configuration")
	}

	requireRepositoryCredential(
		t,
		r,
		current.Connector.ID,
		"synthetic original credential",
	)

	requireRepositoryRecordCounts(
		t, r, current.Connector.ID,
		1, 1, 1, 1,
	)

	// Both encryption attempts consumed reservations,
	// despite only one credential being committed.
	requireEncryptionReservationCount(t, r.db, 2)
}
func TestConnectorRepositoryRemoveCredentials(t *testing.T) {
	ctx := context.Background()
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic original credential",
	)

	current, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	seedRepositoryResourceSnapshot(t, r, current)

	next, err := r.RemoveCredentials(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if next.Provisioned ||
		next.Connector.Config.Enabled ||
		next.Generation != current.Generation ||
		next.Connector.Revision != current.Connector.Revision+1 {
		t.Fatal("incorrect credential removal transition")
	}

	state, record, err := r.CollectionInput(
		ctx,
		next.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(state, next) || record != nil {
		t.Fatal("removed credential remained available")
	}

	requireRepositoryRecordCounts(
		t, r, next.Connector.ID,
		0, 1, 0, 0,
	)

	requireEncryptionReservationCount(t, r.db, 1)

	reprovisioned := replaceTestRepositoryCredentials(
		t,
		r,
		next,
		"synthetic reprovisioned credential",
	)

	if reprovisioned.Generation != current.Generation+1 {
		t.Fatal("removed credential generation was reused")
	}

	requireRepositoryCredential(
		t,
		r,
		reprovisioned.Connector.ID,
		"synthetic reprovisioned credential",
	)

	requireEncryptionReservationCount(t, r.db, 2)
}

func TestConnectorRepositoryRemoveCredentialsNoOp(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	next, err := r.RemoveCredentials(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, next) {
		t.Fatal("no-op credential removal changed state")
	}
}

func TestConnectorRepositoryRemoveCredentialsRevisionConflict(
	t *testing.T,
) {
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic retained credential",
	)

	_, err := r.RemoveCredentials(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision+1,
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("stale credential removal was accepted")
	}

	requireRepositoryCredential(
		t,
		r,
		current.Connector.ID,
		"synthetic retained credential",
	)

	requireEncryptionReservationCount(t, r.db, 1)
}
func TestConnectorRepositoryDeleteWithSnapshot(t *testing.T) {
	ctx := context.Background()
	r := openInitializedConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	current = replaceTestRepositoryCredentials(
		t,
		r,
		current,
		"synthetic credential",
	)

	seedRepositoryResourceSnapshot(t, r, current)

	requireRepositoryRecordCounts(
		t, r, current.Connector.ID,
		1, 1, 1, 1,
	)

	err := r.Delete(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	requireRepositoryRecordCounts(
		t, r, current.Connector.ID,
		0, 0, 0, 0,
	)

	requireEncryptionReservationCount(t, r.db, 1)

	_, err = r.Get(ctx, current.Connector.ID)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("deleted connector remained available")
	}
}
