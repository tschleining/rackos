package proxmox

import (
	"context"
	"errors"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

func FuzzNormalizeResources(f *testing.F) {
	f.Add([]byte(testClusterResourcesJSON))

	f.Add([]byte(`{"data":[]}`))

	f.Add([]byte(`{
		"data":[{
			"id":"qemu/100",
			"type":"qemu",
			"vmid":100
		}]
	}`))

	f.Add([]byte(`{
		"data":[{
			"id":"lxc/101",
			"type":"lxc",
			"vmid":101,
			"cpu":1.5,
			"maxcpu":2.5
		}]
	}`))

	f.Fuzz(func(t *testing.T, body []byte) {
		ctx := context.Background()

		response, err := decodeClusterResources(
			ctx,
			body,
		)

		if err != nil {
			return
		}

		resources, err := normalizeResources(
			ctx,
			response,
		)

		if err != nil {
			if !errors.Is(err, ErrInvalidResponse) &&
				!errors.Is(err, ErrResourceLimit) {
				t.Fatal("unexpected normalization error")
			}

			if resources != nil {
				t.Fatal("failed normalization returned partial data")
			}

			return
		}

		if resources == nil ||
			len(resources) != len(response.Resources) {
			t.Fatal("supported resources silently disappeared")
		}

		seen := make(
			map[connectors.ResourceKey]struct{},
		)

		for _, resource := range resources {
			if err := resource.Validate(); err != nil {
				t.Fatal("invalid normalized resource returned")
			}

			key := resource.Key()

			if _, exists := seen[key]; exists {
				t.Fatal("duplicate normalized identity returned")
			}

			seen[key] = struct{}{}
		}
	})
}
