package proxmox

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error

		want connectors.CollectionClassification
	}{
		{
			"success",
			nil,
			connectors.CollectionSuccess,
		},
		{
			"timeout",
			context.DeadlineExceeded,
			connectors.CollectionTimeout,
		},
		{
			"destination denied",
			outbound.ErrDestinationDenied,
			connectors.CollectionPolicyDenied,
		},
		{
			"connection refused",
			outbound.ErrDialRefused,
			connectors.CollectionNetworkFailure,
		},
		{
			"network failure",
			outbound.ErrDialNetworkFailure,
			connectors.CollectionNetworkFailure,
		},
		{
			"TLS verification",
			connectors.ErrTLSVerificationFailed,
			connectors.CollectionTLSVerificationFailure,
		},
		{
			"trust unavailable",
			connectors.ErrCertificateTrustUnavailable,
			connectors.CollectionTrustUnavailable,
		},
		{
			"invalid trust",
			connectors.ErrInvalidCertificateTrust,
			connectors.CollectionTrustUnavailable,
		},
		{
			"response limit",
			connectors.ErrHTTPSResponseTooLarge,
			connectors.CollectionResourceLimit,
		},
		{
			"invalid HTTPS response",
			connectors.ErrInvalidHTTPSResponse,
			connectors.CollectionInvalidResponse,
		},
		{
			"invalid API response",
			ErrInvalidResponse,
			connectors.CollectionInvalidResponse,
		},
		{
			"invalid credential",
			ErrInvalidCredential,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"invalid credential encoding",
			ErrInvalidCredentialEncoding,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"missing credential",
			connectors.ErrConnectorCredentialRequired,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"credential authentication failure",
			connectors.ErrCredentialDecryptionFailed,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"missing encryption key",
			connectors.ErrCredentialKeyUnavailable,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"incorrect encryption key",
			connectors.ErrCredentialKeyMismatch,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"cipher unavailable",
			connectors.ErrCredentialCipherUnavailable,
			connectors.CollectionCredentialUnavailable,
		},
		{
			"interface state unavailable",
			outbound.ErrInterfaceStateUnavailable,
			connectors.CollectionInternalFailure,
		},
		{
			"invalid dial target",
			outbound.ErrInvalidDialTarget,
			connectors.CollectionInternalFailure,
		},
		{
			"local dial failure",
			outbound.ErrDialInternalFailure,
			connectors.CollectionInternalFailure,
		},
		{
			"invalid HTTPS request",
			connectors.ErrInvalidHTTPSRequest,
			connectors.CollectionInternalFailure,
		},
		{
			"unavailable client",
			ErrClientUnavailable,
			connectors.CollectionInternalFailure,
		},
		{
			"unsupported endpoint",
			ErrUnsupportedEndpoint,
			connectors.CollectionInternalFailure,
		},
		{
			"unexpected failure",
			errors.New("synthetic sensitive diagnostic"),
			connectors.CollectionInternalFailure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			classification, err := ClassifyError(
				tt.err,
			)

			if err != nil ||
				classification != tt.want {
				t.Fatalf(
					"expected %s, got %s",
					tt.want,
					classification,
				)
			}
		})
	}
}

func TestClassifyErrorCancellation(t *testing.T) {
	for _, raw := range []error{
		context.Canceled,

		fmt.Errorf(
			"synthetic wrapper: %w",
			context.Canceled,
		),

		errors.Join(
			context.Canceled,
			outbound.ErrDialNetworkFailure,
		),
	} {
		classification, err := ClassifyError(raw)

		if classification != "" ||
			!errors.Is(err, context.Canceled) {
			t.Fatal("cancellation produced collection classification")
		}
	}
}

func TestClassifyErrorWrapped(t *testing.T) {
	raw := fmt.Errorf(
		"synthetic-sensitive-value: %w",
		connectors.ErrTLSVerificationFailed,
	)

	classification, err := ClassifyError(raw)

	if err != nil ||
		classification !=
			connectors.CollectionTLSVerificationFailure {
		t.Fatal("wrapped TLS error incorrectly classified")
	}
}

func TestClassifyErrorRejectsInvalidRequestClassification(
	t *testing.T,
) {
	for _, invalid := range []connectors.CollectionClassification{
		"",
		"unsupported",
		connectors.CollectionSuccess,
	} {
		classification, err := ClassifyError(
			&RequestError{
				classification: invalid,
			},
		)

		if err != nil ||
			classification != connectors.CollectionInternalFailure {
			t.Fatal("invalid request failure classification accepted")
		}
	}
}

func TestRequestErrorHTTPStatus(t *testing.T) {
	var absent *RequestError

	if absent.HTTPStatus() != 0 {
		t.Fatal("absent failure returned HTTP status")
	}

	failure := &RequestError{
		classification: connectors.CollectionAuthenticationFailed,

		status: 401,
	}

	if failure.HTTPStatus() != 401 {
		t.Fatal("incorrect HTTP failure status")
	}
}

func TestSanitizeRequestError(t *testing.T) {
	if sanitizeRequestError(nil) != nil {
		t.Fatal("nil error became a request failure")
	}

	if sanitizeRequestError(context.Canceled) !=
		context.Canceled {
		t.Fatal("cancellation was not preserved")
	}

	if sanitizeRequestError(context.DeadlineExceeded) !=
		context.DeadlineExceeded {
		t.Fatal("deadline was not preserved")
	}

	raw := fmt.Errorf(
		"synthetic-sensitive-diagnostic: %w",
		outbound.ErrDialRefused,
	)

	sanitized := sanitizeRequestError(raw)

	if sanitized == nil ||
		sanitized.Error() !=
			"Proxmox API request failed: network_failure" {
		t.Fatal("incorrect sanitized network failure")
	}

	var failure *RequestError

	if !errors.As(sanitized, &failure) ||
		failure.HTTPStatus() != 0 {
		t.Fatal("transport failure returned HTTP status")
	}
}
func TestClassifyCredentialRecordErrors(t *testing.T) {
	for _, raw := range []error{
		connectors.ErrInvalidProtectedCredential,
		connectors.ErrCredentialGenerationMismatch,
		connectors.ErrCredentialRecordInconsistent,
		connectors.ErrCredentialKeyUnsafe,
		connectors.ErrInvalidCredentialKey,
	} {
		classification, err := ClassifyError(raw)

		if err != nil ||
			classification !=
				connectors.CollectionCredentialUnavailable {
			t.Fatal("credential record failure incorrectly classified")
		}
	}
}
