package connectors

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

var ErrInvalidResource = errors.New(
	"invalid connector resource",
)

func invalidResource(reason string) error {
	return fmt.Errorf(
		"%w: %s",
		ErrInvalidResource,
		reason,
	)
}

// ValidExternalResourceID validates the normalized
// identity of an external platform resource.
//
// Resource identities are opaque identifiers,
// not URLs or filesystem paths.
//
// Slash-separated identity segments are permitted
// for platform resources requiring composite
// identities.
func ValidExternalResourceID(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxResourceIDBytes {
		return false
	}

	for _, character := range value {
		switch {
		case character >= 'a' && character <= 'z':
		case character >= 'A' && character <= 'Z':
		case character >= '0' && character <= '9':
		case character == '-':
		case character == '_':
		case character == '.':
		case character == '/':
		default:
			return false
		}
	}

	for _, segment := range strings.Split(
		value,
		"/",
	) {
		if segment == "" ||
			segment == "." ||
			segment == ".." {
			return false
		}
	}

	return true
}

func validResourceState(
	kind ResourceKind,
	state ResourceState,
) bool {
	switch kind {
	case ResourceNode:
		return state == ResourceStateUnknown ||
			state == ResourceStateOnline ||
			state == ResourceStateOffline

	case ResourceVirtualMachine,
		ResourceContainer:

		return state == ResourceStateUnknown ||
			state == ResourceStateRunning ||
			state == ResourceStateStopped

	case ResourceStorage:
		return state == ResourceStateUnknown ||
			state == ResourceStateAvailable ||
			state == ResourceStateUnavailable

	default:
		return false
	}
}

func nonnegativeMeasurement(
	value *int64,
) bool {
	return value == nil || *value >= 0
}

func (measurements ResourceMeasurements) Validate() error {
	if measurements.CPUUtilization != nil {
		value := *measurements.CPUUtilization

		if math.IsNaN(value) ||
			math.IsInf(value, 0) ||
			value < 0 ||
			value > 1 {
			return invalidResource(
				"invalid CPU utilization",
			)
		}
	}

	if measurements.CPUCount != nil &&
		*measurements.CPUCount <= 0 {
		return invalidResource(
			"invalid CPU capacity",
		)
	}

	if !nonnegativeMeasurement(
		measurements.MemoryUsedBytes,
	) || !nonnegativeMeasurement(
		measurements.MemoryTotalBytes,
	) {
		return invalidResource(
			"invalid memory measurement",
		)
	}

	if !nonnegativeMeasurement(
		measurements.DiskUsedBytes,
	) || !nonnegativeMeasurement(
		measurements.DiskTotalBytes,
	) {
		return invalidResource(
			"invalid disk measurement",
		)
	}

	if !nonnegativeMeasurement(
		measurements.UptimeSeconds,
	) {
		return invalidResource(
			"invalid uptime measurement",
		)
	}

	return nil
}

// Validate verifies a normalized resource.
//
// Validation does not establish that associated
// resources are visible under the external
// platform's current credential permissions.
func (resource Resource) Validate() error {
	if !ValidExternalResourceID(
		resource.ExternalID,
	) {
		return invalidResource(
			"invalid external identity",
		)
	}

	if !validName(resource.Name) {
		return invalidResource(
			"invalid resource name",
		)
	}

	if !validResourceState(
		resource.Kind,
		resource.State,
	) {
		return invalidResource(
			"invalid resource kind or state",
		)
	}

	if resource.NodeID != "" &&
		!ValidExternalResourceID(
			resource.NodeID,
		) {
		return invalidResource(
			"invalid associated node identity",
		)
	}

	if resource.Kind == ResourceNode &&
		resource.NodeID != "" {
		return invalidResource(
			"node resources cannot reference a hosting node",
		)
	}

	if resource.Kind != ResourceStorage &&
		resource.SharedStorage != nil {
		return invalidResource(
			"shared storage state requires a storage resource",
		)
	}

	if err := resource.Measurements.Validate(); err != nil {
		return err
	}

	if resource.Kind == ResourceStorage {
		measurements := resource.Measurements

		if measurements.CPUUtilization != nil ||
			measurements.CPUCount != nil ||
			measurements.MemoryUsedBytes != nil ||
			measurements.MemoryTotalBytes != nil ||
			measurements.UptimeSeconds != nil {
			return invalidResource(
				"storage resource contains incompatible measurements",
			)
		}
	}

	return nil
}
