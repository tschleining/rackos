package connectors

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func openTestConnectorRepository(
	t *testing.T,
) (*Repository, *sql.DB) {
	t.Helper()

	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	return NewRepository(db), db
}

func testRepositoryConnectorConfig() ConnectorConfig {
	cfg := validConnector().Config

	cfg.Enabled = false

	return cfg
}

func createTestRepositoryConnector(
	t *testing.T,
	repository *Repository,
) ConnectorCredentialState {
	t.Helper()

	state, err := repository.Create(
		context.Background(),
		testRepositoryConnectorConfig(),
	)
	if err != nil {
		t.Fatal(err)
	}

	return state
}

func TestConnectorRepositoryCreate(t *testing.T) {
	ctx := context.Background()

	repository, db := openTestConnectorRepository(t)

	cfg := testRepositoryConnectorConfig()

	state, err := repository.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if err := state.Validate(); err != nil {
		t.Fatal(err)
	}

	if state.Connector.Revision != 1 ||
		state.Generation != 0 ||
		state.Provisioned ||
		state.Connector.Config.Enabled {
		t.Fatal("incorrect initial connector state")
	}

	if state.Connector.Config != cfg {
		t.Fatal("connector configuration changed")
	}

	if !state.Connector.CreatedAt.Equal(
		state.Connector.UpdatedAt,
	) {
		t.Fatal("initial timestamps do not match")
	}

	var credentials int
	var keyMetadata int

	err = db.QueryRow(`
		SELECT COUNT(*) FROM connector_credentials
	`).Scan(&credentials)

	if err != nil {
		t.Fatal(err)
	}

	err = db.QueryRow(`
		SELECT COUNT(*) FROM connector_key_metadata
	`).Scan(&keyMetadata)

	if err != nil {
		t.Fatal(err)
	}

	if credentials != 0 || keyMetadata != 0 {
		t.Fatal("connector creation initialized credentials")
	}
}

func TestConnectorRepositoryGet(t *testing.T) {
	ctx := context.Background()

	repository, _ := openTestConnectorRepository(t)

	created := createTestRepositoryConnector(
		t,
		repository,
	)

	stored, err := repository.Get(
		ctx,
		created.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(created, stored) {
		t.Fatal("persisted connector state changed")
	}
}

func TestConnectorRepositoryGetMissing(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	_, err := repository.Get(
		context.Background(),
		"00000000-0000-4000-8000-000000000001",
	)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("missing connector incorrectly classified")
	}
}

func TestConnectorRepositoryGetInvalidID(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	_, err := repository.Get(
		context.Background(),
		"invalid",
	)

	if !errors.Is(err, ErrInvalidConnectorID) {
		t.Fatal("invalid connector identity accepted")
	}
}
func TestConnectorRepositoryRejectsEnabledCreation(t *testing.T) {
	ctx := context.Background()

	repository, _ := openTestConnectorRepository(t)

	cfg := testRepositoryConnectorConfig()

	cfg.Enabled = true

	_, err := repository.Create(ctx, cfg)

	if !errors.Is(err, ErrInvalidConnectorConfig) {
		t.Fatal("enabled connector creation was permitted")
	}

	states, err := repository.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(states) != 0 {
		t.Fatal("rejected connector creation persisted state")
	}
}

func TestConnectorRepositoryRejectsInvalidConfiguration(
	t *testing.T,
) {
	ctx := context.Background()

	repository, _ := openTestConnectorRepository(t)

	cfg := testRepositoryConnectorConfig()

	cfg.Port = 0

	_, err := repository.Create(ctx, cfg)

	if !errors.Is(err, ErrInvalidConnectorConfig) {
		t.Fatal("invalid connector configuration accepted")
	}
}

func TestConnectorRepositoryUniqueIdentities(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	first := createTestRepositoryConnector(t, repository)

	second := createTestRepositoryConnector(t, repository)

	if first.Connector.ID == second.Connector.ID {
		t.Fatal("connector identity was reused")
	}
}

func TestConnectorRepositoryCapacity(t *testing.T) {
	ctx := context.Background()

	repository, _ := openTestConnectorRepository(t)

	for index := 0; index < MaxStoredConnectors; index++ {
		createTestRepositoryConnector(t, repository)
	}

	_, err := repository.Create(
		ctx,
		testRepositoryConnectorConfig(),
	)

	if !errors.Is(err, ErrConnectorLimit) {
		t.Fatal("connector capacity limit was not enforced")
	}

	states, err := repository.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(states) != MaxStoredConnectors {
		t.Fatal("incorrect persisted connector count")
	}
}

