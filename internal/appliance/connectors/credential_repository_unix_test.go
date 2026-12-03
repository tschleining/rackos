//go:build linux || darwin

package connectors

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func openTestCredentialRepository(
	t *testing.T,
) (*CredentialKeyRepository, *sql.DB, string) {
	t.Helper()

	dir := filepath.Join(t.TempDir(), "data")

	db, err := database.Open(
		context.Background(),
		dir,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	return NewCredentialKeyRepository(db), db, dir
}

func requireCredentialRepositoryInitialization(
	t *testing.T,
	repository *CredentialKeyRepository,
) {
	t.Helper()

	if err := repository.Initialize(
		context.Background(),
	); err != nil {
		t.Fatal(err)
	}
}

func requirePersistedKeyState(
	t *testing.T,
	db *sql.DB,
) persistedCredentialKeyState {
	t.Helper()

	state, err := readPersistedCredentialKeyState(
		context.Background(),
		db,
	)

	if err != nil {
		t.Fatal(err)
	}

	return state
}

func requireEncryptionReservationCount(
	t *testing.T,
	db *sql.DB,
	expected int64,
) {
	t.Helper()

	state := requirePersistedKeyState(t, db)

	if state.metadata == nil ||
		state.metadata.EncryptionReservations != expected {
		t.Fatal("unexpected persistent encryption reservation count")
	}
}

func protectTestRepositoryCredential(
	ctx context.Context,
	repository *CredentialKeyRepository,
) (ProtectedCredentialRecord, error) {
	return repository.Protect(
		ctx,
		validConnector(),
		1,
		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},
		[]byte("synthetic protected credential"),
	)
}
func TestCredentialRepositoryInitialization(t *testing.T) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	state := requirePersistedKeyState(t, db)

	if state.started ||
		state.metadata != nil ||
		state.historyCount != 0 {
		t.Fatal("unexpected initial credential key state")
	}

	protector, err := repository.LoadProtector(ctx)

	if protector != nil ||
		!errors.Is(err, ErrCredentialKeyUnavailable) {
		t.Fatal("loading initialized an absent key")
	}

	_, err = os.Lstat(
		filepath.Join(dir, CredentialKeyDirectory),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("key storage was unexpectedly created")
	}

	requireCredentialRepositoryInitialization(t, repository)

	state = requirePersistedKeyState(t, db)

	if !state.started || state.metadata == nil {
		t.Fatal("key association was not persisted")
	}

	key, err := LoadCredentialKey(dir)
	if err != nil {
		t.Fatal(err)
	}

	if state.metadata.Fingerprint != key.Fingerprint {
		t.Fatal("persistent key fingerprint does not match")
	}

	requireEncryptionReservationCount(t, db, 0)

	protector, err = repository.LoadProtector(ctx)

	if err != nil || protector == nil {
		t.Fatal("initialized key could not be loaded")
	}

	if err := repository.Initialize(ctx); !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("existing key permitted reinitialization")
	}
}

func TestCredentialRepositoryRestartPersistence(t *testing.T) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	record, err := protectTestRepositoryCredential(
		ctx,
		repository,
	)
	if err != nil {
		t.Fatal(err)
	}

	before := requirePersistedKeyState(t, db)

	requireEncryptionReservationCount(t, db, 1)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.OpenExisting(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	repository = NewCredentialKeyRepository(reopened)

	after := requirePersistedKeyState(t, reopened)

	if !after.started ||
		after.metadata == nil ||
		after.metadata.Fingerprint != before.metadata.Fingerprint {
		t.Fatal("key association changed after restart")
	}

	requireEncryptionReservationCount(t, reopened, 1)

	protector, err := repository.LoadProtector(ctx)
	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.Open(
		validConnector(),
		1,
		record,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("restarted appliance could not decrypt credential")
	}

	_, err = protectTestRepositoryCredential(ctx, repository)
	if err != nil {
		t.Fatal(err)
	}

	requireEncryptionReservationCount(t, reopened, 2)
}
func TestCredentialRepositoryInterruptedInitialization(t *testing.T) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	dataDir, err := repository.beginInitialization(ctx)
	if err != nil {
		t.Fatal(err)
	}

	expectedInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}

	actualInfo, err := os.Stat(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(expectedInfo, actualInfo) {
		t.Fatalf(
			"incorrect key storage directory: expected %q, got %q",
			dir,
			dataDir,
		)
	}

	// Simulate interruption after committing the
	// initialization marker but before key creation.
	state := requirePersistedKeyState(t, db)

	if !state.started || state.metadata != nil {
		t.Fatal("initialization marker was not committed")
	}

	repository = NewCredentialKeyRepository(db)

	protector, err := repository.LoadProtector(ctx)

	if protector != nil || err == nil {
		t.Fatal("interrupted initialization permitted key loading")
	}

	if err := repository.Initialize(ctx); !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("interrupted initialization permitted retry")
	}

	_, err = os.Lstat(
		filepath.Join(dir, CredentialKeyDirectory),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted initialization created key storage")
	}
}

func TestCredentialRepositoryMissingKey(t *testing.T) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	before := requirePersistedKeyState(t, db)

	// Remove only the temporary test database's
	// credential key directory.
	if err := os.RemoveAll(
		filepath.Join(dir, CredentialKeyDirectory),
	); err != nil {
		t.Fatal(err)
	}

	protector, err := repository.LoadProtector(ctx)

	if protector != nil || err == nil {
		t.Fatal("missing filesystem key permitted loading")
	}

	if err := repository.Initialize(ctx); !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("missing key permitted reinitialization")
	}

	_, err = protectTestRepositoryCredential(ctx, repository)
	if err == nil {
		t.Fatal("encryption permitted without filesystem key")
	}

	after := requirePersistedKeyState(t, db)

	if after.metadata == nil ||
		after.metadata.Fingerprint != before.metadata.Fingerprint {
		t.Fatal("missing key changed persistent fingerprint")
	}

	_, err = os.Lstat(
		filepath.Join(dir, CredentialKeyDirectory),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing key storage was recreated")
	}
}

