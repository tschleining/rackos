package proxmox

import (
	"context"
	"errors"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

// RequestError describes a sanitized Proxmox
// API request failure.
//
// It never retains a raw upstream error,
// response body, URL, or authorization value.
type RequestError struct {
	classification connectors.CollectionClassification

	status int
}

func (failure *RequestError) Error() string {
	if failure == nil {
		return "Proxmox API request failed"
	}

	return "Proxmox API request failed: " +
		string(failure.classification)
}

// HTTPStatus returns the original HTTP status
// for HTTP-level failures.
//
// A zero value means no HTTP status is available.
func (failure *RequestError) HTTPStatus() int {
	if failure == nil {
		return 0
	}

	return failure.status
}

// ClassifyError converts an API operation failure
// into the shared connector collection vocabulary.
//
// Cancellation is returned separately because a
// canceled collection must not produce a normal
// collection result.
//
// The collector must additionally check its parent
// context before publishing any result.
func ClassifyError(
	err error,
) (connectors.CollectionClassification, error) {
	if err == nil {
		return connectors.CollectionSuccess, nil
	}

	switch {
	case errors.Is(err, context.Canceled):
		return "", context.Canceled

	case errors.Is(err, context.DeadlineExceeded):
		return connectors.CollectionTimeout, nil

	case errors.Is(err, outbound.ErrDestinationDenied):
		return connectors.CollectionPolicyDenied, nil

	case errors.Is(err, outbound.ErrDialRefused),
		errors.Is(err, outbound.ErrDialNetworkFailure):

		return connectors.CollectionNetworkFailure, nil

	case errors.Is(
		err,
		connectors.ErrTLSVerificationFailed,
	):
		return connectors.CollectionTLSVerificationFailure, nil

	case errors.Is(
		err,
		connectors.ErrCertificateTrustUnavailable,
	),
		errors.Is(
			err,
			connectors.ErrInvalidCertificateTrust,
		):

		return connectors.CollectionTrustUnavailable, nil

	case errors.Is(
		err,
		connectors.ErrHTTPSResponseTooLarge,
	),
		errors.Is(err, ErrResourceLimit):

		return connectors.CollectionResourceLimit, nil

	case errors.Is(
		err,
		connectors.ErrInvalidHTTPSResponse,
	),
		errors.Is(err, ErrInvalidResponse):

		return connectors.CollectionInvalidResponse, nil

	case errors.Is(err, ErrInvalidCredential),
		errors.Is(err, ErrInvalidCredentialEncoding),
		errors.Is(
			err,
			connectors.ErrConnectorCredentialRequired,
		),
		errors.Is(
			err,
			connectors.ErrCredentialDecryptionFailed,
		),
		errors.Is(
			err,
			connectors.ErrCredentialKeyUnavailable,
		),
		errors.Is(
			err,
			connectors.ErrCredentialKeyMismatch,
		),
		errors.Is(
			err,
			connectors.ErrCredentialCipherUnavailable,
		),
		errors.Is(
			err,
			connectors.ErrInvalidProtectedCredential,
		),
		errors.Is(
			err,
			connectors.ErrCredentialGenerationMismatch,
		),
		errors.Is(
			err,
			connectors.ErrCredentialRecordInconsistent,
		),
		errors.Is(
			err,
			connectors.ErrCredentialKeyUnsafe,
		),
		errors.Is(
			err,
			connectors.ErrInvalidCredentialKey,
		):

		return connectors.CollectionCredentialUnavailable, nil
	}

	var failure *RequestError

	if errors.As(err, &failure) &&
		failure != nil {
		switch failure.classification {
		case connectors.CollectionTimeout,
			connectors.CollectionNetworkFailure,
			connectors.CollectionTLSVerificationFailure,
			connectors.CollectionPolicyDenied,
			connectors.CollectionAuthenticationFailed,
			connectors.CollectionAuthorizationDenied,
			connectors.CollectionHTTPStatusFailure,
			connectors.CollectionInvalidResponse,
			connectors.CollectionResourceLimit,
			connectors.CollectionCredentialUnavailable,
			connectors.CollectionTrustUnavailable,
			connectors.CollectionInternalFailure:

			return failure.classification, nil
		}
	}

	// Unexpected failures must not be interpreted
	// as successful observations or expose raw
	// external diagnostic information.
	return connectors.CollectionInternalFailure, nil
}

// sanitizeRequestError discards raw transport
// diagnostics while preserving their bounded
// collection classification.
func sanitizeRequestError(err error) error {
	if err == nil {
		return nil
	}

	classification, cancellationErr :=
		ClassifyError(err)

	if cancellationErr != nil {
		return cancellationErr
	}

	if classification == connectors.CollectionTimeout {
		return context.DeadlineExceeded
	}

	return &RequestError{
		classification: classification,
	}
}
