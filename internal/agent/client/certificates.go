package client

import (
	"bytes"
	"context"
	"errors"
	"math"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var ErrInvalidCertificateResponse = errors.New(
	"invalid appliance certificate response",
)

func (c *Client) RequestCertificate(
	ctx context.Context,
	enrolled state.State,
	saved state.CertificateState,
) (*state.ClientCertificate, error) {
	if err := saved.Validate(enrolled); err != nil {
		return nil, err
	}

	if saved.Pending == nil {
		return nil, state.ErrInvalidCertificateState
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		requestTimeout,
	)
	defer cancel()

	ctx = withToken(
		ctx,
		enrolled.AgentToken,
	)

	var (
		response *rackosv1.AgentCertificateResponse
		err      error
	)

	expectedGeneration := int64(1)

	if saved.Current == nil {
		response, err =
			c.service.ProvisionCertificate(
				ctx,
				&rackosv1.ProvisionCertificateRequest{
					DeviceId: enrolled.DeviceID,
					CsrDer:   saved.Pending.CSRDER,
				},
			)
	} else {
		if saved.Current.Generation == math.MaxInt64 {
			return nil, state.ErrInvalidCertificateState
		}

		expectedGeneration =
			saved.Current.Generation + 1

		response, err =
			c.service.RenewCertificate(
				ctx,
				&rackosv1.RenewCertificateRequest{
					DeviceId: enrolled.DeviceID,
					CsrDer:   saved.Pending.CSRDER,
				},
			)
	}

	if err != nil {
		// Never expose arbitrary remote error messages
		// through local credential lifecycle logs.
		return nil, status.Error(
			status.Code(err),
			"certificate request rejected",
		)
	}

	if response == nil ||
		response.GetDeviceId() != enrolled.DeviceID ||
		response.GetInstallationId() != enrolled.InstallationID ||
		response.GetGeneration() != expectedGeneration ||
		len(response.GetCertificateDer()) == 0 ||
		len(response.GetCertificateDer()) > 8192 {
		return nil, ErrInvalidCertificateResponse
	}

	replacement := &state.ClientCertificate{
		Generation: expectedGeneration,

		PrivateKeyDER: bytes.Clone(
			saved.Pending.PrivateKeyDER,
		),

		CertificateDER: bytes.Clone(
			response.GetCertificateDer(),
		),
	}

	now := time.Now().UTC()

	pair, err := replacement.TLSCertificate(
		enrolled,
		now,
	)

	if err != nil {
		return nil, ErrInvalidCertificateResponse
	}

	if !pair.Leaf.NotAfter.After(
		now.Add(state.CertificateRenewBefore),
	) {
		return nil, ErrInvalidCertificateResponse
	}

	if pair.Leaf.NotAfter.After(
		now.Add(30*24*time.Hour + 5*time.Minute),
	) {
		return nil, ErrInvalidCertificateResponse
	}

	if saved.Current != nil {
		previous, err :=
			saved.Current.TLSCertificate(
				enrolled,
				now,
			)

		if err != nil ||
			!pair.Leaf.NotAfter.After(
				previous.Leaf.NotAfter,
			) {
			return nil, ErrInvalidCertificateResponse
		}
	}

	return replacement, nil
}

func retryableCertificateError(
	err error,
) bool {
	switch status.Code(err) {
	case codes.Unavailable,
		codes.DeadlineExceeded,
		codes.ResourceExhausted,
		codes.Aborted,
		codes.Internal:
		return true

	default:
		return false
	}
}
