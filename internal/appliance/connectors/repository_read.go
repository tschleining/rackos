package connectors

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"
)

const connectorStateColumns = `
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
`

type connectorStateScanner interface {
	Scan(dest ...any) error
}

type connectorStateQueryer interface {
	QueryRowContext(
		context.Context,
		string,
		...any,
	) *sql.Row
}

// scanConnectorState validates persisted values
// before reconstructing shared connector state.
func scanConnectorState(
	row connectorStateScanner,
) (ConnectorCredentialState, error) {
	var state ConnectorCredentialState

	connector := &state.Connector
	cfg := &connector.Config

	var kind string
	var address string
	var port int64
	var interval int64
	var timeout int64
	var enabled int64
	var activeGeneration sql.NullInt64
	var createdAt int64
	var updatedAt int64

	err := row.Scan(
		&connector.ID,
		&connector.Revision,
		&cfg.Name,
		&kind,
		&address,
		&port,
		&cfg.ServerName,
		&interval,
		&timeout,
		&enabled,
		&state.Generation,
		&activeGeneration,
		&createdAt,
		&updatedAt,
	)

	if err != nil {
		return ConnectorCredentialState{}, err
	}

	// Validate integer ranges before narrowing
	// values or converting them to durations.
	if port < 1 ||
		port > 65535 ||
		interval < 30 ||
		interval > 86400 ||
		timeout < 1 ||
		timeout > 30 ||
		(enabled != 0 && enabled != 1) ||
		state.Generation < 0 ||
		createdAt < 0 ||
		createdAt > 253402300799999 ||
		updatedAt < createdAt ||
		updatedAt > 253402300799999 {
		return ConnectorCredentialState{},
			ErrInvalidStoredConnector
	}

	target, err := netip.ParseAddr(address)

	if err != nil || target.String() != address {
		return ConnectorCredentialState{},
			ErrInvalidStoredConnector
	}

	if activeGeneration.Valid &&
		(activeGeneration.Int64 < 1 ||
			activeGeneration.Int64 != state.Generation) {
		return ConnectorCredentialState{},
			ErrInvalidStoredConnector
	}

	cfg.Type = ConnectorType(kind)
	cfg.Address = target
	cfg.Port = uint16(port)

	cfg.Interval = time.Duration(interval) *
		time.Second

	cfg.Timeout = time.Duration(timeout) *
		time.Second

	cfg.Enabled = enabled == 1

	state.Provisioned = activeGeneration.Valid

	connector.CreatedAt = time.UnixMilli(createdAt).UTC()
	connector.UpdatedAt = time.UnixMilli(updatedAt).UTC()

	// Shared validation remains authoritative.
	if err := state.Validate(); err != nil {
		return ConnectorCredentialState{},
			ErrInvalidStoredConnector
	}

	return state, nil
}

// readConnectorState supports configuration reads
// from a database or caller-owned transaction.
func readConnectorState(
	ctx context.Context,
	queryer connectorStateQueryer,
	id string,
) (ConnectorCredentialState, error) {
	if !ValidConnectorID(id) {
		return ConnectorCredentialState{},
			ErrInvalidConnectorID
	}

	state, err := scanConnectorState(
		queryer.QueryRowContext(
			ctx,
			"SELECT "+connectorStateColumns+
				" FROM connectors WHERE id = ?",
			id,
		),
	)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ConnectorCredentialState{},
			ErrConnectorNotFound

	case errors.Is(err, ErrInvalidStoredConnector):
		return ConnectorCredentialState{}, err

	case err != nil:
		return ConnectorCredentialState{},
			connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	return state, nil
}

// Get retrieves validated connector configuration
// and credential provisioning metadata.
//
// It does not retrieve protected credential material.
func (r *Repository) Get(
	ctx context.Context,
	id string,
) (ConnectorCredentialState, error) {
	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, err
	}

	if !r.available() {
		return ConnectorCredentialState{},
			ErrConnectorRepositoryUnavailable
	}

	return readConnectorState(ctx, r.db, id)
}

// List retrieves all configured connectors
// in deterministic creation order.
//
// No protected credential records are retrieved.
func (r *Repository) List(
	ctx context.Context,
) ([]ConnectorCredentialState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if !r.available() {
		return nil, ErrConnectorRepositoryUnavailable
	}

	rows, err := r.db.QueryContext(
		ctx,
		"SELECT "+connectorStateColumns+`
		FROM connectors
		ORDER BY created_at, id
		LIMIT ?`,
		MaxStoredConnectors+1,
	)

	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}
	defer rows.Close()

	states := make([]ConnectorCredentialState, 0)

	for rows.Next() {
		if len(states) >= MaxStoredConnectors {
			return nil, ErrInvalidStoredConnector
		}

		state, err := scanConnectorState(rows)

		if errors.Is(err, ErrInvalidStoredConnector) {
			return nil, err
		}

		if err != nil {
			return nil, connectorRepositoryError(ctx)
		}

		states = append(states, state)
	}

	if err := rows.Err(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := rows.Close(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return states, nil
}