func TestCredentialRepositoryMismatchedKey(t *testing.T) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	before := requirePersistedKeyState(t, db)

	path := filepath.Join(
		dir,
		CredentialKeyDirectory,
		CredentialKeyFilename,
	)

	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)

	key[0] ^= 0x01

	if err := os.WriteFile(path, key, 0600); err != nil {
		t.Fatal(err)
	}

	protector, err := repository.LoadProtector(ctx)

	if protector != nil || err == nil {
		t.Fatal("mismatched filesystem key was accepted")
	}

	_, err = protectTestRepositoryCredential(ctx, repository)
	if err == nil {
		t.Fatal("mismatched key permitted encryption")
	}

	after := requirePersistedKeyState(t, db)

	if after.metadata == nil ||
		after.metadata.Fingerprint != before.metadata.Fingerprint {
		t.Fatal("mismatched key changed persistent association")
	}
}
func TestCredentialRepositoryEncryptionReservations(t *testing.T) {
	ctx := context.Background()
	repository, db, _ := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	for count := int64(1); count <= 5; count++ {
		record, err := protectTestRepositoryCredential(
			ctx,
			repository,
		)
		if err != nil {
			t.Fatal(err)
		}

		if len(record.Envelope) == 0 {
			t.Fatal("encryption returned no protected envelope")
		}

		requireEncryptionReservationCount(t, db, count)
	}

	// Loading a protector does not perform encryption.
	for index := 0; index < 3; index++ {
		protector, err := repository.LoadProtector(ctx)

		if err != nil || protector == nil {
			t.Fatal("credential protector could not be loaded")
		}
	}

	requireEncryptionReservationCount(t, db, 5)
}

func TestCredentialRepositoryEncryptionBudgetExhaustion(t *testing.T) {
	ctx := context.Background()
	repository, db, _ := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	record, err := protectTestRepositoryCredential(ctx, repository)
	if err != nil {
		t.Fatal(err)
	}

	// Advance the synthetic test database to one
	// reservation below the configured limit.
	_, err = db.ExecContext(ctx, `
		UPDATE connector_key_metadata
		SET encryption_reservations = ?
		WHERE id = 1
	`,
		MaxCredentialEncryptionReservations-1,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = protectTestRepositoryCredential(ctx, repository)
	if err != nil {
		t.Fatal(err)
	}

	requireEncryptionReservationCount(
		t,
		db,
		MaxCredentialEncryptionReservations,
	)

	_, err = protectTestRepositoryCredential(ctx, repository)

	if !errors.Is(err, ErrCredentialEncryptionBudgetExhausted) {
		t.Fatal("exhausted encryption budget permitted encryption")
	}

	requireEncryptionReservationCount(
		t,
		db,
		MaxCredentialEncryptionReservations,
	)

	// Budget exhaustion prohibits encryption,
	// not decryption of existing credentials.
	protector, err := repository.LoadProtector(ctx)
	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.Open(
		validConnector(),
		1,
		record,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("budget exhaustion prevented credential recovery")
	}
}

func TestCredentialRepositoryCanceledEncryption(t *testing.T) {
	repository, db, _ := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := protectTestRepositoryCredential(ctx, repository)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled encryption operation was accepted")
	}

	requireEncryptionReservationCount(t, db, 0)
}
func TestCredentialRepositoryInitializationRequiresDurability(
	t *testing.T,
) {
	ctx := context.Background()
	repository, db, dir := openTestCredentialRepository(t)

	if _, err := db.ExecContext(
		ctx,
		"PRAGMA synchronous = NORMAL",
	); err != nil {
		t.Fatal(err)
	}

	err := repository.Initialize(ctx)

	if !errors.Is(err, ErrCredentialKeyDurabilityUnavailable) {
		t.Fatal("initialization accepted insufficient durability")
	}

	state := requirePersistedKeyState(t, db)

	if state.started || state.metadata != nil {
		t.Fatal("rejected initialization modified persistent state")
	}

	_, err = os.Lstat(
		filepath.Join(dir, CredentialKeyDirectory),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected initialization created key storage")
	}
}

func TestCredentialRepositoryEncryptionRequiresDurability(
	t *testing.T,
) {
	ctx := context.Background()
	repository, db, _ := openTestCredentialRepository(t)

	requireCredentialRepositoryInitialization(t, repository)

	if _, err := db.ExecContext(
		ctx,
		"PRAGMA synchronous = NORMAL",
	); err != nil {
		t.Fatal(err)
	}

	_, err := protectTestRepositoryCredential(ctx, repository)

	if !errors.Is(err, ErrCredentialKeyDurabilityUnavailable) {
		t.Fatal("encryption accepted insufficient durability")
	}

	requireEncryptionReservationCount(t, db, 0)

	if _, err := db.ExecContext(
		ctx,
		"PRAGMA synchronous = FULL",
	); err != nil {
		t.Fatal(err)
	}

	_, err = protectTestRepositoryCredential(ctx, repository)
	if err != nil {
		t.Fatal(err)
	}

	requireEncryptionReservationCount(t, db, 1)
}
