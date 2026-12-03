package connectors

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
)

// seedRepositoryProvisionedConnector creates a
// structurally valid synthetic protected record.
//
// These tests exercise persistence, not encryption
// or cryptographic authentication.
func seedRepositoryProvisionedConnector(
	t *testing.T,
	r *Repository,
) ConnectorCredentialState {
	t.Helper()

	ctx := context.Background()

	state := createTestRepositoryConnector(t, r)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	exec := func(query string, args ...any) {
		t.Helper()

		if _, err := tx.ExecContext(
			ctx,
			query,
			args...,
		); err != nil {
			t.Fatal(err)
		}
	}

	exec(`
		UPDATE connector_key_initialization
		SET started = 1
		WHERE id = 1
	`)

	exec(`
		INSERT OR IGNORE INTO connector_key_metadata (
			id,
			fingerprint,
			encryption_reservations
		)
		VALUES (1, ?, 5)
	`,
		bytes.Repeat([]byte{0x42}, 32),
	)

	exec(`
		UPDATE connectors
		SET
			revision = 2,
			credential_generation = 1,
			active_credential_generation = 1
		WHERE id = ?
	`,
		state.Connector.ID,
	)

	envelope := make(
		[]byte,
		credentialEnvelopeOverhead+1,
	)

	envelope[0] = credentialEnvelopeVersion

	exec(`
		INSERT INTO connector_credentials (
			connector_id,
			generation,
			trust_mode,
			envelope
		)
		VALUES (?, 1, 'system', ?)
	`,
		state.Connector.ID,
		envelope,
	)

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	state.Connector.Revision = 2
	state.Generation = 1
	state.Provisioned = true

	return state
}

func TestConnectorRepositoryCollectionInputUnprovisioned(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	expected := createTestRepositoryConnector(t, r)

	state, record, err := r.CollectionInput(
		context.Background(),
		expected.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(expected, state) ||
		record != nil {
		t.Fatal("incorrect unprovisioned collection input")
	}
}

func TestConnectorRepositoryCollectionInputProvisioned(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	expected := seedRepositoryProvisionedConnector(t, r)

	state, record, err := r.CollectionInput(
		context.Background(),
		expected.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(expected, state) {
		t.Fatal("connector state changed during retrieval")
	}

	if record == nil ||
		record.ConnectorID != state.Connector.ID ||
		record.Generation != state.Generation ||
		record.Trust.Mode != TrustModeSystem ||
		len(record.Envelope) != credentialEnvelopeOverhead+1 {
		t.Fatal("incorrect protected credential record")
	}
}
func TestConnectorRepositoryCollectionInputOwnership(
	t *testing.T,
) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	state := seedRepositoryProvisionedConnector(t, r)

	_, first, err := r.CollectionInput(
		ctx,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	first.Envelope[0] = 0xff

	_, second, err := r.CollectionInput(
		ctx,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if second.Envelope[0] != credentialEnvelopeVersion {
		t.Fatal("retrieved credential storage was shared")
	}
}

func TestConnectorRepositoryCollectionInputMissing(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	_, record, err := r.CollectionInput(
		context.Background(),
		"00000000-0000-4000-8000-000000000001",
	)

	if record != nil ||
		!errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("missing connector returned collection input")
	}
}

func TestConnectorRepositoryCollectionInputCanceled(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, r)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	_, record, err := r.CollectionInput(
		ctx,
		state.Connector.ID,
	)

	if record != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled operation returned collection input")
	}
}

func TestConnectorRepositoryCollectionInputCustomTrust(
	t *testing.T,
) {
	ctx := context.Background()

	r, db := openTestConnectorRepository(t)

	state := seedRepositoryProvisionedConnector(t, r)

	bundle := []byte("synthetic certificate bundle")

	_, err := db.Exec(`
		UPDATE connector_credentials
		SET
			trust_mode = 'custom',
			ca_bundle = ?
		WHERE connector_id = ?
	`,
		bundle,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, record, err := r.CollectionInput(
		ctx,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if record.Trust.Mode != TrustModeCustom ||
		!bytes.Equal(record.Trust.CABundle, bundle) {
		t.Fatal("custom trust representation changed")
	}

	record.Trust.CABundle[0] = 0xff

	_, record, err = r.CollectionInput(
		ctx,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(record.Trust.CABundle, bundle) {
		t.Fatal("retrieved trust storage was shared")
	}
}
