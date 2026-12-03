package connectors

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func measurementValue[T any](value T) *T {
	return &value
}

func validNodeResource() Resource {
	return Resource{
		Kind:       ResourceNode,
		ExternalID: "pve01",
		Name:       "Proxmox Node 01",
		State:      ResourceStateOnline,

		Measurements: ResourceMeasurements{
			CPUUtilization: measurementValue(0.42),
			CPUCount:       measurementValue(int64(16)),

			MemoryUsedBytes: measurementValue(
				int64(8 * 1024 * 1024 * 1024),
			),

			MemoryTotalBytes: measurementValue(
				int64(32 * 1024 * 1024 * 1024),
			),

			UptimeSeconds: measurementValue(
				int64(86400),
			),
		},
	}
}

func validVMResource() Resource {
	return Resource{
		Kind:       ResourceVirtualMachine,
		ExternalID: "100",
		Name:       "Ubuntu Server",
		State:      ResourceStateRunning,
		NodeID:     "pve01",

		Measurements: ResourceMeasurements{
			CPUCount: measurementValue(int64(4)),

			CPUUtilization: measurementValue(0.10),
		},
	}
}

func validContainerResource() Resource {
	return Resource{
		Kind:       ResourceContainer,
		ExternalID: "101",
		Name:       "DNS Server",
		State:      ResourceStateRunning,
		NodeID:     "pve01",
	}
}

func validStorageResource() Resource {
	return Resource{
		Kind:       ResourceStorage,
		ExternalID: "pve01/local-lvm",
		Name:       "Local LVM",
		State:      ResourceStateAvailable,
		NodeID:     "pve01",

		SharedStorage: measurementValue(false),

		Measurements: ResourceMeasurements{
			DiskUsedBytes: measurementValue(
				int64(100 * 1024 * 1024 * 1024),
			),

			DiskTotalBytes: measurementValue(
				int64(500 * 1024 * 1024 * 1024),
			),
		},
	}
}

func TestValidExternalResourceID(t *testing.T) {
	valid := []string{
		"100",
		"pve01",
		"PVE01",
		"local-lvm",
		"node/pve01",
		"pve01/local-lvm",
		"storage_01",
		"host.example",
		strings.Repeat("a", MaxResourceIDBytes),
	}

	for _, value := range valid {
		t.Run("valid/"+value, func(t *testing.T) {
			if !ValidExternalResourceID(value) {
				t.Fatal("valid resource identity rejected")
			}
		})
	}

	invalid := []string{
		"",
		" ",
		"100 ",
		" 100",
		"../100",
		"node/../100",
		"node/./100",
		"/node",
		"node/",
		"node//100",
		"node\\100",
		"node:100",
		"node?100",
		"node#100",
		"node%2f100",
		"https://example.com",
		"node\n100",
		"node\x00100",
		"nœud",
		string([]byte{0xff}),
		strings.Repeat("a", MaxResourceIDBytes+1),
	}

	for _, value := range invalid {
		t.Run("invalid/"+value, func(t *testing.T) {
			if ValidExternalResourceID(value) {
				t.Fatal("invalid resource identity accepted")
			}
		})
	}
}

