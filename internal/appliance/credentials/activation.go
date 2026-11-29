package credentials

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrCredentialConflict = errors.New(
	"agent credential is already registered",
)

// Activate registers an agent-generated monitoring credential
// within the caller's existing database transaction.
//
// Only the credential hash is persisted.
//
// The caller must establish enrollment authorization before
// invoking this operation and must roll back on any error.
func Activate(
	ctx context.Context,
	tx *sql.Tx,
	deviceID string,
	token string,
) error {
	hash, err := tokenHash(token)
	if err != nil {
		return err
	}

	if tx == nil {
		return errors.New(
			"credential activation requires a transaction",
		)
	}

	result, err := tx.ExecContext(
		ctx,
		`INSERT INTO agent_credentials (
			device_id,
			token_hash,
			created_at
		) VALUES (?, ?, ?)
		ON CONFLICT(token_hash) DO NOTHING`,
		deviceID,
		hash[:],
		time.Now().UnixMilli(),
	)

	if err != nil {
		return fmt.Errorf(
			"activate agent credential: %w", err,
		)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf(
			"read credential activation result: %w", err,
		)
	}

	if affected != 1 {
		return ErrCredentialConflict
	}

	return nil
}
