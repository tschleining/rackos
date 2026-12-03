package connectors

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const MaxStoredConnectors = 32

var (
	ErrConnectorRepositoryUnavailable = errors.New(
		"connector repository unavailable",
	)

	ErrConnectorRepositoryFailure = errors.New(
		"connector repository operation failed",
	)

	ErrConnectorNotFound = errors.New(
		"connector not found",
	)

	ErrInvalidConnectorID = errors.New(
		"invalid connector identity",
	)

	ErrConnectorLimit = errors.New(
		"connector capacity reached",
	)

	ErrInvalidStoredConnector = errors.New(
		"invalid stored connector",
	)
)

// Repository provides trusted internal access
// to persistent connector configuration.
//
// Administrative authorization and outbound
// destination authorization are separate concerns.
type Repository struct {
	db  *sql.DB
	now func() time.Time
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{
		db:  db,
		now: time.Now,
	}
}

func (r *Repository) available() bool {
	return r != nil &&
		r.db != nil &&
		r.now != nil
}

func connectorRepositoryError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return ErrConnectorRepositoryFailure
}

// generateConnectorID generates a canonical
// appliance-owned UUID version 4.
func generateConnectorID() (string, error) {
	var b [16]byte

	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrConnectorRepositoryFailure
	}

	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	return fmt.Sprintf(
		"%x-%x-%x-%x-%x",
		b[0:4],
		b[4:6],
		b[6:8],
		b[8:10],
		b[10:16],
	), nil
}

// Create persists a new disabled and
// unprovisioned connector.
func (r *Repository) Create(
	ctx context.Context,
	cfg ConnectorConfig,
) (ConnectorCredentialState, error) {
	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	if !r.available() {
		return ConnectorCredentialState{},
			ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := r.createTx(ctx, tx, cfg)
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	if err := tx.Commit(); err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	return state, nil
}

// createTx creates a connector within a
// caller-owned transaction.
//
// The caller is responsible for committing
// or rolling back the transaction.
func (r *Repository) createTx(
	ctx context.Context,
	tx *sql.Tx,
	cfg ConnectorConfig,
) (ConnectorCredentialState, error) {
	if err := cfg.Validate(); err != nil {
		return ConnectorCredentialState{}, err
	}

	if cfg.Enabled {
		return ConnectorCredentialState{},
			ErrInvalidConnectorConfig
	}

	id, err := generateConnectorID()
	if err != nil {
		return ConnectorCredentialState{}, err
	}

	now := r.now().UTC().Truncate(time.Millisecond)

	state := ConnectorCredentialState{
		Connector: Connector{
			ID:        id,
			Revision:  1,
			Config:    cfg,
			CreatedAt: now,
			UpdatedAt: now,
		},

		Generation:  0,
		Provisioned: false,
	}

	if err := state.Validate(); err != nil {
		return ConnectorCredentialState{}, err
	}

	// Capacity enforcement occurs within the
	// insertion statement.
	result, err := tx.ExecContext(ctx, `
		INSERT INTO connectors (
			id,
			revision,
			name,
			type,
			address,
			port,
			server_name,
			interval_seconds,
			timeout_seconds,
			enabled,
			credential_generation,
			active_credential_generation,
			created_at,
			updated_at
		)
		SELECT
			?, 1, ?, ?, ?, ?, ?, ?, ?,
			0, 0, NULL, ?, ?
		WHERE (
			SELECT COUNT(*) FROM connectors
		) < ?
	`,
		id,
		cfg.Name,
		string(cfg.Type),
		cfg.Address.String(),
		int64(cfg.Port),
		cfg.ServerName,
		int64(cfg.Interval/time.Second),
		int64(cfg.Timeout/time.Second),
		now.UnixMilli(),
		now.UnixMilli(),
		MaxStoredConnectors,
	)

	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	switch affected {
	case 0:
		return ConnectorCredentialState{},
			ErrConnectorLimit

	case 1:
		return state, nil

	default:
		return ConnectorCredentialState{},
			ErrConnectorRepositoryFailure
	}
}
