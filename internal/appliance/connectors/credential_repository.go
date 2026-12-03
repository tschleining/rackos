package connectors

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"path/filepath"
)

var (
	ErrCredentialKeyRepositoryUnavailable = errors.New(
		"connector credential key repository unavailable",
	)

	ErrCredentialKeyRepositoryFailure = errors.New(
		"connector credential key repository operation failed",
	)

	ErrCredentialKeyDurabilityUnavailable = errors.New(
		"connector credential key durability unavailable",
	)
)

// CredentialKeyRepository associates filesystem
// key material with authoritative database state.
//
// The database connection remains owned by
// the appliance.
//
// The zero value is unavailable.
type CredentialKeyRepository struct {
	db *sql.DB
}

func NewCredentialKeyRepository(
	db *sql.DB,
) *CredentialKeyRepository {
	return &CredentialKeyRepository{
		db: db,
	}
}

type persistedCredentialKeyState struct {
	started bool

	metadata *CredentialKeyMetadata

	historyCount int64

	dataDir string
}

type credentialKeyQueryer interface {
	QueryRowContext(
		context.Context,
		string,
		...any,
	) *sql.Row
}

// credentialRepositoryError prevents raw database
// diagnostics from escaping the credential subsystem.
func credentialRepositoryError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return ErrCredentialKeyRepositoryFailure
}

// readPersistedCredentialKeyState obtains lifecycle
// metadata from one consistent database observation.
//
// The key storage location is derived from the active
// main database path rather than a separately supplied
// data directory.
func readPersistedCredentialKeyState(
	ctx context.Context,
	queryer credentialKeyQueryer,
) (persistedCredentialKeyState, error) {
	var state persistedCredentialKeyState

	var started int64
	var keyID sql.NullInt64
	var fingerprint []byte
	var reservations sql.NullInt64
	var databasePath string

	err := queryer.QueryRowContext(ctx, `
		SELECT
			i.started,
			m.id,
			m.fingerprint,
			m.encryption_reservations,
			(
				SELECT COUNT(*)
				FROM connectors
				WHERE credential_generation > 0
			),
			(
				SELECT file
				FROM pragma_database_list
				WHERE name = 'main'
			)
		FROM connector_key_initialization AS i
		LEFT JOIN connector_key_metadata AS m
			ON m.id = 1
		WHERE i.id = 1
	`).Scan(
		&started,
		&keyID,
		&fingerprint,
		&reservations,
		&state.historyCount,
		&databasePath,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return persistedCredentialKeyState{},
			ErrCredentialKeyStateInconsistent
	}

	if err != nil {
		return persistedCredentialKeyState{},
			credentialRepositoryError(ctx)
	}

	if started != 0 && started != 1 {
		return persistedCredentialKeyState{},
			ErrCredentialKeyStateInconsistent
	}

	if state.historyCount < 0 ||
		databasePath == "" ||
		!filepath.IsAbs(databasePath) {
		return persistedCredentialKeyState{},
			ErrCredentialKeyStateInconsistent
	}

	state.started = started == 1
	state.dataDir = filepath.Dir(databasePath)

	if !keyID.Valid {
		if len(fingerprint) != 0 ||
			reservations.Valid ||
			state.historyCount != 0 {
			return persistedCredentialKeyState{},
				ErrCredentialKeyStateInconsistent
		}

		return state, nil
	}

	if !state.started ||
		keyID.Int64 != 1 ||
		len(fingerprint) != sha256.Size ||
		!reservations.Valid {
		return persistedCredentialKeyState{},
			ErrCredentialKeyStateInconsistent
	}

	metadata := CredentialKeyMetadata{
		EncryptionReservations: reservations.Int64,
	}

	copy(metadata.Fingerprint[:], fingerprint)

	if err := metadata.Validate(); err != nil {
		return persistedCredentialKeyState{}, err
	}

	if state.historyCount >
		metadata.EncryptionReservations {
		return persistedCredentialKeyState{},
			ErrCredentialKeyStateInconsistent
	}

	state.metadata = &metadata

	return state, nil
}

// beginDurableTransaction verifies the SQLite
// connection settings on the transaction's
// actual connection.
//
// Production key metadata writes require WAL
// journaling, FULL or stronger synchronization,
// and foreign key enforcement.
func (repository *CredentialKeyRepository) beginDurableTransaction(
	ctx context.Context,
) (*sql.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if repository == nil || repository.db == nil {
		return nil, ErrCredentialKeyRepositoryUnavailable
	}

	tx, err := repository.db.BeginTx(ctx, nil)

	if err != nil {
		return nil, credentialRepositoryError(ctx)
	}

	var journalMode string
	var synchronous int
	var foreignKeys int

	if err := tx.QueryRowContext(
		ctx,
		"PRAGMA main.journal_mode",
	).Scan(&journalMode); err != nil {
		_ = tx.Rollback()

		return nil, credentialRepositoryError(ctx)
	}

	if err := tx.QueryRowContext(
		ctx,
		"PRAGMA main.synchronous",
	).Scan(&synchronous); err != nil {
		_ = tx.Rollback()

		return nil, credentialRepositoryError(ctx)
	}

	if err := tx.QueryRowContext(
		ctx,
		"PRAGMA foreign_keys",
	).Scan(&foreignKeys); err != nil {
		_ = tx.Rollback()

		return nil, credentialRepositoryError(ctx)
	}

	if journalMode != "wal" ||
		synchronous < 2 ||
		foreignKeys != 1 {
		_ = tx.Rollback()

		return nil, ErrCredentialKeyDurabilityUnavailable
	}

	return tx, nil
}

func requireCredentialRepositoryWrite(
	ctx context.Context,
	result sql.Result,
	err error,
) error {
	if err != nil {
		return credentialRepositoryError(ctx)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		return credentialRepositoryError(ctx)
	}

	if affected != 1 {
		return ErrCredentialKeyStateInconsistent
	}

	return nil
}
