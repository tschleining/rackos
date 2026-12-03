package proxmox

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

func normalizationValue[T any](value T) *T {
	return &value
}

func testNormalizationResponse(
	t *testing.T,
) ClusterResourcesResponse {
	t.Helper()

	response, err := decodeClusterResources(
		context.Background(),
		[]byte(testClusterResourcesJSON),
	)

	if err != nil {
		t.Fatal(err)
	}

	return response
}

func TestNormalizeResources(t *testing.T) {
	response := testNormalizationResponse(t)

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(resources) != 4 {
		t.Fatal("incorrect normalized resource count")
	}

	node := resources[0]

	if node.Kind != connectors.ResourceNode ||
		node.ExternalID != "pve01" ||
		node.Name != "pve01" ||
		node.NodeID != "" ||
		node.State != connectors.ResourceStateOnline {
		t.Fatal("incorrect normalized node")
	}

	requireMeasurement(
		t,
		node.Measurements.CPUUtilization,
		0.25,
	)

	requireMeasurement(
		t,
		node.Measurements.CPUCount,
		int64(8),
	)

	requireMeasurement(
		t,
		node.Measurements.MemoryUsedBytes,
		int64(4294967296),
	)

	requireMeasurement(
		t,
		node.Measurements.MemoryTotalBytes,
		int64(17179869184),
	)

	requireMeasurement(
		t,
		node.Measurements.UptimeSeconds,
		int64(86400),
	)

	vm := resources[1]

	if vm.Kind != connectors.ResourceVirtualMachine ||
		vm.ExternalID != "100" ||
		vm.Name != "web-server" ||
		vm.NodeID != "pve01" ||
		vm.State != connectors.ResourceStateRunning {
		t.Fatal("incorrect normalized virtual machine")
	}

	requireMeasurement(
		t,
		vm.Measurements.CPUUtilization,
		0.125,
	)

	requireMeasurement(
		t,
		vm.Measurements.CPUCount,
		int64(4),
	)

	requireMeasurement(
		t,
		vm.Measurements.DiskTotalBytes,
		int64(34359738368),
	)

	if vm.Measurements.DiskUsedBytes != nil {
		t.Fatal("QEMU disk usage was misrepresented")
	}

	container := resources[2]

	if container.Kind != connectors.ResourceContainer ||
		container.ExternalID != "101" ||
		container.Name != "dns-server" ||
		container.NodeID != "pve01" ||
		container.State != connectors.ResourceStateStopped {
		t.Fatal("incorrect normalized container")
	}

	requireMeasurement(
		t,
		container.Measurements.CPUUtilization,
		0.0,
	)

	requireMeasurement(
		t,
		container.Measurements.MemoryUsedBytes,
		int64(0),
	)

	requireMeasurement(
		t,
		container.Measurements.UptimeSeconds,
		int64(0),
	)

	storage := resources[3]

	if storage.Kind != connectors.ResourceStorage ||
		storage.ExternalID != "pve01/local-lvm" ||
		storage.Name != "local-lvm" ||
		storage.NodeID != "pve01" ||
		storage.State != connectors.ResourceStateAvailable {
		t.Fatal("incorrect normalized storage")
	}

	requireMeasurement(
		t,
		storage.SharedStorage,
		false,
	)

	requireMeasurement(
		t,
		storage.Measurements.DiskUsedBytes,
		int64(53687091200),
	)

	requireMeasurement(
		t,
		storage.Measurements.DiskTotalBytes,
		int64(214748364800),
	)

	for _, resource := range resources {
		if err := resource.Validate(); err != nil {
			t.Fatal("normalized resource failed shared validation")
		}
	}
}

func TestNormalizeResourcesEmpty(t *testing.T) {
	tests := []ClusterResourcesResponse{
		{
			Resources: []ClusterResource{},
		},
		{
			Resources: []ClusterResource{},

			UnsupportedResourceCount: 5,
		},
	}

	for _, response := range tests {
		resources, err := normalizeResources(
			context.Background(),
			response,
		)

		if err != nil ||
			resources == nil ||
			len(resources) != 0 {
			t.Fatal("valid empty observation was not preserved")
		}
	}
}

func TestNormalizeResourcesRejectsMissingSnapshot(t *testing.T) {
	resources, err := normalizeResources(
		context.Background(),
		ClusterResourcesResponse{},
	)

	if resources != nil ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("missing typed resource snapshot accepted")
	}
}

