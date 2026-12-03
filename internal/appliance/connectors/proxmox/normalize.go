package proxmox

import (
	"context"
	"math"
	"strings"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

// normalizeResources converts a complete typed
// Proxmox response into shared RackOS resources.
//
// No partial resource snapshot is returned following
// validation failure, resource limit failure,
// or cancellation.
func normalizeResources(
	ctx context.Context,
	response ClusterResourcesResponse,
) ([]connectors.Resource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if response.Resources == nil ||
		response.UnsupportedResourceCount < 0 {
		return nil, ErrInvalidResponse
	}

	if len(response.Resources) >
		connectors.MaxResourcesPerCollection {
		return nil, ErrResourceLimit
	}

	if response.UnsupportedResourceCount >
		MaxClusterResourceRows-len(response.Resources) {
		return nil, ErrResourceLimit
	}

	resources := make(
		[]connectors.Resource,
		0,
		len(response.Resources),
	)

	seen := make(
		map[connectors.ResourceKey]struct{},
		len(response.Resources),
	)

	for _, observed := range response.Resources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		resource, err := normalizeResource(
			observed,
		)

		if err != nil {
			return nil, err
		}

		key := resource.Key()

		if _, exists := seen[key]; exists {
			return nil, ErrInvalidResponse
		}

		seen[key] = struct{}{}

		resources = append(
			resources,
			resource,
		)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return resources, nil
}

// normalizeResource translates a supported Proxmox
// resource into its platform-independent representation.
func normalizeResource(
	observed ClusterResource,
) (connectors.Resource, error) {
	if err := validateResourceIdentity(
		observed,
	); err != nil {
		return connectors.Resource{}, err
	}

	if !validObservedMeasurements(observed) {
		return connectors.Resource{},
			ErrInvalidResponse
	}

	parts := strings.Split(
		observed.ID,
		"/",
	)

	var resource connectors.Resource

	switch observed.Type {
	case ResourceTypeNode:
		resource.Kind = connectors.ResourceNode

		resource.ExternalID = parts[1]

		resource.Name = parts[1]

	case ResourceTypeQEMU:
		resource.Kind =
			connectors.ResourceVirtualMachine

		resource.ExternalID = parts[1]

		resource.Name = observed.Name

		if resource.Name == "" {
			resource.Name = observed.ID
		}

		resource.NodeID = observed.Node

	case ResourceTypeLXC:
		resource.Kind =
			connectors.ResourceContainer

		resource.ExternalID = parts[1]

		resource.Name = observed.Name

		if resource.Name == "" {
			resource.Name = observed.ID
		}

		resource.NodeID = observed.Node

	case ResourceTypeStorage:
		resource.Kind = connectors.ResourceStorage

		resource.ExternalID =
			parts[1] + "/" + parts[2]

		resource.Name = observed.Storage

		resource.NodeID = observed.Node

		resource.SharedStorage =
			copyMeasurement(observed.Shared)

	default:
		return connectors.Resource{},
			ErrInvalidResponse
	}

	resource.State = normalizeResourceState(
		observed.Type,
		observed.Status,
	)

	resource.Measurements =
		normalizeMeasurements(observed)

	// The shared resource model is the final
	// authority for normalized resource validity.
	//
	// Platform validation must not bypass it.
	if err := resource.Validate(); err != nil {
		return connectors.Resource{},
			ErrInvalidResponse
	}

	return resource, nil
}

// normalizeResourceState translates only recognized
// operational states.
//
// Missing or unfamiliar states remain unknown.
// Unknown states must not be inferred as offline,
// stopped, or unavailable.
func normalizeResourceState(
	kind ResourceType,
	status string,
) connectors.ResourceState {
	switch kind {
	case ResourceTypeNode:
		switch status {
		case "online":
			return connectors.ResourceStateOnline

		case "offline":
			return connectors.ResourceStateOffline
		}

	case ResourceTypeQEMU, ResourceTypeLXC:
		switch status {
		case "running":
			return connectors.ResourceStateRunning

		case "stopped":
			return connectors.ResourceStateStopped
		}

	case ResourceTypeStorage:
		switch status {
		case "available":
			return connectors.ResourceStateAvailable

		case "unavailable":
			return connectors.ResourceStateUnavailable
		}
	}

	return connectors.ResourceStateUnknown
}

// validObservedMeasurements independently rejects
// malformed typed measurements.
//
// This provides defense in depth at the boundary
// between platform decoding and normalization.
func validObservedMeasurements(
	observed ClusterResource,
) bool {
	for _, value := range []*float64{
		observed.CPU,
		observed.MaxCPU,
	} {
		if value == nil {
			continue
		}

		if math.IsNaN(*value) ||
			math.IsInf(*value, 0) ||
			*value < 0 {
			return false
		}
	}

	for _, value := range []*int64{
		observed.MemoryBytes,
		observed.MaxMemoryBytes,
		observed.DiskBytes,
		observed.MaxDiskBytes,
		observed.UptimeSeconds,
	} {
		if value != nil && *value < 0 {
			return false
		}
	}

	return true
}

// normalizeMeasurements converts platform measurements
// without inventing missing values or changing their
// units.
//
// Measurements that cannot be represented faithfully
// by the shared resource model remain unavailable.
func normalizeMeasurements(
	observed ClusterResource,
) connectors.ResourceMeasurements {
	measurements := connectors.ResourceMeasurements{
		DiskTotalBytes: copyMeasurement(observed.MaxDiskBytes),
	}

	// QEMU cluster resource disk usage is not
	// a reliable guest filesystem utilization
	// measurement.
	if observed.Type != ResourceTypeQEMU {
		measurements.DiskUsedBytes =
			copyMeasurement(observed.DiskBytes)
	}

	// Storage resources must not contain
	// CPU, memory, or uptime measurements.
	if observed.Type == ResourceTypeStorage {
		return measurements
	}

	measurements.CPUUtilization =
		normalizeCPUUtilization(observed.CPU)

	measurements.CPUCount =
		normalizeCPUCount(observed.MaxCPU)

	measurements.MemoryUsedBytes =
		copyMeasurement(observed.MemoryBytes)

	measurements.MemoryTotalBytes =
		copyMeasurement(observed.MaxMemoryBytes)

	measurements.UptimeSeconds =
		copyMeasurement(observed.UptimeSeconds)

	return measurements
}

// normalizeCPUUtilization preserves supported
// fractional CPU utilization values.
//
// Values outside the shared utilization range
// are not clamped or interpreted as percentages.
func normalizeCPUUtilization(
	value *float64,
) *float64 {
	if value == nil ||
		math.IsNaN(*value) ||
		math.IsInf(*value, 0) ||
		*value < 0 ||
		*value > 1 {
		return nil
	}

	return copyMeasurement(value)
}

// normalizeCPUCount preserves positive,
// exactly integral CPU capacity values.
//
// Fractional capacity cannot be represented
// accurately by an integer CPU count.
//
// Values greater than or equal to 2^63 must
// be rejected before conversion to int64.
func normalizeCPUCount(
	value *float64,
) *int64 {
	if value == nil {
		return nil
	}

	number := *value

	if math.IsNaN(number) ||
		math.IsInf(number, 0) ||
		number < 1 ||
		number >= 0x1p63 ||
		math.Trunc(number) != number {
		return nil
	}

	count := int64(number)

	return &count
}

// copyMeasurement transfers measurement values
// into independently owned resource storage.
//
// Normalized resources must not share mutable
// measurement pointers with decoded API responses.
func copyMeasurement[T any](value *T) *T {
	if value == nil {
		return nil
	}

	copied := *value

	return &copied
}
