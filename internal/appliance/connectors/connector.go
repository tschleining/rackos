package connectors

import (
	"net/netip"
	"time"
)

const (
	DefaultInterval = 60 * time.Second
	MinInterval     = 30 * time.Second
	MaxInterval     = 24 * time.Hour

	DefaultTimeout = 15 * time.Second
	MinTimeout     = time.Second
	MaxTimeout     = 30 * time.Second

	DefaultProxmoxPort uint16 = 8006

	MaxNameBytes       = 128
	MaxServerNameBytes = 253
)

// ConnectorType identifies a compiled-in
// platform connector implementation.
type ConnectorType string

const (
	TypeProxmox ConnectorType = "proxmox"
)

// CollectionState describes the availability
// of connector collection.
//
// Collection state is independent of the
// operational state of individual resources.
type CollectionState string

const (
	StateUnknown     CollectionState = "unknown"
	StateAvailable   CollectionState = "available"
	StateUnavailable CollectionState = "unavailable"
	StateDisabled    CollectionState = "disabled"
)

// ConnectorConfig contains nonsecret,
// administrator-controlled configuration.
//
// Successful configuration validation does
// not authorize an outbound connection.
//
// Credentials and certificate trust material
// are managed independently.
type ConnectorConfig struct {
	Name       string
	Type       ConnectorType
	Address    netip.Addr
	Port       uint16
	ServerName string

	Interval time.Duration
	Timeout  time.Duration
	Enabled  bool
}

// Connector represents a persisted
// connector configuration.
//
// Identity, revision, and timestamps are
// assigned by the appliance.
type Connector struct {
	ID       string
	Revision int64

	Config ConnectorConfig

	CreatedAt time.Time
	UpdatedAt time.Time
}

// DefaultConnectorConfig supplies initial
// connector configuration values.
//
// New connectors are disabled until
// explicitly enabled.
//
// Callers must supply a display name and
// destination address.
func DefaultConnectorConfig(
	kind ConnectorType,
) ConnectorConfig {
	cfg := ConnectorConfig{
		Type:     kind,
		Interval: DefaultInterval,
		Timeout:  DefaultTimeout,
		Enabled:  false,
	}

	switch kind {
	case TypeProxmox:
		cfg.Port = DefaultProxmoxPort
	}

	return cfg
}
