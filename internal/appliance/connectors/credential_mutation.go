package connectors

import (
	"errors"
	"math"
	"time"
)

var (
	ErrInvalidConnectorCredentialState = errors.New(
		"invalid connector credential state",
	)

	ErrInvalidConnectorMutation = errors.New(
		"invalid connector mutation",
	)

	ErrConnectorRevisionConflict = errors.New(
		"connector revision conflict",
	)

	ErrConnectorRevisionExhausted = errors.New(
		"connector revision exhausted",
	)

	ErrCredentialReplacementRequired = errors.New(
		"connector credential replacement required",
	)

	ErrConnectorCredentialRequired = errors.New(
		"connector credentials required",
	)
)

// ConnectorCredentialState combines connector
// configuration with authoritative credential metadata.
//
// Generation is retained after credential removal.
//
// Provisioned indicates whether an encrypted credential
// record is expected to exist.
type ConnectorCredentialState struct {
	Connector   Connector
	Generation  int64
	Provisioned bool
}

func (state ConnectorCredentialState) Validate() error {
	if err := state.Connector.Validate(); err != nil {
		return ErrInvalidConnectorCredentialState
	}

	if state.Generation < 0 {
		return ErrInvalidConnectorCredentialState
	}

	if state.Provisioned && state.Generation == 0 {
		return ErrInvalidConnectorCredentialState
	}

	if state.Connector.Config.Enabled &&
		!state.Provisioned {
		return ErrInvalidConnectorCredentialState
	}

	return nil
}

type ConnectorMutationType string

const (
	MutationUpdate ConnectorMutationType = "update"

	MutationEnable ConnectorMutationType = "enable"

	MutationDisable ConnectorMutationType = "disable"

	MutationReplaceCredentials ConnectorMutationType = "replace_credentials"

	MutationRemoveCredentials ConnectorMutationType = "remove_credentials"
)

// ConnectorMutation represents a requested connector
// configuration or credential lifecycle change.
//
// Config is required for configuration updates and
// credential replacement.
//
// Other mutation types must not supply configuration.
type ConnectorMutation struct {
	Type   ConnectorMutationType
	Config *ConnectorConfig
}

type CredentialMutationAction string

const (
	CredentialActionPreserve CredentialMutationAction = "preserve"

	CredentialActionReplace CredentialMutationAction = "replace"

	CredentialActionRemove CredentialMutationAction = "remove"
)

// ConnectorMutationPlan describes a proposed change.
//
// The plan does not authorize or persist a mutation.
//
// The repository must enforce the expected revision
// and security state transactionally before committing
// the resulting configuration.
type ConnectorMutationPlan struct {
	Next ConnectorCredentialState

	Changed bool

	CredentialAction CredentialMutationAction
}

// securityConfigurationChanged identifies changes
// that invalidate an existing credential binding.
func securityConfigurationChanged(
	before ConnectorConfig,
	after ConnectorConfig,
) bool {
	return before.Type != after.Type ||
		before.Address != after.Address ||
		before.Port != after.Port ||
		before.ServerName != after.ServerName
}

// PlanConnectorMutation validates and prepares a
// connector lifecycle transition.
//
// Credential replacement and removal leave the
// connector disabled.
//
// Ordinary configuration updates preserve the
// current enabled state and credential generation.
func PlanConnectorMutation(
	current ConnectorCredentialState,
	expectedRevision int64,
	mutation ConnectorMutation,
	now time.Time,
) (ConnectorMutationPlan, error) {
	if err := current.Validate(); err != nil {
		return ConnectorMutationPlan{}, err
	}

	if expectedRevision < 1 {
		return ConnectorMutationPlan{},
			ErrInvalidConnectorMutation
	}

	if expectedRevision != current.Connector.Revision {
		return ConnectorMutationPlan{},
			ErrConnectorRevisionConflict
	}

	next := current

	action := CredentialActionPreserve

	switch mutation.Type {
	case MutationUpdate:
		if mutation.Config == nil {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		cfg := *mutation.Config

		if err := cfg.Validate(); err != nil {
			return ConnectorMutationPlan{}, err
		}

		if cfg.Type != current.Connector.Config.Type ||
			cfg.Enabled != current.Connector.Config.Enabled {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		if current.Provisioned &&
			securityConfigurationChanged(
				current.Connector.Config,
				cfg,
			) {
			return ConnectorMutationPlan{},
				ErrCredentialReplacementRequired
		}

		next.Connector.Config = cfg

	case MutationEnable:
		if mutation.Config != nil {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		if !current.Provisioned {
			return ConnectorMutationPlan{},
				ErrConnectorCredentialRequired
		}

		next.Connector.Config.Enabled = true

	case MutationDisable:
		if mutation.Config != nil {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		next.Connector.Config.Enabled = false

	case MutationReplaceCredentials:
		if mutation.Config == nil {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		cfg := *mutation.Config

		if err := cfg.Validate(); err != nil {
			return ConnectorMutationPlan{}, err
		}

		if cfg.Type != current.Connector.Config.Type ||
			cfg.Enabled {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		generation, err := NextCredentialGeneration(
			current.Generation,
		)

		if err != nil {
			return ConnectorMutationPlan{}, err
		}

		next.Connector.Config = cfg
		next.Generation = generation
		next.Provisioned = true

		action = CredentialActionReplace

	case MutationRemoveCredentials:
		if mutation.Config != nil {
			return ConnectorMutationPlan{},
				ErrInvalidConnectorMutation
		}

		next.Connector.Config.Enabled = false
		next.Provisioned = false

		if current.Provisioned {
			action = CredentialActionRemove
		}

	default:
		return ConnectorMutationPlan{},
			ErrInvalidConnectorMutation
	}

	changed :=
		next.Connector.Config != current.Connector.Config ||
			next.Generation != current.Generation ||
			next.Provisioned != current.Provisioned

	if !changed {
		return ConnectorMutationPlan{
			Next:             current,
			Changed:          false,
			CredentialAction: CredentialActionPreserve,
		}, nil
	}

	if current.Connector.Revision == math.MaxInt64 {
		return ConnectorMutationPlan{},
			ErrConnectorRevisionExhausted
	}

	if !validTimestamp(now) ||
		now.Before(current.Connector.UpdatedAt) {
		return ConnectorMutationPlan{},
			ErrInvalidConnectorMutation
	}

	next.Connector.Revision++
	next.Connector.UpdatedAt = now

	if err := next.Validate(); err != nil {
		return ConnectorMutationPlan{}, err
	}

	return ConnectorMutationPlan{
		Next:             next,
		Changed:          true,
		CredentialAction: action,
	}, nil
}
