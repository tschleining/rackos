package httpserver

import (
	"errors"
	"strconv"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

var errInvalidConnectorResponse = errors.New(
	"invalid connector response",
)

// connectorConfigResponse exposes current connector
// configuration and nonsecret credential lifecycle state.
//
// Internal credential records and encryption metadata
// must never be serialized through this response.
type connectorConfigResponse struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`

	Name       string `json:"name"`
	Type       string `json:"type"`
	Address    string `json:"address"`
	Port       uint16 `json:"port"`
	ServerName string `json:"server_name"`

	IntervalSeconds int64 `json:"interval_seconds"`
	TimeoutSeconds  int64 `json:"timeout_seconds"`

	Enabled bool `json:"enabled"`

	CredentialsProvisioned bool   `json:"credentials_provisioned"`
	CredentialGeneration   string `json:"credential_generation"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type connectorListResponse struct {
	Connectors []connectorConfigResponse `json:"connectors"`
	Total      int                       `json:"total"`
}

// connectorCollectionResponse exposes nonsecret
// historical collection metadata.
//
// Revisions and publication sequences use decimal
// strings to preserve signed 64-bit precision.
type connectorCollectionResponse struct {
	ConnectorID string `json:"connector_id"`
	Revision    string `json:"revision"`
	Sequence    string `json:"sequence"`

	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`

	DurationMillis int64 `json:"duration_millis"`

	Classification string `json:"classification"`
	ResourceCount  *int   `json:"resource_count"`
}

type connectorHistoryResponse struct {
	Results []connectorCollectionResponse `json:"results"`
}

// toConnectorConfigResponse converts validated
// connector state into its public representation.
func toConnectorConfigResponse(
	state connectors.ConnectorCredentialState,
) (connectorConfigResponse, error) {
	if err := state.Validate(); err != nil {
		return connectorConfigResponse{},
			errInvalidConnectorResponse
	}

	connector := state.Connector
	cfg := connector.Config

	return connectorConfigResponse{
		ID: connector.ID,

		Revision: strconv.FormatInt(
			connector.Revision,
			10,
		),

		Name:       cfg.Name,
		Type:       string(cfg.Type),
		Address:    cfg.Address.String(),
		Port:       cfg.Port,
		ServerName: cfg.ServerName,

		IntervalSeconds: int64(
			cfg.Interval / time.Second,
		),

		TimeoutSeconds: int64(
			cfg.Timeout / time.Second,
		),

		Enabled: cfg.Enabled,

		CredentialsProvisioned: state.Provisioned,

		CredentialGeneration: strconv.FormatInt(
			state.Generation,
			10,
		),

		CreatedAt: connector.CreatedAt.UTC(),
		UpdatedAt: connector.UpdatedAt.UTC(),
	}, nil
}

// toConnectorListResponse converts a bounded
// connector inventory into its public representation.
//
// Repository ordering is preserved.
//
// Invalid records prevent returning a partial list.
func toConnectorListResponse(
	states []connectors.ConnectorCredentialState,
) (connectorListResponse, error) {
	if len(states) > connectors.MaxStoredConnectors {
		return connectorListResponse{},
			errInvalidConnectorResponse
	}

	response := connectorListResponse{
		Connectors: make(
			[]connectorConfigResponse,
			0,
			len(states),
		),

		Total: len(states),
	}

	seen := make(map[string]struct{}, len(states))

	for _, state := range states {
		record, err := toConnectorConfigResponse(
			state,
		)
		if err != nil {
			return connectorListResponse{}, err
		}

		if _, exists := seen[record.ID]; exists {
			return connectorListResponse{},
				errInvalidConnectorResponse
		}

		seen[record.ID] = struct{}{}

		response.Connectors = append(
			response.Connectors,
			record,
		)
	}

	return response, nil
}

// toConnectorCollectionResponse converts persisted
// collection metadata into its public representation.
//
// Collection classifications and resource counts
// must satisfy the existing collection contract.
func toConnectorCollectionResponse(
	summary connectors.CollectionSummary,
) (connectorCollectionResponse, error) {
	if summary.Sequence < 1 {
		return connectorCollectionResponse{},
			errInvalidConnectorResponse
	}

	// Reuse collection validation without
	// reconstructing historical resource data.
	result := connectors.CollectionResult{
		ConnectorID: summary.ConnectorID,
		Revision:    summary.Revision,

		StartedAt:   summary.StartedAt,
		CompletedAt: summary.CompletedAt,

		Duration:       summary.Duration,
		Classification: summary.Classification,
	}

	var resourceCount *int

	if summary.Classification ==
		connectors.CollectionSuccess {

		// Successful collections require an explicit
		// resource count, including zero.
		if summary.ResourceCount == nil ||
			*summary.ResourceCount < 0 ||
			*summary.ResourceCount > 4096 {
			return connectorCollectionResponse{},
				errInvalidConnectorResponse
		}

		count := *summary.ResourceCount
		resourceCount = &count

		result.Resources = make(
			[]connectors.Resource,
			0,
		)
	} else if summary.ResourceCount != nil {
		return connectorCollectionResponse{},
			errInvalidConnectorResponse
	}

	if err := result.Validate(); err != nil {
		return connectorCollectionResponse{},
			errInvalidConnectorResponse
	}

	return connectorCollectionResponse{
		ConnectorID: summary.ConnectorID,

		Revision: strconv.FormatInt(
			summary.Revision,
			10,
		),

		Sequence: strconv.FormatInt(
			summary.Sequence,
			10,
		),

		StartedAt:   summary.StartedAt.UTC(),
		CompletedAt: summary.CompletedAt.UTC(),

		DurationMillis: summary.Duration.Milliseconds(),

		Classification: string(
			summary.Classification,
		),

		ResourceCount: resourceCount,
	}, nil
}

// toConnectorHistoryResponse converts the retained
// collection history of an existing connector.
//
// Historical results may belong to earlier connector
// revisions but must belong to the requested identity.
//
// Publication sequences must strictly decrease.
func toConnectorHistoryResponse(
	id string,
	summaries []connectors.CollectionSummary,
) (connectorHistoryResponse, error) {
	if !connectors.ValidConnectorID(id) ||
		len(summaries) > connectors.MaxCollectionHistory {
		return connectorHistoryResponse{},
			errInvalidConnectorResponse
	}

	response := connectorHistoryResponse{
		Results: make(
			[]connectorCollectionResponse,
			0,
			len(summaries),
		),
	}

	var previousSequence int64

	for _, summary := range summaries {
		if summary.ConnectorID != id {
			return connectorHistoryResponse{},
				errInvalidConnectorResponse
		}

		if previousSequence != 0 &&
			summary.Sequence >= previousSequence {
			return connectorHistoryResponse{},
				errInvalidConnectorResponse
		}

		record, err :=
			toConnectorCollectionResponse(summary)

		if err != nil {
			return connectorHistoryResponse{}, err
		}

		response.Results = append(
			response.Results,
			record,
		)

		previousSequence = summary.Sequence
	}

	return response, nil
}

// connectorResourceMeasurementsResponse exposes
// optional normalized infrastructure measurements.
//
// Signed 64-bit measurements use decimal strings
// to preserve precision in JavaScript clients.
//
// Unavailable measurements remain explicit nulls.
type connectorResourceMeasurementsResponse struct {
	CPUUtilization *float64 `json:"cpu_utilization"`
	CPUCount       *string  `json:"cpu_count"`

	MemoryUsedBytes  *string `json:"memory_used_bytes"`
	MemoryTotalBytes *string `json:"memory_total_bytes"`

	DiskUsedBytes  *string `json:"disk_used_bytes"`
	DiskTotalBytes *string `json:"disk_total_bytes"`

	UptimeSeconds *string `json:"uptime_seconds"`
}

// connectorResourceResponse represents one
// normalized external infrastructure resource.
type connectorResourceResponse struct {
	Kind       string `json:"kind"`
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
	State      string `json:"state"`
	NodeID     string `json:"node_id"`

	SharedStorage *bool `json:"shared_storage"`

	Measurements connectorResourceMeasurementsResponse `json:"measurements"`
}

// connectorSnapshotResponse represents the last
// retained successful resource collection.
type connectorSnapshotResponse struct {
	Collection connectorCollectionResponse `json:"collection"`

	Resources []connectorResourceResponse `json:"resources"`
}

// connectorObservationResponse represents the
// current configuration and its persisted
// collection observations.
type connectorObservationResponse struct {
	connectorConfigResponse

	Availability string `json:"availability"`
	Freshness    string `json:"freshness"`

	LatestCollection *connectorCollectionResponse `json:"latest_collection"`

	Snapshot *connectorSnapshotResponse `json:"snapshot"`
}

// connectorOptionalInt64 converts an optional
// measurement without losing integer precision.
func connectorOptionalInt64(value *int64) *string {
	if value == nil {
		return nil
	}

	encoded := strconv.FormatInt(*value, 10)

	return &encoded
}

func toConnectorResourceResponse(
	resource connectors.Resource,
) (connectorResourceResponse, error) {
	if err := resource.Validate(); err != nil {
		return connectorResourceResponse{},
			errInvalidConnectorResponse
	}

	measurements := resource.Measurements

	response := connectorResourceResponse{
		Kind:       string(resource.Kind),
		ExternalID: resource.ExternalID,
		Name:       resource.Name,
		State:      string(resource.State),
		NodeID:     resource.NodeID,

		Measurements: connectorResourceMeasurementsResponse{
			CPUCount: connectorOptionalInt64(
				measurements.CPUCount,
			),

			MemoryUsedBytes: connectorOptionalInt64(
				measurements.MemoryUsedBytes,
			),

			MemoryTotalBytes: connectorOptionalInt64(
				measurements.MemoryTotalBytes,
			),

			DiskUsedBytes: connectorOptionalInt64(
				measurements.DiskUsedBytes,
			),

			DiskTotalBytes: connectorOptionalInt64(
				measurements.DiskTotalBytes,
			),

			UptimeSeconds: connectorOptionalInt64(
				measurements.UptimeSeconds,
			),
		},
	}

	// Response objects must not retain mutable
	// references to repository measurements.
	if measurements.CPUUtilization != nil {
		value := *measurements.CPUUtilization

		response.Measurements.CPUUtilization = &value
	}

	if resource.SharedStorage != nil {
		value := *resource.SharedStorage

		response.SharedStorage = &value
	}

	return response, nil
}

// toConnectorSnapshotResponse converts a retained
// successful collection and its normalized resources.
//
// Invalid or incomplete snapshots must not produce
// partial successful HTTP responses.
func toConnectorSnapshotResponse(
	snapshot connectors.ResourceSnapshot,
) (connectorSnapshotResponse, error) {
	collection, err := toConnectorCollectionResponse(
		snapshot.Collection,
	)
	if err != nil {
		return connectorSnapshotResponse{}, err
	}

	if snapshot.Collection.Classification !=
		connectors.CollectionSuccess ||
		collection.ResourceCount == nil ||
		*collection.ResourceCount != len(snapshot.Resources) {
		return connectorSnapshotResponse{},
			errInvalidConnectorResponse
	}

	response := connectorSnapshotResponse{
		Collection: collection,

		Resources: make(
			[]connectorResourceResponse,
			0,
			len(snapshot.Resources),
		),
	}

	seen := make(
		map[connectors.ResourceKey]struct{},
		len(snapshot.Resources),
	)

	for _, resource := range snapshot.Resources {
		record, err := toConnectorResourceResponse(
			resource,
		)
		if err != nil {
			return connectorSnapshotResponse{}, err
		}

		key := resource.Key()

		if _, exists := seen[key]; exists {
			return connectorSnapshotResponse{},
				errInvalidConnectorResponse
		}

		seen[key] = struct{}{}

		response.Resources = append(
			response.Resources,
			record,
		)
	}

	return response, nil
}

// toConnectorObservationResponse converts a
// consistent repository observation.
//
// Availability and freshness remain authoritative
// repository properties.
//
// Serialization verifies structural consistency
// without independently evaluating snapshot age.
func toConnectorObservationResponse(
	observation connectors.ConnectorObservation,
) (connectorObservationResponse, error) {
	config, err := toConnectorConfigResponse(
		observation.State,
	)
	if err != nil {
		return connectorObservationResponse{}, err
	}

	current := observation.State.Connector

	availability := string(observation.Availability)
	freshness := string(observation.Freshness)

	switch availability {
	case "unknown", "available", "unavailable", "disabled":
	default:
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	switch freshness {
	case "none", "inactive", "stale", "fresh":
	default:
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	response := connectorObservationResponse{
		connectorConfigResponse: config,

		Availability: availability,
		Freshness:    freshness,
	}

	expectedAvailability := "unknown"

	if !current.Config.Enabled {
		expectedAvailability = "disabled"
	}

	if observation.Latest != nil {
		latest := observation.Latest

		if latest.ConnectorID != current.ID ||
			latest.Revision > current.Revision ||
			(latest.Revision == current.Revision &&
				latest.StartedAt.Before(current.UpdatedAt)) {
			return connectorObservationResponse{},
				errInvalidConnectorResponse
		}

		record, err := toConnectorCollectionResponse(
			*latest,
		)
		if err != nil {
			return connectorObservationResponse{}, err
		}

		response.LatestCollection = &record

		if current.Config.Enabled &&
			latest.Revision == current.Revision {
			expectedAvailability = "unavailable"

			if latest.Classification ==
				connectors.CollectionSuccess {
				expectedAvailability = "available"
			}
		}
	}

	if availability != expectedAvailability {
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	if observation.Snapshot == nil {
		if freshness != "none" {
			return connectorObservationResponse{},
				errInvalidConnectorResponse
		}

		// A successful collection for the current
		// revision must have a retained snapshot.
		if observation.Latest != nil &&
			observation.Latest.Revision == current.Revision &&
			observation.Latest.Classification ==
				connectors.CollectionSuccess {
			return connectorObservationResponse{},
				errInvalidConnectorResponse
		}

		return response, nil
	}

	if !observation.State.Provisioned ||
		observation.Latest == nil {
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	snapshot := observation.Snapshot
	latest := observation.Latest

	collection := snapshot.Collection

	if collection.ConnectorID != current.ID ||
		collection.Revision > current.Revision ||
		collection.Revision > latest.Revision ||
		collection.Sequence > latest.Sequence ||
		(collection.Revision == current.Revision &&
			collection.StartedAt.Before(current.UpdatedAt)) {
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	record, err := toConnectorSnapshotResponse(
		*snapshot,
	)
	if err != nil {
		return connectorObservationResponse{}, err
	}

	// A snapshot represents the most recent retained
	// successful collection.
	if latest.Classification == connectors.CollectionSuccess &&
		collection.Sequence != latest.Sequence {
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	if collection.Sequence == latest.Sequence &&
		!sameConnectorCollectionResponse(
			record.Collection,
			*response.LatestCollection,
		) {
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	switch {
	case !current.Config.Enabled:
		if freshness != "inactive" {
			return connectorObservationResponse{},
				errInvalidConnectorResponse
		}

	case freshness == "fresh":
		if collection.Revision != current.Revision ||
			collection.Sequence != latest.Sequence ||
			latest.Classification !=
				connectors.CollectionSuccess {
			return connectorObservationResponse{},
				errInvalidConnectorResponse
		}

	case freshness != "stale":
		return connectorObservationResponse{},
			errInvalidConnectorResponse
	}

	response.Snapshot = &record

	return response, nil
}

// sameConnectorCollectionResponse compares collection
// metadata by value rather than pointer identity.
func sameConnectorCollectionResponse(
	first connectorCollectionResponse,
	second connectorCollectionResponse,
) bool {
	if (first.ResourceCount == nil) !=
		(second.ResourceCount == nil) {
		return false
	}

	if first.ResourceCount != nil &&
		*first.ResourceCount != *second.ResourceCount {
		return false
	}

	first.ResourceCount = nil
	second.ResourceCount = nil

	return first == second
}
