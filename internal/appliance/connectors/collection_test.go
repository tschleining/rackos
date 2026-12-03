package connectors

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func validCollectionResult() CollectionResult {
	connector := validConnector()

	started := connector.CreatedAt.Add(
		time.Minute,
	)

	return CollectionResult{
		ConnectorID: connector.ID,
		Revision:    connector.Revision,

		StartedAt: started,

		CompletedAt: started.Add(
			250 * time.Millisecond,
		),

		Duration: 250 * time.Millisecond,

		Classification: CollectionSuccess,

		Resources: []Resource{
			validNodeResource(),
			validVMResource(),
			validContainerResource(),
			validStorageResource(),
		},
	}
}

func TestCollectionResultValid(t *testing.T) {
	result := validCollectionResult()

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultEmptySnapshot(t *testing.T) {
	result := validCollectionResult()

	result.Resources = []Resource{}

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultMissingSnapshot(t *testing.T) {
	result := validCollectionResult()

	result.Resources = nil

	if err := result.Validate(); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal(
			"successful collection without snapshot accepted",
		)
	}
}

func TestCollectionResultFailureClassifications(
	t *testing.T,
) {
	classifications := []CollectionClassification{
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
		CollectionInternalFailure,
	}

	for _, classification := range classifications {
		t.Run(string(classification), func(t *testing.T) {
			result := validCollectionResult()

			result.Classification = classification
			result.Resources = nil

			if err := result.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFailedCollectionRejectsReplacementSnapshot(
	t *testing.T,
) {
	snapshots := [][]Resource{
		{},
		{
			validNodeResource(),
		},
	}

	for index, snapshot := range snapshots {
		result := validCollectionResult()

		result.Classification = CollectionTimeout
		result.Resources = snapshot

		if err := result.Validate(); !errors.Is(
			err,
			ErrInvalidCollectionResult,
		) {
			t.Fatalf(
				"failed collection accepted snapshot %d",
				index,
			)
		}
	}
}

func TestCollectionResultDuplicateIdentity(
	t *testing.T,
) {
	result := validCollectionResult()

	first := validVMResource()

	second := first

	second.Name = "Renamed VM"
	second.NodeID = "pve02"

	result.Resources = []Resource{
		first,
		second,
	}

	if err := result.Validate(); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("duplicate resource identity accepted")
	}
}

func TestCollectionResultDistinctResourceKinds(
	t *testing.T,
) {
	result := validCollectionResult()

	vm := validVMResource()

	container := validContainerResource()

	container.ExternalID = vm.ExternalID

	result.Resources = []Resource{
		vm,
		container,
	}

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultUnobservedAssociatedNode(
	t *testing.T,
) {
	result := validCollectionResult()

	// The current external platform credentials
	// may permit guest visibility without
	// permitting node visibility.
	result.Resources = []Resource{
		validVMResource(),
	}

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultResourceLimit(
	t *testing.T,
) {
	result := validCollectionResult()

	result.Resources = make(
		[]Resource,
		MaxResourcesPerCollection,
	)

	for index := range result.Resources {
		resource := validVMResource()

		resource.ExternalID = fmt.Sprintf(
			"%d",
			index+100,
		)

		result.Resources[index] = resource
	}

	if err := result.Validate(); err != nil {
		t.Fatalf(
			"maximum valid snapshot rejected: %v",
			err,
		)
	}

	overflow := validVMResource()

	overflow.ExternalID = "overflow-resource"

	result.Resources = append(
		result.Resources,
		overflow,
	)

	if err := result.Validate(); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("oversized resource snapshot accepted")
	}
}

func TestCollectionResultInvalidResource(
	t *testing.T,
) {
	result := validCollectionResult()

	result.Resources[0].ExternalID = "../invalid"

	err := result.Validate()

	if !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) || !errors.Is(
		err,
		ErrInvalidResource,
	) {
		t.Fatal(
			"resource validation classification was lost",
		)
	}
}

func TestCollectionResultInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*CollectionResult)
	}{
		{
			"invalid connector identity",
			func(r *CollectionResult) {
				r.ConnectorID = "invalid"
			},
		},
		{
			"zero revision",
			func(r *CollectionResult) {
				r.Revision = 0
			},
		},
		{
			"negative revision",
			func(r *CollectionResult) {
				r.Revision = -1
			},
		},
		{
			"zero start timestamp",
			func(r *CollectionResult) {
				r.StartedAt = time.Time{}
			},
		},
		{
			"zero completion timestamp",
			func(r *CollectionResult) {
				r.CompletedAt = time.Time{}
			},
		},
		{
			"completion before start",
			func(r *CollectionResult) {
				r.CompletedAt = r.StartedAt.Add(
					-time.Millisecond,
				)
			},
		},
		{
			"submillisecond timestamp",
			func(r *CollectionResult) {
				r.CompletedAt = r.CompletedAt.Add(
					time.Nanosecond,
				)
			},
		},
		{
			"negative duration",
			func(r *CollectionResult) {
				r.Duration = -time.Millisecond
			},
		},
		{
			"submillisecond duration",
			func(r *CollectionResult) {
				r.Duration = time.Nanosecond
			},
		},
		{
			"empty classification",
			func(r *CollectionResult) {
				r.Classification = ""
			},
		},
		{
			"unknown classification",
			func(r *CollectionResult) {
				r.Classification = "unknown-failure"
			},
		},
		{
			"cancelled collection",
			func(r *CollectionResult) {
				r.Classification = "cancelled"
				r.Resources = nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validCollectionResult()

			tt.mutate(&result)

			if err := result.Validate(); !errors.Is(
				err,
				ErrInvalidCollectionResult,
			) {
				t.Fatalf(
					"invalid collection result accepted: %v",
					err,
				)
			}
		})
	}
}

func TestCollectionResultDurationIndependentOfWallClock(
	t *testing.T,
) {
	result := validCollectionResult()

	result.CompletedAt = result.StartedAt

	result.Duration = time.Millisecond

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultZeroDuration(t *testing.T) {
	result := validCollectionResult()

	result.Duration = 0
	result.CompletedAt = result.StartedAt

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultMaximumRevision(t *testing.T) {
	result := validCollectionResult()

	result.Revision = math.MaxInt64

	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultValidateForConnector(
	t *testing.T,
) {
	connector := validConnector()

	connector.Config.Enabled = true

	result := validCollectionResult()

	if err := result.ValidateForConnector(
		connector,
	); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionResultRejectsDisabledConnector(
	t *testing.T,
) {
	connector := validConnector()

	connector.Config.Enabled = false

	result := validCollectionResult()

	if err := result.ValidateForConnector(
		connector,
	); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("disabled connector accepted publication")
	}
}

func TestCollectionResultRejectsObsoleteRevision(
	t *testing.T,
) {
	connector := validConnector()

	connector.Config.Enabled = true
	connector.Revision++

	result := validCollectionResult()

	if err := result.ValidateForConnector(
		connector,
	); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("obsolete collection revision accepted")
	}
}

func TestCollectionResultRejectsDifferentConnector(
	t *testing.T,
) {
	connector := validConnector()

	connector.Config.Enabled = true

	result := validCollectionResult()

	result.ConnectorID =
		"00000000-0000-4000-8000-000000000002"

	if err := result.ValidateForConnector(
		connector,
	); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("different connector identity accepted")
	}
}

func TestCollectionResultRejectsInvalidConnector(
	t *testing.T,
) {
	connector := validConnector()

	connector.Config.Enabled = true
	connector.Config.Port = 0

	result := validCollectionResult()

	if err := result.ValidateForConnector(
		connector,
	); !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("invalid connector accepted publication")
	}
}

func TestCollectionResultValidationSanitized(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-value"

	result := validCollectionResult()

	result.Resources[0].Name = marker + "\n"

	err := result.Validate()

	if !errors.Is(
		err,
		ErrInvalidCollectionResult,
	) {
		t.Fatal("invalid collection accepted")
	}

	if strings.Contains(err.Error(), marker) {
		t.Fatal("collection validation exposed resource data")
	}
}
