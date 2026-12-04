package agentservice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/devices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	HeartbeatIntervalSeconds = 30
	requestTimeout           = 5 * time.Second
)

type Service struct {
	rackosv1.UnimplementedAgentServiceServer

	db                  *sql.DB
	repository          *devices.Repository
	installationID      string
	certificateRegistry *credentials.CertificateRegistry
}

func New(
	db *sql.DB,
	installationID string,
) *Service {
	return NewWithCertificateRegistry(
		db,
		installationID,
		nil,
	)
}

func NewWithCertificateRegistry(
	db *sql.DB,
	installationID string,
	registry *credentials.CertificateRegistry,
) *Service {
	return &Service{
		db:                  db,
		repository:          devices.NewRepository(db),
		installationID:      installationID,
		certificateRegistry: registry,
	}
}

func (s *Service) Enroll(
	_ context.Context,
	_ *rackosv1.EnrollRequest,
) (*rackosv1.EnrollResponse, error) {
	return nil, status.Error(
		codes.FailedPrecondition,
		"legacy enrollment is disabled; use approval-based enrollment",
	)
}

func (s *Service) Heartbeat(
	ctx context.Context,
	req *rackosv1.HeartbeatRequest,
) (*rackosv1.HeartbeatResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	token, err := bearerToken(ctx)
	if err != nil {
		return nil, err
	}

	deviceID := req.GetDeviceId()

	if deviceID == "" {
		return nil, status.Error(
			codes.Unauthenticated,
			"invalid agent credentials",
		)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internalError(ctx)
	}
	defer tx.Rollback()

	if err := credentials.Authenticate(
		ctx, tx, deviceID, token,
	); err != nil {
		if errors.Is(err, credentials.ErrUnauthenticated) {
			return nil, status.Error(
				codes.Unauthenticated,
				"invalid agent credentials",
			)
		}

		return nil, internalError(ctx)
	}

	repository := s.repository.WithTx(tx)

	if err := repository.Heartbeat(
		ctx, deviceID,
	); err != nil {
		return nil, internalError(ctx)
	}

	if err := tx.Commit(); err != nil {
		return nil, internalError(ctx)
	}

	return &rackosv1.HeartbeatResponse{
		HeartbeatIntervalSeconds: HeartbeatIntervalSeconds,
	}, nil
}

func bearerToken(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)

	if !ok {
		return "", status.Error(
			codes.Unauthenticated,
			"missing authorization",
		)
	}

	values := md.Get("authorization")

	if len(values) != 1 {
		return "", status.Error(
			codes.Unauthenticated,
			"invalid authorization",
		)
	}

	scheme, token, found := strings.Cut(values[0], " ")

	if !found ||
		!strings.EqualFold(scheme, "Bearer") ||
		token == "" ||
		len(token) > 128 {
		return "", status.Error(
			codes.Unauthenticated,
			"invalid authorization",
		)
	}

	return token, nil
}

func internalError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return status.FromContextError(err).Err()
	}

	return status.Error(
		codes.Internal,
		"agent operation failed",
	)
}
