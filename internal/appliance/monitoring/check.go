package monitoring

import (
	"net/netip"
	"time"
)

const (
	DefaultInterval = 60 * time.Second
	MinInterval     = 30 * time.Second
	MaxInterval     = 24 * time.Hour

	DefaultTimeout = 5 * time.Second
	MinTimeout     = time.Second
	MaxTimeout     = 10 * time.Second

	MaxChecks               = 128
	MaxConcurrentExecutions = 8
	MaxResultsPerCheck      = 1024

	MaxNameBytes       = 128
	MaxPathBytes       = 1024
	MaxServerNameBytes = 253
)

type CheckType string

const (
	TypeTCP   CheckType = "tcp"
	TypeHTTP  CheckType = "http"
	TypeHTTPS CheckType = "https"
)

type HealthState string

const (
	StateUnknown   HealthState = "unknown"
	StateHealthy   HealthState = "healthy"
	StateUnhealthy HealthState = "unhealthy"
	StateDisabled  HealthState = "disabled"
)

// CheckConfig contains administrator-controlled
// monitoring configuration.
type CheckConfig struct {
	Name       string
	Type       CheckType
	Address    netip.Addr
	Port       uint16
	Path       string
	ServerName string

	Interval time.Duration
	Timeout  time.Duration
	Enabled  bool
}

// Check represents a persisted monitoring configuration.
//
// Identity, revision, and timestamps are assigned by
// the appliance rather than the administrator.
type Check struct {
	ID       string
	Revision int64

	Config CheckConfig

	CreatedAt time.Time
	UpdatedAt time.Time
}

// DefaultCheckConfig supplies initial operational settings.
//
// New checks are disabled until explicitly enabled.
// Callers must supply a name and destination.
func DefaultCheckConfig(kind CheckType) CheckConfig {
	cfg := CheckConfig{
		Type:     kind,
		Interval: DefaultInterval,
		Timeout:  DefaultTimeout,
		Enabled:  false,
	}

	switch kind {
	case TypeHTTP:
		cfg.Port = 80
		cfg.Path = "/"

	case TypeHTTPS:
		cfg.Port = 443
		cfg.Path = "/"
	}

	return cfg
}
