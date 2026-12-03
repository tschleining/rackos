package proxmox

import (
	"context"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

func FuzzDecodeVersion(f *testing.F) {
	f.Add([]byte{})

	f.Add([]byte(`{"data":{"version":"9.0.1"}}`))

	f.Add([]byte(`{"data":null}`))

	f.Add([]byte(
		`{"data":{"version":"9.0","version":"8.0"}}`,
	))

	f.Fuzz(func(t *testing.T, body []byte) {
		result, err := decodeVersion(body)

		if err != nil {
			if !errors.Is(err, ErrInvalidResponse) &&
				!errors.Is(err, ErrResourceLimit) {
				t.Fatal("unexpected version decoding error")
			}

			if result != (VersionInfo{}) {
				t.Fatal("failed decoding returned version")
			}

			return
		}

		if !validAPIText(
			result.Version,
			maxVersionFieldBytes,
		) {
			t.Fatal("invalid decoded version")
		}
	})
}

func FuzzDecodeClusterResources(f *testing.F) {
	f.Add([]byte(testClusterResourcesJSON))

	f.Add([]byte(`{"data":[]}`))

	f.Add([]byte(`{"data":[null]}`))

	f.Add([]byte(`{"data":null}`))

	f.Fuzz(func(t *testing.T, body []byte) {
		result, err := decodeClusterResources(
			context.Background(),
			body,
		)

		if err != nil {
			if !errors.Is(err, ErrInvalidResponse) &&
				!errors.Is(err, ErrResourceLimit) {
				t.Fatal("unexpected resource decoding error")
			}

			if result.Resources != nil ||
				result.UnsupportedResourceCount != 0 {
				t.Fatal("failed decoding returned partial observation")
			}

			return
		}

		if result.Resources == nil ||
			len(result.Resources) >
				connectors.MaxResourcesPerCollection {
			t.Fatal("invalid decoded resource count")
		}

		if len(result.Resources)+
			result.UnsupportedResourceCount >
			MaxClusterResourceRows {
			t.Fatal("total resource count exceeded limit")
		}

		seen := make(map[string]struct{})

		for _, resource := range result.Resources {
			if !supportedResourceType(resource.Type) {
				t.Fatal("unsupported resource returned")
			}

			if err := validateResourceIdentity(
				resource,
			); err != nil {
				t.Fatal("invalid resource identity returned")
			}

			if _, exists := seen[resource.ID]; exists {
				t.Fatal("duplicate resource identity returned")
			}

			seen[resource.ID] = struct{}{}
		}
	})
}
