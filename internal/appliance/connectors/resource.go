package connectors

const (
	MaxResourceIDBytes   = 256
	MaxResourceNameBytes = MaxNameBytes

	MaxResourcesPerCollection = 4096
)

// ResourceKind identifies a normalized external
// infrastructure resource.
type ResourceKind string

const (
	ResourceNode           ResourceKind = "node"
	ResourceVirtualMachine ResourceKind = "virtual_machine"
	ResourceContainer      ResourceKind = "container"
	ResourceStorage        ResourceKind = "storage"
)

// ResourceState represents the operational state
// reported by the external platform.
//
// Resource state is independent of connector
// collection availability.
type ResourceState string

const (
	ResourceStateUnknown     ResourceState = "unknown"
	ResourceStateOnline      ResourceState = "online"
	ResourceStateOffline     ResourceState = "offline"
	ResourceStateRunning     ResourceState = "running"
	ResourceStateStopped     ResourceState = "stopped"
	ResourceStateAvailable   ResourceState = "available"
	ResourceStateUnavailable ResourceState = "unavailable"
)

// ResourceKey identifies a resource within its
// originating connector.
//
// Resource identities are case-sensitive and
// independent of mutable display names.
type ResourceKey struct {
	Kind       ResourceKind
	ExternalID string
}

// ResourceMeasurements contains normalized
// optional infrastructure measurements.
//
// A nil measurement represents unavailable or
// unreported information.
//
// A nonnil zero represents a reported zero.
type ResourceMeasurements struct {
	// CPU utilization is a fraction from
	// zero through one, not a percentage.
	CPUUtilization *float64

	// CPUCount represents reported logical
	// or allocated virtual CPU capacity.
	CPUCount *int64

	MemoryUsedBytes  *int64
	MemoryTotalBytes *int64

	DiskUsedBytes  *int64
	DiskTotalBytes *int64

	UptimeSeconds *int64
}

// Resource represents an external platform
// resource observed during a collection.
//
// Connector ownership and observation time
// are established by the containing snapshot.
type Resource struct {
	Kind       ResourceKind
	ExternalID string

	Name  string
	State ResourceState

	// NodeID optionally identifies the hosting
	// or associated node within this connector.
	//
	// The associated node may not be visible
	// under the current credential permissions.
	NodeID string

	// SharedStorage is meaningful only for
	// storage resources.
	//
	// Nil indicates that the external platform
	// did not report whether storage is shared.
	SharedStorage *bool

	Measurements ResourceMeasurements
}

func (resource Resource) Key() ResourceKey {
	return ResourceKey{
		Kind:       resource.Kind,
		ExternalID: resource.ExternalID,
	}
}
