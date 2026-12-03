package proxmox

import (
	"context"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

// NewPersistentCollector constructs a native Proxmox
// collector that loads its credential protector from
// authoritative persistent storage for each collection.
//
// Construction does not load or initialize key material.
func NewPersistentCollector(
	policy outbound.DestinationPolicy,
	keys *connectors.CredentialKeyRepository,
) *Collector {
	collector := NewCollector(policy, nil)

	collector.loadProtector = func(
		ctx context.Context,
	) (*connectors.CredentialProtector, error) {
		if keys == nil {
			return nil, connectors.ErrCredentialCipherUnavailable
		}

		return keys.LoadProtector(ctx)
	}

	return collector
}

// protectorForCollection resolves the credential
// protector for an individual collection attempt.
//
// Persistent protectors are not retained by the
// collector after the collection completes.
func (collector *Collector) protectorForCollection(
	ctx context.Context,
) (*connectors.CredentialProtector, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if collector.loadProtector == nil {
		if collector.protector == nil {
			return nil, connectors.ErrCredentialCipherUnavailable
		}

		return collector.protector, nil
	}

	protector, err := collector.loadProtector(ctx)

	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}

	if err != nil || protector == nil {
		return nil, connectors.ErrCredentialCipherUnavailable
	}

	return protector, nil
}
