package proxmox

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

var (
	ErrCollectorUnavailable = errors.New(
		"Proxmox collector unavailable",
	)

	ErrInvalidCollectionState = errors.New(
		"invalid Proxmox collection state",
	)

	ErrConnectorDisabled = errors.New(
		"Proxmox connector disabled",
	)

	ErrInvalidCollectionClock = errors.New(
		"invalid Proxmox collection clock",
	)
)

// Collector executes complete Proxmox resource
// collections using protected credential material
// and the shared outbound destination policy.
//
// The collector does not retain decrypted
// credentials or publish collection results.
//
// The zero value is unavailable.
type Collector struct {
	protector *connectors.CredentialProtector

	loadProtector func(
		context.Context,
	) (*connectors.CredentialProtector, error)

	// Private dependency seams permit controlled
	// collection regression tests.
	authorize func(netip.Addr) error

	newClient func(
		connectors.ConnectorConfig,
		connectors.CertificateTrust,
	) (*Client, error)
}

var _ connectors.Collector = (*Collector)(nil)

// NewCollector constructs a Proxmox collector
// bound to the appliance's connector network
// policy and credential protector.
//
// A nil credential protector represents an
// unavailable credential subsystem.
//
// Construction does not initiate network requests.
func NewCollector(
	policy outbound.DestinationPolicy,
	protector *connectors.CredentialProtector,
) *Collector {
	return &Collector{
		protector: protector,

		authorize: policy.Authorize,

		newClient: func(
			cfg connectors.ConnectorConfig,
			trust connectors.CertificateTrust,
		) (*Client, error) {
			return NewClient(
				cfg,
				policy,
				trust,
			)
		},
	}
}

// Collect performs one complete bounded Proxmox
// resource collection.
//
// The configured timeout covers credential
// authentication, client construction, network
// requests, decoding, and normalization.
//
// Parent context cancellation or expiration prevents
// construction of a publishable collection result.
func (collector *Collector) Collect(
	ctx context.Context,
	state connectors.ConnectorCredentialState,
	record *connectors.ProtectedCredentialRecord,
) (connectors.CollectionResult, error) {
	if err := ctx.Err(); err != nil {
		return connectors.CollectionResult{}, err
	}

	if collector == nil ||
		collector.authorize == nil ||
		collector.newClient == nil {
		return connectors.CollectionResult{},
			ErrCollectorUnavailable
	}

	if err := state.Validate(); err != nil {
		return connectors.CollectionResult{},
			ErrInvalidCollectionState
	}

	connector := state.Connector

	if connector.Config.Type != connectors.TypeProxmox {
		return connectors.CollectionResult{},
			ErrInvalidCollectionState
	}

	if !connector.Config.Enabled {
		return connectors.CollectionResult{},
			ErrConnectorDisabled
	}

	// Preserve the monotonic clock reading
	// for elapsed duration measurement.
	started := time.Now()

	startedAt := started.UTC().Truncate(
		time.Millisecond,
	)

	// Do not execute against a configuration
	// whose update timestamp lies in the future.
	if startedAt.Year() > 9999 ||
		startedAt.Before(connector.UpdatedAt) {
		return connectors.CollectionResult{},
			ErrInvalidCollectionClock
	}

	collectionCtx, cancel := context.WithDeadline(
		ctx,
		started.Add(connector.Config.Timeout),
	)

	defer cancel()

	resources, collectionErr :=
		collector.collectResources(
			collectionCtx,
			state,
			record,
		)

	finished := time.Now()

	// Parent cancellation and parent deadline
	// expiration are not platform failures.
	if err := ctx.Err(); err != nil {
		return connectors.CollectionResult{}, err
	}

	// The collection deadline takes precedence
	// over a late successful response.
	if err := collectionCtx.Err(); err != nil {
		collectionErr = err
	}

	elapsed := finished.Sub(started)

	// Account for a deadline whose timer has
	// not yet been processed by the runtime.
	if elapsed >= connector.Config.Timeout {
		collectionErr = context.DeadlineExceeded
	}

	classification, err := ClassifyError(
		collectionErr,
	)

	if err != nil {
		return connectors.CollectionResult{}, err
	}

	if classification != connectors.CollectionSuccess {
		resources = nil
	}

	completedAt := finished.UTC().Truncate(
		time.Millisecond,
	)

	// Reversed wall-clock observations cannot
	// establish trustworthy collection timestamps.
	if completedAt.Before(startedAt) ||
		elapsed < 0 {
		return connectors.CollectionResult{},
			ErrInvalidCollectionClock
	}

	result := connectors.CollectionResult{
		ConnectorID: connector.ID,
		Revision:    connector.Revision,

		StartedAt:   startedAt,
		CompletedAt: completedAt,

		Duration: elapsed.Truncate(
			time.Millisecond,
		),

		Classification: classification,

		Resources: resources,
	}

	if err := result.ValidateForConnector(
		connector,
	); err != nil {
		return connectors.CollectionResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return connectors.CollectionResult{}, err
	}

	// Final result validation must not allow
	// an expired collection to return success.
	if result.Classification != connectors.CollectionTimeout &&
		(collectionCtx.Err() == context.DeadlineExceeded ||
			time.Since(started) >= connector.Config.Timeout) {

		finished = time.Now()

		result.CompletedAt = finished.UTC().Truncate(
			time.Millisecond,
		)

		result.Duration = finished.Sub(started).Truncate(
			time.Millisecond,
		)

		result.Classification =
			connectors.CollectionTimeout

		result.Resources = nil

		if err := result.ValidateForConnector(
			connector,
		); err != nil {
			return connectors.CollectionResult{}, err
		}
	}

	if err := ctx.Err(); err != nil {
		return connectors.CollectionResult{}, err
	}

	return result, nil
}

// collectResources performs the protected
// platform-specific collection operation.
//
// It returns either a complete normalized
// resource snapshot or a classified error.
//
// It returns either a complete normalized
// resource snapshot or a classified error.
func (collector *Collector) collectResources(
	ctx context.Context,
	state connectors.ConnectorCredentialState,
	record *connectors.ProtectedCredentialRecord,
) ([]connectors.Resource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cfg := state.Connector.Config

	// Perform precollection authorization
	// before loading or opening credential material.
	//
	// The protected TCP dialer independently
	// repeats authorization before connecting.
	if err := collector.authorize(
		cfg.Address,
	); err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	protector, err := collector.protectorForCollection(ctx)
	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	opened, err := protector.OpenCurrent(
		state,
		record,
	)

	if err != nil {
		return nil, err
	}

	defer clear(opened.Plaintext)

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	credential, err := DecodeCredential(
		opened.Plaintext,
	)

	// Decoding creates independent credential
	// strings, so the mutable plaintext buffer
	// is no longer required.
	clear(opened.Plaintext)

	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// The authenticated trust configuration
	// must be the one used by the API client.
	client, err := collector.newClient(
		cfg,
		opened.Trust,
	)

	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	response, err := client.ClusterResources(
		ctx,
		credential,
	)

	// Release this local credential reference
	// once the API operation has completed.
	//
	// This does not guarantee memory erasure.
	credential = Credential{}

	if err != nil {
		return nil, err
	}

	return normalizeResources(
		ctx,
		response,
	)
}
