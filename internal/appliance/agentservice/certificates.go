package agentservice

import (
	"bytes"
	"context"
	"errors"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/pki"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Service) ProvisionCertificate(
	ctx context.Context,
	req *rackosv1.ProvisionCertificateRequest,
) (*rackosv1.AgentCertificateResponse, error) {
	ctx, cancel := context.WithTimeout(
		ctx,
		requestTimeout,
	)
	defer cancel()

	if _, err := agentTLSState(ctx); err != nil {
		return nil, err
	}

	token, err := bearerToken(ctx)

	if err != nil {
		return nil, err
	}

	if s.certificateRegistry == nil {
		return nil, status.Error(
			codes.Unavailable,
			"certificate provisioning unavailable",
		)
	}

	registration, err :=
		s.certificateRegistry.Provision(
			ctx,
			req.GetDeviceId(),
			token,
			req.GetCsrDer(),
		)

	if err != nil {
		return nil, certificateRPCError(ctx, err)
	}

	return s.certificateResponse(
		ctx,
		req.GetDeviceId(),
		registration,
	)
}

func (s *Service) RenewCertificate(
	ctx context.Context,
	req *rackosv1.RenewCertificateRequest,
) (*rackosv1.AgentCertificateResponse, error) {
	ctx, cancel := context.WithTimeout(
		ctx,
		requestTimeout,
	)
	defer cancel()

	certificate, err :=
		verifiedAgentCertificate(ctx)

	if err != nil {
		return nil, err
	}

	token, err := bearerToken(ctx)

	if err != nil {
		return nil, err
	}

	if s.certificateRegistry == nil {
		return nil, status.Error(
			codes.Unavailable,
			"certificate renewal unavailable",
		)
	}

	registration, err :=
		s.certificateRegistry.Renew(
			ctx,
			req.GetDeviceId(),
			token,
			certificate,
			req.GetCsrDer(),
		)

	if err != nil {
		return nil, certificateRPCError(ctx, err)
	}

	return s.certificateResponse(
		ctx,
		req.GetDeviceId(),
		registration,
	)
}

func (s *Service) certificateResponse(
	ctx context.Context,
	deviceID string,
	registration credentials.CertificateRegistration,
) (*rackosv1.AgentCertificateResponse, error) {
	certificate := registration.Certificate

	if certificate == nil ||
		registration.Generation <= 0 ||
		len(certificate.Raw) == 0 ||
		len(certificate.Raw) >
			credentials.MaxAgentCertificateBytes {
		return nil, internalError(ctx)
	}

	return &rackosv1.AgentCertificateResponse{
		DeviceId:       deviceID,
		InstallationId: s.installationID,
		Generation:     registration.Generation,
		CertificateDer: bytes.Clone(
			certificate.Raw,
		),
	}, nil
}

func certificateRPCError(
	ctx context.Context,
	err error,
) error {
	if ctx.Err() != nil {
		return status.FromContextError(
			ctx.Err(),
		).Err()
	}

	switch {
	case errors.Is(
		err,
		credentials.ErrUnauthenticated,
	):
		return status.Error(
			codes.Unauthenticated,
			"invalid agent credentials",
		)

	case errors.Is(err, pki.ErrInvalidAgentCSR):
		return status.Error(
			codes.InvalidArgument,
			"invalid certificate request",
		)

	case errors.Is(err, pki.ErrInvalidAgentIdentity):
		return status.Error(
			codes.InvalidArgument,
			"invalid agent identity",
		)

	case errors.Is(
		err,
		credentials.ErrCertificateConflict,
	):
		return status.Error(
			codes.FailedPrecondition,
			"certificate registration conflict",
		)

	case errors.Is(
		err,
		credentials.ErrCertificateRenewalNotDue,
	):
		return status.Error(
			codes.FailedPrecondition,
			"certificate renewal is not due",
		)

	default:
		return internalError(ctx)
	}
}
