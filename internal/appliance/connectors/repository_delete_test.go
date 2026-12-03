package connectors

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestConnectorRepositoryDelete(t *testing.T) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	current := seedRepositoryProvisionedConnector(t, r)

	err := r.Delete(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = r.Get(ctx, current.Connector.ID)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("deleted connector remained available")
	}

	var count int

	err = r.db.QueryRow(`
		SELECT COUNT(*) FROM connector_credentials
		WHERE connector_id = ?
	`,
		current.Connector.ID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("connector deletion retained credentials")
	}

	var reservations int64

	err = r.db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if reservations != 5 {
		t.Fatal("connector deletion reset key accounting")
	}
}

func TestConnectorRepositoryDeleteRevisionConflict(t *testing.T) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	err := r.Delete(
		ctx,
		current.Connector.ID,
		current.Connector.Revision+1,
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("stale connector deletion was accepted")
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(stored, current) {
		t.Fatal("rejected deletion changed stored state")
	}
}

func TestConnectorRepositoryDeleteTransactionRollback(
	t *testing.T,
) {
	ctx := context.Background()
	r, db := openTestConnectorRepository(t)

	current := seedRepositoryProvisionedConnector(t, r)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	err = r.deleteTx(
		ctx,
		tx,
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	stored, record, err := r.CollectionInput(
		ctx,
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(stored, current) ||
		record == nil {
		t.Fatal("rolled-back deletion changed connector state")
	}
}

func TestConnectorRepositoryDeleteMissing(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	err := r.Delete(
		context.Background(),
		"00000000-0000-4000-8000-000000000001",
		1,
	)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("missing connector deletion incorrectly classified")
	}
}
