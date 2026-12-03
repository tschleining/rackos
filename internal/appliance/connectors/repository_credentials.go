package connectors

import (
	"context"
	"database/sql"
	"errors"
)

// CollectionInput retrieves authoritative connector
// state and its corresponding protected credential
// record from one consistent database transaction.
//
// This is a trusted internal collection operation.
// It does not decrypt credential material or initiate
// external network operations.
func (r *Repository) CollectionInput(
	ctx context.Context,
	id string,
) (
	ConnectorCredentialState,
	*ProtectedCredentialRecord,
	error,
) {
	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, nil, err
	}

	if !r.available() {
		return ConnectorCredentialState{}, nil,
			ErrConnectorRepositoryUnavailable
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return ConnectorCredentialState{}, nil,
			connectorRepositoryError(ctx)
	}
	defer tx.Rollback()

	state, err := readConnectorState(ctx, tx, id)
	if err != nil {
		return ConnectorCredentialState{}, nil, err
	}

	record, err := readConnectorCredentialRecord(
		ctx,
		tx,
		state,
	)
	if err != nil {
		return ConnectorCredentialState{}, nil, err
	}

	if err := tx.Commit(); err != nil {
		return ConnectorCredentialState{}, nil,
			connectorRepositoryError(ctx)
	}

	if err := ctx.Err(); err != nil {
		return ConnectorCredentialState{}, nil, err
	}

	return state, record, nil
}

// readConnectorCredentialRecord retrieves protected
// credential material within the same transaction
// used to retrieve authoritative connector state.
func readConnectorCredentialRecord(
	ctx context.Context,
	queryer connectorStateQueryer,
	state ConnectorCredentialState,
) (*ProtectedCredentialRecord, error) {
	if err := state.Validate(); err != nil {
		return nil, ErrInvalidStoredConnector
	}

	var record ProtectedCredentialRecord
	var trustMode string
	var keyID int64

	err := queryer.QueryRowContext(ctx, `
		SELECT
			connector_id,
			generation,
			key_id,
			trust_mode,
			ca_bundle,
			envelope
		FROM connector_credentials
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	).Scan(
		&record.ConnectorID,
		&record.Generation,
		&keyID,
		&trustMode,
		&record.Trust.CABundle,
		&record.Envelope,
	)

	if errors.Is(err, sql.ErrNoRows) {
		if state.Provisioned {
			return nil, ErrCredentialRecordInconsistent
		}

		return nil, nil
	}

	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if !state.Provisioned ||
		record.ConnectorID != state.Connector.ID ||
		record.Generation != state.Generation ||
		keyID != 1 {
		return nil, ErrCredentialRecordInconsistent
	}

	if len(record.Envelope) < credentialEnvelopeOverhead+1 ||
		len(record.Envelope) > MaxCredentialEnvelopeBytes ||
		record.Envelope[0] != credentialEnvelopeVersion {
		return nil, ErrInvalidProtectedCredential
	}

	record.Trust.Mode = CertificateTrustMode(trustMode)

	switch record.Trust.Mode {
	case TrustModeSystem:
		if len(record.Trust.CABundle) != 0 {
			return nil, ErrInvalidCertificateTrust
		}

	case TrustModeCustom:
		if len(record.Trust.CABundle) == 0 ||
			len(record.Trust.CABundle) > MaxTrustBundleBytes {
			return nil, ErrInvalidCertificateTrust
		}

	default:
		return nil, ErrInvalidCertificateTrust
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return &record, nil
}