func TestNormalizeResourceStates(t *testing.T) {
	tests := []struct {
		kind   ResourceType
		status string
		want   connectors.ResourceState
	}{
		{
			ResourceTypeNode,
			"online",
			connectors.ResourceStateOnline,
		},
		{
			ResourceTypeNode,
			"offline",
			connectors.ResourceStateOffline,
		},
		{
			ResourceTypeQEMU,
			"running",
			connectors.ResourceStateRunning,
		},
		{
			ResourceTypeQEMU,
			"stopped",
			connectors.ResourceStateStopped,
		},
		{
			ResourceTypeLXC,
			"running",
			connectors.ResourceStateRunning,
		},
		{
			ResourceTypeLXC,
			"stopped",
			connectors.ResourceStateStopped,
		},
		{
			ResourceTypeStorage,
			"available",
			connectors.ResourceStateAvailable,
		},
		{
			ResourceTypeStorage,
			"unavailable",
			connectors.ResourceStateUnavailable,
		},
		{
			ResourceTypeNode,
			"unknown",
			connectors.ResourceStateUnknown,
		},
		{
			ResourceTypeQEMU,
			"paused",
			connectors.ResourceStateUnknown,
		},
		{
			ResourceTypeLXC,
			"",
			connectors.ResourceStateUnknown,
		},
		{
			ResourceTypeStorage,
			"unknown",
			connectors.ResourceStateUnknown,
		},
		{
			ResourceTypeNode,
			"running",
			connectors.ResourceStateUnknown,
		},
		{
			ResourceTypeStorage,
			"offline",
			connectors.ResourceStateUnknown,
		},
	}

	for _, tt := range tests {
		name := string(tt.kind) + "/" + tt.status

		t.Run(name, func(t *testing.T) {
			got := normalizeResourceState(
				tt.kind,
				tt.status,
			)

			if got != tt.want {
				t.Fatalf(
					"expected %s, got %s",
					tt.want,
					got,
				)
			}
		})
	}
}

func TestNormalizeResourceGuestMigration(t *testing.T) {
	observed := ClusterResource{
		ID:   "qemu/100",
		Type: ResourceTypeQEMU,

		Node: "pve01",
		Name: "web-server",

		VMID: normalizationValue(int64(100)),
	}

	first, err := normalizeResource(observed)

	if err != nil {
		t.Fatal(err)
	}

	observed.Node = "pve02"

	second, err := normalizeResource(observed)

	if err != nil {
		t.Fatal(err)
	}

	if first.Key() != second.Key() {
		t.Fatal("guest migration changed normalized identity")
	}

	if first.NodeID != "pve01" ||
		second.NodeID != "pve02" {
		t.Fatal("guest placement was not preserved")
	}
}

func TestNormalizeResourceIndependentKinds(t *testing.T) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{
			{
				ID:   "qemu/100",
				Type: ResourceTypeQEMU,

				VMID: normalizationValue(int64(100)),
			},
			{
				ID:   "lxc/100",
				Type: ResourceTypeLXC,

				VMID: normalizationValue(int64(100)),
			},
		},
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(resources) != 2 {
		t.Fatal("incorrect resource count")
	}

	if resources[0].ExternalID !=
		resources[1].ExternalID {
		t.Fatal("unexpected identity representation")
	}

	if resources[0].Key() == resources[1].Key() {
		t.Fatal("independent resource kinds share a key")
	}
}

func TestNormalizeResourceFallbackNames(t *testing.T) {
	tests := []struct {
		observed ClusterResource
		want     string
	}{
		{
			ClusterResource{
				ID:   "node/pve01",
				Type: ResourceTypeNode,
			},
			"pve01",
		},
		{
			ClusterResource{
				ID:   "qemu/100",
				Type: ResourceTypeQEMU,

				VMID: normalizationValue(int64(100)),
			},
			"qemu/100",
		},
		{
			ClusterResource{
				ID:   "lxc/101",
				Type: ResourceTypeLXC,

				VMID: normalizationValue(int64(101)),
			},
			"lxc/101",
		},
		{
			ClusterResource{
				ID:   "storage/pve01/local",
				Type: ResourceTypeStorage,

				Node:    "pve01",
				Storage: "local",
			},
			"local",
		},
	}

	for _, tt := range tests {
		t.Run(tt.observed.ID, func(t *testing.T) {
			resource, err := normalizeResource(
				tt.observed,
			)

			if err != nil {
				t.Fatal(err)
			}

			if resource.Name != tt.want {
				t.Fatal("incorrect fallback resource name")
			}
		})
	}
}

