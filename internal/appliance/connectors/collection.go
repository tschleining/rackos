package connectors

import (
	"errors"
	"fmt"
	"time"
)

type CollectionClassification string

const (
	CollectionSuccess CollectionClassification = "success"

	CollectionTimeout CollectionClassification = "timeout"

	CollectionNetworkFailure CollectionClassification = "network_failure"

	CollectionTLSVerificationFailure CollectionClassification = "tls_verification_failure"

	CollectionPolicyDenied CollectionClassification = "policy_denied"

	CollectionAuthenticationFailed CollectionClassification = "authentication_failed"

	CollectionAuthorizationDenied CollectionClassification = "authorization_denied"

	CollectionHTTPStatusFailure CollectionClassification = "http_status_failure"

	CollectionInvalidResponse CollectionClassification = "invalid_response"

	CollectionResourceLimit CollectionClassification = "resource_limit"

	CollectionCredentialUnavailable CollectionClassification = "credential_unavailable"

	CollectionTrustUnavailable CollectionClassification = "trust_unavailable"

	CollectionInternalFailure CollectionClassification = "internal_failure"
)

var ErrInvalidCollectionResult = errors.New(
	"invalid connector collection result",
)

// CollectionResult represents the completed
// outcome of one connector collection attempt.
//
// A successful collection contains a complete
// bounded authorized resource observation.
//
// A failed collection must not contain a
// replacement resource snapshot.
//
// Cancellation and obsolete collection ownership
// are handled by the collection lifecycle and
// must not be published as completed attempts.
type CollectionResult struct {
	ConnectorID string
	Revision    int64

	StartedAt   time.Time
	CompletedAt time.Time
	Duration    time.Duration

	Classification CollectionClassification

	// Resources must be nonnil for successful
	// collections, including empty collections.
	//
	// Resources must be nil for failed
	// collections.
	//
	// CompletedAt establishes the snapshot's
	// observation timestamp.
	Resources []Resource
}

func validCollectionClassification(
	value CollectionClassification,
) bool {
	switch value {
	case CollectionSuccess,
		CollectionTimeout,
		CollectionNetworkFailure,
		CollectionTLSVerificationFailure,
		CollectionPolicyDenied,
		CollectionAuthenticationFailed,
		CollectionAuthorizationDenied,
		CollectionHTTPStatusFailure,
		CollectionInvalidResponse,
		CollectionResourceLimit,
		CollectionCredentialUnavailable,
		CollectionTrustUnavailable,
		CollectionInternalFailure:

		return true

	default:
		return false
	}
}

func invalidCollectionResult(
	reason string,
) error {
	return fmt.Errorf(
		"%w: %s",
		ErrInvalidCollectionResult,
		reason,
	)
}

// Validate verifies collection identity,
// timestamps, outcome, and snapshot integrity.
func (result CollectionResult) Validate() error {
	if !ValidConnectorID(result.ConnectorID) {
		return invalidCollectionResult(
			"invalid connector identity",
		)
	}

	if result.Revision < 1 {
		return invalidCollectionResult(
			"invalid configuration revision",
		)
	}

	if !validTimestamp(result.StartedAt) ||
		!validTimestamp(result.CompletedAt) ||
		result.CompletedAt.Before(
			result.StartedAt,
		) {
		return invalidCollectionResult(
			"invalid collection timestamps",
		)
	}

	// Elapsed duration is measured independently
	// of wall-clock timestamps.
	if result.Duration < 0 ||
		result.Duration%time.Millisecond != 0 {
		return invalidCollectionResult(
			"invalid collection duration",
		)
	}

	if !validCollectionClassification(
		result.Classification,
	) {
		return invalidCollectionResult(
			"invalid collection classification",
		)
	}

	if result.Classification != CollectionSuccess {
		if result.Resources != nil {
			return invalidCollectionResult(
				"failed collection contains a replacement snapshot",
			)
		}

		return nil
	}

	if result.Resources == nil {
		return invalidCollectionResult(
			"successful collection requires a resource snapshot",
		)
	}

	if len(result.Resources) >
		MaxResourcesPerCollection {
		return invalidCollectionResult(
			"resource snapshot exceeds collection limit",
		)
	}

	seen := make(
		map[ResourceKey]struct{},
		len(result.Resources),
	)

	for index, resource := range result.Resources {
		if err := resource.Validate(); err != nil {
			return fmt.Errorf(
				"%w: resource at index %d: %w",
				ErrInvalidCollectionResult,
				index,
				err,
			)
		}

		key := resource.Key()

		if _, exists := seen[key]; exists {
			return invalidCollectionResult(
				"duplicate resource identity",
			)
		}

		seen[key] = struct{}{}
	}

	return nil
}

// ValidateForConnector verifies that the collection
// result belongs to the supplied enabled connector
// and its current configuration revision.
//
// Persistent publication must repeat ownership
// validation within its database transaction.
func (result CollectionResult) ValidateForConnector(
	connector Connector,
) error {
	if err := connector.Validate(); err != nil {
		return invalidCollectionResult(
			"invalid connector configuration",
		)
	}

	if !connector.Config.Enabled {
		return invalidCollectionResult(
			"connector is disabled",
		)
	}

	if result.ConnectorID != connector.ID {
		return invalidCollectionResult(
			"connector identity mismatch",
		)
	}

	if result.Revision != connector.Revision {
		return invalidCollectionResult(
			"configuration revision mismatch",
		)
	}

	return result.Validate()
}
