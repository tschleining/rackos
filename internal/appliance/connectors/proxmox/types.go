package proxmox

// VersionInfo describes the Proxmox VE API
// server version.
//
// This is platform metadata, not a normalized
// RackOS resource.
type VersionInfo struct {
	Version string
	Release string
	RepoID  string
}

type ResourceType string

const (
	ResourceTypeNode    ResourceType = "node"
	ResourceTypeQEMU    ResourceType = "qemu"
	ResourceTypeLXC     ResourceType = "lxc"
	ResourceTypeStorage ResourceType = "storage"
)

// ClusterResource represents one supported
// Proxmox cluster resource observation.
//
// Optional measurements remain pointers so
// absent values cannot be confused with zero.
//
// Measurements retain their Proxmox semantics
// until the normalization stage.
type ClusterResource struct {
	ID   string
	Type ResourceType

	Node    string
	Name    string
	Storage string
	Status  string

	VMID *int64

	CPU    *float64
	MaxCPU *float64

	MemoryBytes    *int64
	MaxMemoryBytes *int64

	DiskBytes    *int64
	MaxDiskBytes *int64

	UptimeSeconds *int64

	Shared *bool
}

// ClusterResourcesResponse contains supported
// resources visible to the configured API token.
//
// Unsupported resource kinds are counted but
// not returned as normalized observations.
//
// Successful decoding always returns a nonnil
// Resources slice, including empty observations.
type ClusterResourcesResponse struct {
	Resources []ClusterResource

	UnsupportedResourceCount int
}