func TestNormalizeResourcesWithoutVisibleNode(t *testing.T) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{
			{
				ID:   "qemu/100",
				Type: ResourceTypeQEMU,

				Node: "pve-hidden",

				VMID: normalizationValue(int64(100)),
			},
		},
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(resources) != 1 ||
		resources[0].NodeID != "pve-hidden" {
		t.Fatal("permission-scoped node association was lost")
	}
}

func TestNormalizeResourceMissingMeasurements(t *testing.T) {
	observed := ClusterResource{
		ID:   "node/pve01",
		Type: ResourceTypeNode,
	}

	resource, err := normalizeResource(
		observed,
	)

	if err != nil {
		t.Fatal(err)
	}

	if resource.Measurements !=
		(connectors.ResourceMeasurements{}) {
		t.Fatal("missing measurements were fabricated")
	}

	if resource.State != connectors.ResourceStateUnknown {
		t.Fatal("missing status was fabricated")
	}
}

func TestNormalizeResourceExplicitZeroMeasurements(t *testing.T) {
	observed := ClusterResource{
		ID:   "lxc/101",
		Type: ResourceTypeLXC,

		VMID: normalizationValue(int64(101)),

		CPU:    normalizationValue(0.0),
		MaxCPU: normalizationValue(0.0),

		MemoryBytes: normalizationValue(int64(0)),
		DiskBytes:   normalizationValue(int64(0)),

		UptimeSeconds: normalizationValue(int64(0)),
	}

	resource, err := normalizeResource(
		observed,
	)

	if err != nil {
		t.Fatal(err)
	}

	requireMeasurement(
		t,
		resource.Measurements.CPUUtilization,
		0.0,
	)

	requireMeasurement(
		t,
		resource.Measurements.MemoryUsedBytes,
		int64(0),
	)

	requireMeasurement(
		t,
		resource.Measurements.DiskUsedBytes,
		int64(0),
	)

	requireMeasurement(
		t,
		resource.Measurements.UptimeSeconds,
		int64(0),
	)

	if resource.Measurements.CPUCount != nil {
		t.Fatal("zero CPU capacity became a valid CPU count")
	}
}

func TestNormalizeCPUCount(t *testing.T) {
	tests := []struct {
		input float64
		want  *int64
	}{
		{0, nil},
		{0.5, nil},
		{1, normalizationValue(int64(1))},
		{1.5, nil},
		{2, normalizationValue(int64(2))},
		{32, normalizationValue(int64(32))},
		{-1, nil},
		{math.NaN(), nil},
		{math.Inf(1), nil},
		{0x1p63, nil},
		{
			math.Nextafter(0x1p63, 0),

			normalizationValue(
				int64(9223372036854774784),
			),
		},
	}

	if normalizeCPUCount(nil) != nil {
		t.Fatal("missing CPU capacity was fabricated")
	}

	for index, tt := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			got := normalizeCPUCount(
				&tt.input,
			)

			if tt.want == nil {
				if got != nil {
					t.Fatal("unrepresentable CPU count accepted")
				}

				return
			}

			requireMeasurement(
				t,
				got,
				*tt.want,
			)
		})
	}
}

func TestNormalizeCPUUtilization(t *testing.T) {
	tests := []struct {
		input float64
		valid bool
	}{
		{0, true},
		{0.25, true},
		{0.75, true},
		{1, true},
		{1.0001, false},
		{100, false},
		{-0.1, false},
		{math.NaN(), false},
		{math.Inf(1), false},
		{math.Inf(-1), false},
	}

	if normalizeCPUUtilization(nil) != nil {
		t.Fatal("missing CPU utilization was fabricated")
	}

	for index, tt := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			got := normalizeCPUUtilization(
				&tt.input,
			)

			if !tt.valid {
				if got != nil {
					t.Fatal("invalid CPU utilization preserved")
				}

				return
			}

			requireMeasurement(
				t,
				got,
				tt.input,
			)
		})
	}
}

func TestNormalizeResourceUnrepresentableCPU(t *testing.T) {
	observed := requireResourceJSON(
		t,
		`{
			"id":"lxc/101",
			"type":"lxc",
			"vmid":101,
			"cpu":1.025,
			"maxcpu":1.5
		}`,
	)

	resource, err := normalizeResource(
		observed,
	)

	if err != nil {
		t.Fatal(err)
	}

	if resource.Measurements.CPUUtilization != nil ||
		resource.Measurements.CPUCount != nil {
		t.Fatal("unrepresentable CPU measurement was distorted")
	}
}

