package agentservice

import (
	"context"
	"database/sql"
	"errors"

	"github.com/tschleining/rackos/internal/appliance/credentials"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// authenticateAgent authorizes a telemetry operation
// using both the registered TLS client identity and
// the device's existing bearer credential.
//
// Authorization and telemetry persistence must share
// the same database transaction.
func (s *Service) authenticateAgent(
	ctx context.Context,
	tx *sql.Tx,
	deviceID string,
	token string,
) error {
	certificate, err := verifiedAgentCertificate(ctx)
	if err != nil {
		return err
	}

	// Missing certificate infrastructure must
	// never enable bearer-only authentication.
	if s.certificateRegistry == nil {
		return status.Error(
			codes.Unavailable,
			"agent authentication unavailable",
		)
	}

	err = s.certificateRegistry.Authenticate(
		ctx,
		tx,
		deviceID,
		token,
		certificate,
	)

	switch {
	case err == nil:
		return nil

	case errors.Is(err, credentials.ErrUnauthenticated):
		return status.Error(
			codes.Unauthenticated,
			"invalid agent credentials",
		)

	default:
		return internalError(ctx)
	}
}
