package connectors

import "time"

// CollectionSummary contains persistent collection
// metadata without the original resource payload.
type CollectionSummary struct {
	Sequence    int64
	ConnectorID string
	Revision    int64

	StartedAt   time.Time
	CompletedAt time.Time
	Duration    time.Duration

	Classification CollectionClassification
	ResourceCount  *int
}

// ResourceSnapshot represents the currently
// retained successful resource observation.
type ResourceSnapshot struct {
	Collection CollectionSummary
	Resources  []Resource
}

type SnapshotFreshness string

const (
	SnapshotFreshnessNone     SnapshotFreshness = "none"
	SnapshotFreshnessInactive SnapshotFreshness = "inactive"
	SnapshotFreshnessStale    SnapshotFreshness = "stale"
	SnapshotFreshnessFresh    SnapshotFreshness = "fresh"
)

// ConnectorObservation combines configuration,
// collection metadata, and retained resources
// from a consistent persistent observation.
type ConnectorObservation struct {
	State ConnectorCredentialState

	Availability CollectionState
	Freshness    SnapshotFreshness

	Latest   *CollectionSummary
	Snapshot *ResourceSnapshot
}

// deriveCollectionAvailability describes the
// latest known outcome for current configuration.
//
// Historical outcomes must not establish current
// configuration availability.
func deriveCollectionAvailability(
	state ConnectorCredentialState,
	latest *CollectionSummary,
) CollectionState {
	if !state.Connector.Config.Enabled {
		return "disabled"
	}

	if latest == nil ||
		latest.Revision != state.Connector.Revision {
		return "unknown"
	}

	if latest.Classification == CollectionSuccess {
		return "available"
	}

	return "unavailable"
}

// deriveSnapshotFreshness determines whether
// retained resources remain current observations.
//
// Resource operational states are never modified
// by freshness calculation.
func deriveSnapshotFreshness(
	state ConnectorCredentialState,
	latest *CollectionSummary,
	snapshot *ResourceSnapshot,
	now time.Time,
) SnapshotFreshness {
	if snapshot == nil {
		return SnapshotFreshnessNone
	}

	connector := state.Connector

	if !connector.Config.Enabled {
		return SnapshotFreshnessInactive
	}

	if snapshot.Collection.Revision != connector.Revision ||
		latest == nil ||
		latest.Sequence != snapshot.Collection.Sequence ||
		latest.Classification != CollectionSuccess {
		return SnapshotFreshnessStale
	}

	completed := snapshot.Collection.CompletedAt

	if now.Before(completed) {
		return SnapshotFreshnessStale
	}

	maxAge := connector.Config.Interval +
		connector.Config.Timeout

	if now.Sub(completed) > maxAge {
		return SnapshotFreshnessStale
	}

	return SnapshotFreshnessFresh
}

// copyCollectionSummary ensures independently
// returned metadata does not share mutable pointers.
func copyCollectionSummary(
	summary CollectionSummary,
) CollectionSummary {
	if summary.ResourceCount != nil {
		count := *summary.ResourceCount
		summary.ResourceCount = &count
	}

	return summary
}