func TestNormalizeResourceExactIntegerPrecision(t *testing.T) {
	observed := requireResourceJSON(
		t,
		`{
			"id":"node/pve01",
			"type":"node",
			"mem":9007199254740993,
			"maxmem":"9223372036854775807"
		}`,
	)

	resource, err := normalizeResource(
		observed,
	)

	if err != nil {
		t.Fatal(err)
	}

	requireMeasurement(
		t,
		resource.Measurements.MemoryUsedBytes,
		int64(9007199254740993),
	)

	requireMeasurement(
		t,
		resource.Measurements.MemoryTotalBytes,
		int64(math.MaxInt64),
	)
}

func TestNormalizeResourceQEMUDiskUsage(t *testing.T) {
	for _, used := range []int64{0, 1024} {
		observed := ClusterResource{
			ID:   "qemu/100",
			Type: ResourceTypeQEMU,

			VMID: normalizationValue(int64(100)),

			DiskBytes: normalizationValue(used),

			MaxDiskBytes: normalizationValue(int64(4096)),
		}

		resource, err := normalizeResource(
			observed,
		)

		if err != nil {
			t.Fatal(err)
		}

		if resource.Measurements.DiskUsedBytes != nil {
			t.Fatal("QEMU disk usage was exposed")
		}

		requireMeasurement(
			t,
			resource.Measurements.DiskTotalBytes,
			int64(4096),
		)
	}
}

func TestNormalizeResourceStorageMeasurementIsolation(
	t *testing.T,
) {
	observed := ClusterResource{
		ID:   "storage/pve01/local",
		Type: ResourceTypeStorage,

		Node:    "pve01",
		Storage: "local",

		CPU:    normalizationValue(0.5),
		MaxCPU: normalizationValue(8.0),

		MemoryBytes:    normalizationValue(int64(1024)),
		MaxMemoryBytes: normalizationValue(int64(2048)),

		DiskBytes:    normalizationValue(int64(4096)),
		MaxDiskBytes: normalizationValue(int64(8192)),

		UptimeSeconds: normalizationValue(int64(100)),

		Shared: normalizationValue(true),
	}

	resource, err := normalizeResource(
		observed,
	)

	if err != nil {
		t.Fatal(err)
	}

	measurements := resource.Measurements

	if measurements.CPUUtilization != nil ||
		measurements.CPUCount != nil ||
		measurements.MemoryUsedBytes != nil ||
		measurements.MemoryTotalBytes != nil ||
		measurements.UptimeSeconds != nil {
		t.Fatal("storage acquired incompatible measurements")
	}

	requireMeasurement(
		t,
		measurements.DiskUsedBytes,
		int64(4096),
	)

	requireMeasurement(
		t,
		measurements.DiskTotalBytes,
		int64(8192),
	)

	requireMeasurement(
		t,
		resource.SharedStorage,
		true,
	)
}

func TestNormalizeResourcesSharedStorageRemainsNodeScoped(
	t *testing.T,
) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{
			{
				ID:   "storage/pve01/shared-nfs",
				Type: ResourceTypeStorage,

				Node:    "pve01",
				Storage: "shared-nfs",

				Shared: normalizationValue(true),
			},
			{
				ID:   "storage/pve02/shared-nfs",
				Type: ResourceTypeStorage,

				Node:    "pve02",
				Storage: "shared-nfs",

				Shared: normalizationValue(true),
			},
		},
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(resources) != 2 ||
		resources[0].Key() == resources[1].Key() {
		t.Fatal("shared storage observations were collapsed")
	}

	for _, resource := range resources {
		requireMeasurement(
			t,
			resource.SharedStorage,
			true,
		)
	}
}

func TestNormalizeResourceMeasurementOwnership(t *testing.T) {
	response := testNormalizationResponse(t)

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if err != nil {
		t.Fatal(err)
	}

	// Mutating decoded data must not change
	// the normalized resource snapshot.
	*response.Resources[0].CPU = 0.9

	*response.Resources[0].MemoryBytes = 1

	*response.Resources[3].Shared = true

	requireMeasurement(
		t,
		resources[0].Measurements.CPUUtilization,
		0.25,
	)

	requireMeasurement(
		t,
		resources[0].Measurements.MemoryUsedBytes,
		int64(4294967296),
	)

	requireMeasurement(
		t,
		resources[3].SharedStorage,
		false,
	)

	// Ownership must also be independent
	// in the opposite direction.
	*resources[0].Measurements.MemoryTotalBytes = 2

	requireMeasurement(
		t,
		response.Resources[0].MaxMemoryBytes,
		int64(17179869184),
	)
}