func TestConnectorRepositoryCreateTransactionRollback(
	t *testing.T,
) {
	ctx := context.Background()

	repository, db := openTestConnectorRepository(t)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	state, err := repository.createTx(
		ctx,
		tx,
		testRepositoryConnectorConfig(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	_, err = repository.Get(
		ctx,
		state.Connector.ID,
	)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("rolled-back connector remained persisted")
	}
}
func TestConnectorRepositoryEmptyList(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	states, err := repository.List(
		context.Background(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if states == nil || len(states) != 0 {
		t.Fatal("empty connector list was not preserved")
	}
}

func TestConnectorRepositoryListOrder(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	now := time.Now().UTC().Truncate(time.Millisecond)

	repository.now = func() time.Time {
		return now
	}

	// All connectors receive the same timestamp.
	for index := 0; index < 5; index++ {
		createTestRepositoryConnector(t, repository)
	}

	now = now.Add(time.Second)

	last := createTestRepositoryConnector(t, repository)

	states, err := repository.List(
		context.Background(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(states) != 6 {
		t.Fatal("incorrect connector list length")
	}

	for index := 1; index < 5; index++ {
		if states[index-1].Connector.ID >=
			states[index].Connector.ID {
			t.Fatal("connector identity ordering is unstable")
		}
	}

	if states[5].Connector.ID != last.Connector.ID {
		t.Fatal("connector creation ordering is incorrect")
	}
}

func TestConnectorRepositoryRejectsInvalidStoredConfiguration(
	t *testing.T,
) {
	ctx := context.Background()

	repository, db := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, repository)

	// The database checks address representation,
	// but not full IPv4 address semantics.
	_, err := db.Exec(`
		UPDATE connectors
		SET address = '999.1.1.1'
		WHERE id = ?
	`,
		state.Connector.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repository.Get(
		ctx,
		state.Connector.ID,
	)

	if !errors.Is(err, ErrInvalidStoredConnector) {
		t.Fatal("invalid stored configuration accepted")
	}

	states, err := repository.List(ctx)

	if states != nil ||
		!errors.Is(err, ErrInvalidStoredConnector) {
		t.Fatal("invalid stored configuration returned partial list")
	}
}

func TestConnectorRepositoryPreservesGenerationHistory(
	t *testing.T,
) {
	ctx := context.Background()

	repository, db := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, repository)

	// Simulate a connector whose previously
	// provisioned credentials have been removed.
	_, err := db.Exec(`
		UPDATE connectors
		SET credential_generation = 3,
			revision = 4
		WHERE id = ?
	`,
		state.Connector.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	stored, err := repository.Get(
		ctx,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored.Generation != 3 ||
		stored.Provisioned ||
		stored.Connector.Revision != 4 {
		t.Fatal("credential generation history was lost")
	}
}
func TestConnectorRepositoryCanceledOperations(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, repository)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	_, err := repository.Create(
		ctx,
		testRepositoryConnectorConfig(),
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled connector creation accepted")
	}

	_, err = repository.Get(
		ctx,
		state.Connector.ID,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled connector retrieval accepted")
	}

	states, err := repository.List(ctx)

	if states != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled connector listing accepted")
	}
}

func TestConnectorRepositoryUnavailable(t *testing.T) {
	ctx := context.Background()

	for _, repository := range []*Repository{
		nil,
		{},
		NewRepository(nil),
	} {
		_, err := repository.Create(
			ctx,
			testRepositoryConnectorConfig(),
		)

		if !errors.Is(
			err,
			ErrConnectorRepositoryUnavailable,
		) {
			t.Fatal("unavailable repository accepted creation")
		}

		_, err = repository.Get(
			ctx,
			"00000000-0000-4000-8000-000000000001",
		)

		if !errors.Is(
			err,
			ErrConnectorRepositoryUnavailable,
		) {
			t.Fatal("unavailable repository accepted retrieval")
		}

		states, err := repository.List(ctx)

		if states != nil || !errors.Is(
			err,
			ErrConnectorRepositoryUnavailable,
		) {
			t.Fatal("unavailable repository accepted listing")
		}
	}
}

func TestConnectorRepositoryClosedDatabase(t *testing.T) {
	repository, db := openTestConnectorRepository(t)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	_, err := repository.Create(
		context.Background(),
		testRepositoryConnectorConfig(),
	)

	if !errors.Is(err, ErrConnectorRepositoryFailure) {
		t.Fatal("database failure incorrectly classified")
	}
}