func TestResourceValid(t *testing.T) {
	resources := []Resource{
		validNodeResource(),
		validVMResource(),
		validContainerResource(),
		validStorageResource(),
	}

	for _, resource := range resources {
		t.Run(string(resource.Kind), func(t *testing.T) {
			if err := resource.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResourceWithoutOptionalMeasurements(
	t *testing.T,
) {
	resource := validVMResource()

	resource.Measurements = ResourceMeasurements{}

	if err := resource.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestResourceWithoutVisibleNode(
	t *testing.T,
) {
	resource := validVMResource()

	resource.NodeID = ""

	if err := resource.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestResourceIdentitySurvivesMigration(
	t *testing.T,
) {
	before := validVMResource()

	after := before

	after.NodeID = "pve02"
	after.Name = "Renamed Ubuntu Server"

	if before.Key() != after.Key() {
		t.Fatal("migration changed resource identity")
	}

	if err := after.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestResourceKindsHaveIndependentIdentity(
	t *testing.T,
) {
	vm := validVMResource()

	container := validContainerResource()

	container.ExternalID = vm.ExternalID

	if vm.Key() == container.Key() {
		t.Fatal("resource kinds share an identity")
	}
}

func TestResourceStateCompatibility(t *testing.T) {
	tests := []struct {
		kind    ResourceKind
		allowed []ResourceState
	}{
		{
			ResourceNode,
			[]ResourceState{
				ResourceStateUnknown,
				ResourceStateOnline,
				ResourceStateOffline,
			},
		},
		{
			ResourceVirtualMachine,
			[]ResourceState{
				ResourceStateUnknown,
				ResourceStateRunning,
				ResourceStateStopped,
			},
		},
		{
			ResourceContainer,
			[]ResourceState{
				ResourceStateUnknown,
				ResourceStateRunning,
				ResourceStateStopped,
			},
		},
		{
			ResourceStorage,
			[]ResourceState{
				ResourceStateUnknown,
				ResourceStateAvailable,
				ResourceStateUnavailable,
			},
		},
	}

	states := []ResourceState{
		ResourceStateUnknown,
		ResourceStateOnline,
		ResourceStateOffline,
		ResourceStateRunning,
		ResourceStateStopped,
		ResourceStateAvailable,
		ResourceStateUnavailable,
		"",
		"unexpected",
	}

	for _, tt := range tests {
		for _, state := range states {
			t.Run(
				string(tt.kind)+"/"+string(state),
				func(t *testing.T) {
					expected := false

					for _, allowed := range tt.allowed {
						if state == allowed {
							expected = true
							break
						}
					}

					resource := Resource{
						Kind:       tt.kind,
						ExternalID: "resource-01",
						Name:       "Test Resource",
						State:      state,
					}

					err := resource.Validate()

					if expected && err != nil {
						t.Fatal(err)
					}

					if !expected && !errors.Is(
						err,
						ErrInvalidResource,
					) {
						t.Fatal("incompatible state accepted")
					}
				},
			)
		}
	}
}

func TestResourceInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Resource)
	}{
		{
			"unsupported kind",
			func(r *Resource) {
				r.Kind = "unsupported"
			},
		},
		{
			"invalid external identity",
			func(r *Resource) {
				r.ExternalID = "../resource"
			},
		},
		{
			"empty resource name",
			func(r *Resource) {
				r.Name = ""
			},
		},
		{
			"oversized resource name",
			func(r *Resource) {
				r.Name = strings.Repeat(
					"a",
					MaxResourceNameBytes+1,
				)
			},
		},
		{
			"resource name contains control character",
			func(r *Resource) {
				r.Name = "Node\nName"
			},
		},
		{
			"resource name contains format character",
			func(r *Resource) {
				r.Name = "Node\u202eName"
			},
		},
		{
			"invalid associated node identity",
			func(r *Resource) {
				r.NodeID = "node name"
			},
		},
		{
			"node references hosting node",
			func(r *Resource) {
				r.NodeID = "pve02"
			},
		},
		{
			"node contains shared storage indication",
			func(r *Resource) {
				r.SharedStorage = measurementValue(true)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource := validNodeResource()

			tt.mutate(&resource)

			if err := resource.Validate(); !errors.Is(
				err,
				ErrInvalidResource,
			) {
				t.Fatalf(
					"invalid resource accepted: %v",
					err,
				)
			}
		})
	}
}

func TestResourceMeasurementsValid(t *testing.T) {
	tests := []ResourceMeasurements{
		{},
		{
			CPUUtilization: measurementValue(0.0),
		},
		{
			CPUUtilization: measurementValue(1.0),
		},
		{
			CPUCount: measurementValue(int64(1)),
		},
		{
			MemoryUsedBytes: measurementValue(int64(0)),
			MemoryTotalBytes: measurementValue(
				int64(math.MaxInt64),
			),
		},
		{
			DiskUsedBytes:  measurementValue(int64(0)),
			DiskTotalBytes: measurementValue(int64(0)),
		},
		{
			UptimeSeconds: measurementValue(int64(0)),
		},
	}

	for index, measurements := range tests {
		if err := measurements.Validate(); err != nil {
			t.Fatalf(
				"valid measurement fixture %d rejected: %v",
				index,
				err,
			)
		}
	}
}

func TestResourceMeasurementsInvalid(t *testing.T) {
	tests := []struct {
		name         string
		measurements ResourceMeasurements
	}{
		{
			"negative CPU utilization",
			ResourceMeasurements{
				CPUUtilization: measurementValue(-0.01),
			},
		},
		{
			"excessive CPU utilization",
			ResourceMeasurements{
				CPUUtilization: measurementValue(1.01),
			},
		},
		{
			"NaN CPU utilization",
			ResourceMeasurements{
				CPUUtilization: measurementValue(
					math.NaN(),
				),
			},
		},
		{
			"positive infinite CPU utilization",
			ResourceMeasurements{
				CPUUtilization: measurementValue(
					math.Inf(1),
				),
			},
		},
		{
			"negative infinite CPU utilization",
			ResourceMeasurements{
				CPUUtilization: measurementValue(
					math.Inf(-1),
				),
			},
		},
		{
			"zero CPU count",
			ResourceMeasurements{
				CPUCount: measurementValue(int64(0)),
			},
		},
		{
			"negative CPU count",
			ResourceMeasurements{
				CPUCount: measurementValue(int64(-1)),
			},
		},
		{
			"negative memory usage",
			ResourceMeasurements{
				MemoryUsedBytes: measurementValue(int64(-1)),
			},
		},
		{
			"negative memory capacity",
			ResourceMeasurements{
				MemoryTotalBytes: measurementValue(int64(-1)),
			},
		},
		{
			"negative disk usage",
			ResourceMeasurements{
				DiskUsedBytes: measurementValue(int64(-1)),
			},
		},
		{
			"negative disk capacity",
			ResourceMeasurements{
				DiskTotalBytes: measurementValue(int64(-1)),
			},
		},
		{
			"negative uptime",
			ResourceMeasurements{
				UptimeSeconds: measurementValue(int64(-1)),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.measurements.Validate(); !errors.Is(
				err,
				ErrInvalidResource,
			) {
				t.Fatal("invalid measurement accepted")
			}
		})
	}
}

func TestStorageRejectsIncompatibleMeasurements(
	t *testing.T,
) {
	tests := []ResourceMeasurements{
		{
			CPUUtilization: measurementValue(0.5),
		},
		{
			CPUCount: measurementValue(int64(4)),
		},
		{
			MemoryUsedBytes: measurementValue(int64(0)),
		},
		{
			MemoryTotalBytes: measurementValue(int64(0)),
		},
		{
			UptimeSeconds: measurementValue(int64(0)),
		},
	}

	for index, measurements := range tests {
		resource := validStorageResource()

		resource.Measurements = measurements

		if err := resource.Validate(); !errors.Is(
			err,
			ErrInvalidResource,
		) {
			t.Fatalf(
				"incompatible storage measurement %d accepted",
				index,
			)
		}
	}
}

func TestResourceValidationSanitized(t *testing.T) {
	const marker = "synthetic-sensitive-value"

	resource := validVMResource()

	resource.ExternalID = "https://" + marker

	err := resource.Validate()

	if !errors.Is(err, ErrInvalidResource) {
		t.Fatal("invalid external identity accepted")
	}

	if strings.Contains(err.Error(), marker) {
		t.Fatal("resource validation exposed supplied data")
	}
}