func TestNormalizeResourceRejectsInvalidMeasurements(
	t *testing.T,
) {
	tests := []struct {
		name   string
		mutate func(*ClusterResource)
	}{
		{
			"negative CPU utilization",
			func(r *ClusterResource) {
				r.CPU = normalizationValue(-0.5)
			},
		},
		{
			"NaN CPU utilization",
			func(r *ClusterResource) {
				r.CPU = normalizationValue(math.NaN())
			},
		},
		{
			"infinite CPU capacity",
			func(r *ClusterResource) {
				r.MaxCPU =
					normalizationValue(math.Inf(1))
			},
		},
		{
			"negative memory usage",
			func(r *ClusterResource) {
				r.MemoryBytes =
					normalizationValue(int64(-1))
			},
		},
		{
			"negative disk capacity",
			func(r *ClusterResource) {
				r.MaxDiskBytes =
					normalizationValue(int64(-1))
			},
		},
		{
			"negative uptime",
			func(r *ClusterResource) {
				r.UptimeSeconds =
					normalizationValue(int64(-1))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observed := ClusterResource{
				ID:   "node/pve01",
				Type: ResourceTypeNode,
			}

			tt.mutate(&observed)

			_, err := normalizeResource(
				observed,
			)

			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("invalid measurement accepted")
			}
		})
	}
}

func TestNormalizeResourceEnforcesSharedValidation(
	t *testing.T,
) {
	observed := ClusterResource{
		ID:   "qemu/100",
		Type: ResourceTypeQEMU,

		VMID: normalizationValue(int64(100)),

		Name: strings.Repeat(
			"a",
			connectors.MaxResourceNameBytes+1,
		),
	}

	_, err := normalizeResource(
		observed,
	)

	if !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("shared resource name validation bypassed")
	}
}

func TestNormalizeResourcesRejectsDuplicateIdentity(t *testing.T) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{
			{
				ID:   "qemu/100",
				Type: ResourceTypeQEMU,

				Node: "pve01",

				VMID: normalizationValue(int64(100)),
			},
			{
				ID:   "qemu/100",
				Type: ResourceTypeQEMU,

				Node: "pve02",

				VMID: normalizationValue(int64(100)),
			},
		},
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if resources != nil ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("duplicate normalized resource identity accepted")
	}
}

func TestNormalizeResourcesRejectsPartialSnapshot(t *testing.T) {
	response := testNormalizationResponse(t)

	// Invalidate a supported resource after
	// several valid observations.
	response.Resources[3].Storage = "different-storage"

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if resources != nil ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("invalid resource returned partial snapshot")
	}
}

func TestNormalizeResourcesLimit(t *testing.T) {
	response := ClusterResourcesResponse{
		Resources: make(
			[]ClusterResource,
			connectors.MaxResourcesPerCollection+1,
		),
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if resources != nil ||
		!errors.Is(err, ErrResourceLimit) {
		t.Fatal("normalized resource limit was not enforced")
	}
}

func TestNormalizeResourcesTotalRowLimit(t *testing.T) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{
			{
				ID:   "node/pve01",
				Type: ResourceTypeNode,
			},
		},

		UnsupportedResourceCount: MaxClusterResourceRows,
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if resources != nil ||
		!errors.Is(err, ErrResourceLimit) {
		t.Fatal("total resource row limit was not enforced")
	}
}

func TestNormalizeResourcesRejectsNegativeUnsupportedCount(
	t *testing.T,
) {
	response := ClusterResourcesResponse{
		Resources: []ClusterResource{},

		UnsupportedResourceCount: -1,
	}

	resources, err := normalizeResources(
		context.Background(),
		response,
	)

	if resources != nil ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("invalid unsupported resource count accepted")
	}
}

func TestNormalizeResourcesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	resources, err := normalizeResources(
		ctx,
		testNormalizationResponse(t),
	)

	if resources != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled normalization returned resources")
	}
}

func TestNormalizeResourcesFailureClassification(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want connectors.CollectionClassification
	}{
		{
			ErrInvalidResponse,
			connectors.CollectionInvalidResponse,
		},
		{
			ErrResourceLimit,
			connectors.CollectionResourceLimit,
		},
	} {
		classification, err := ClassifyError(
			tt.err,
		)

		if err != nil ||
			classification != tt.want {
			t.Fatal("normalization failure incorrectly classified")
		}
	}
}
