package connectors

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func requireConnectorObservation(
	t *testing.T,
	r *Repository,
	id string,
) ConnectorObservation {
	t.Helper()

	observation, err := r.Observation(
		context.Background(),
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	return observation
}

func setObservationClock(
	r *Repository,
	now time.Time,
) {
	r.now = func() time.Time {
		return now
	}
}

func TestConnectorRepositoryObservationNewConnector(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, r)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if !reflect.DeepEqual(observation.State, state) ||
		observation.Availability != "disabled" ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Latest != nil ||
		observation.Snapshot != nil {
		t.Fatal("incorrect initial connector observation")
	}
}

func TestConnectorRepositoryObservationAwaitingCollection(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "unknown" ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Latest != nil ||
		observation.Snapshot != nil {
		t.Fatal("uncollected connector acquired observations")
	}
}

func TestConnectorRepositoryObservationSuccess(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	sequence := requirePublishedCollection(t, r, result)

	setObservationClock(
		r,
		result.CompletedAt.Add(time.Second),
	)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "available" ||
		observation.Freshness != SnapshotFreshnessFresh ||
		observation.Latest == nil ||
		observation.Snapshot == nil {
		t.Fatal("incorrect successful observation")
	}

	if observation.Latest.Sequence != sequence ||
		observation.Snapshot.Collection.Sequence != sequence {
		t.Fatal("incorrect observation publication sequence")
	}

	if !reflect.DeepEqual(
		result.Resources,
		observation.Snapshot.Resources,
	) {
		t.Fatal("persisted resource measurements changed")
	}

	if observation.Latest.ResourceCount == nil ||
		*observation.Latest.ResourceCount != 1 {
		t.Fatal("incorrect successful resource count")
	}
}
func TestConnectorRepositoryObservationFailure(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	success := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	first := requirePublishedCollection(t, r, success)

	failure := publicationTestResult(
		state,
		2,
		CollectionTimeout,
	)

	second := requirePublishedCollection(t, r, failure)

	setObservationClock(r, failure.CompletedAt)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "unavailable" ||
		observation.Freshness != SnapshotFreshnessStale ||
		observation.Latest == nil ||
		observation.Snapshot == nil {
		t.Fatal("incorrect failed observation")
	}

	if observation.Latest.Sequence != second ||
		observation.Snapshot.Collection.Sequence != first {
		t.Fatal("failure replaced successful observation")
	}

	if observation.Latest.ResourceCount != nil {
		t.Fatal("failed observation contains resource count")
	}

	if !reflect.DeepEqual(
		success.Resources,
		observation.Snapshot.Resources,
	) {
		t.Fatal("failure changed previously observed resource states")
	}
}

func TestConnectorRepositoryObservationFailureWithoutSnapshot(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionAuthenticationFailed,
	)

	requirePublishedCollection(t, r, result)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "unavailable" ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Latest == nil ||
		observation.Snapshot != nil {
		t.Fatal("failed collection fabricated a snapshot")
	}
}

func TestConnectorRepositoryObservationEmptySnapshot(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	result.Resources = []Resource{}

	requirePublishedCollection(t, r, result)

	setObservationClock(r, result.CompletedAt)

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "available" ||
		observation.Freshness != SnapshotFreshnessFresh ||
		observation.Snapshot == nil ||
		observation.Snapshot.Resources == nil ||
		len(observation.Snapshot.Resources) != 0 {
		t.Fatal("successful empty snapshot was lost")
	}

	count := observation.Snapshot.Collection.ResourceCount

	if count == nil || *count != 0 {
		t.Fatal("empty snapshot has incorrect resource count")
	}
}
func TestConnectorRepositoryObservationFreshnessAge(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	requirePublishedCollection(t, r, result)

	maxAge := state.Connector.Config.Interval +
		state.Connector.Config.Timeout

	tests := []struct {
		name string
		age  time.Duration
		want SnapshotFreshness
	}{
		{"future observation", -time.Millisecond, SnapshotFreshnessStale},
		{"new observation", 0, SnapshotFreshnessFresh},
		{"within interval", time.Second, SnapshotFreshnessFresh},
		{"exact boundary", maxAge, SnapshotFreshnessFresh},
		{"expired observation", maxAge + time.Millisecond, SnapshotFreshnessStale},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setObservationClock(
				r,
				result.CompletedAt.Add(tt.age),
			)

			observation := requireConnectorObservation(
				t,
				r,
				state.Connector.ID,
			)

			if observation.Freshness != tt.want {
				t.Fatalf(
					"expected freshness %s, got %s",
					tt.want,
					observation.Freshness,
				)
			}

			if observation.Availability != "available" {
				t.Fatal("snapshot age changed last collection outcome")
			}
		})
	}
}

func TestConnectorRepositoryObservationPreviousRevision(
	t *testing.T,
) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	sequence := requirePublishedCollection(t, r, result)

	setObservationClock(
		r,
		result.CompletedAt.Add(time.Second),
	)

	cfg := state.Connector.Config
	cfg.Name = "Renamed Proxmox"

	next, err := r.MutateConfig(
		ctx,
		state.Connector.ID,
		state.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if !reflect.DeepEqual(observation.State, next) ||
		observation.Availability != "unknown" ||
		observation.Freshness != SnapshotFreshnessStale ||
		observation.Snapshot == nil {
		t.Fatal("previous configuration established current availability")
	}

	if observation.Snapshot.Collection.Sequence != sequence {
		t.Fatal("ordinary configuration update lost snapshot")
	}

	recovered := publicationTestResult(
		next,
		1,
		CollectionSuccess,
	)

	requirePublishedCollection(t, r, recovered)

	setObservationClock(r, recovered.CompletedAt)

	observation = requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "available" ||
		observation.Freshness != SnapshotFreshnessFresh {
		t.Fatal("current revision did not restore freshness")
	}
}
func TestConnectorRepositoryObservationDisabled(t *testing.T) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	sequence := requirePublishedCollection(t, r, result)

	setObservationClock(
		r,
		result.CompletedAt.Add(time.Second),
	)

	disabled, err := r.MutateConfig(
		ctx,
		state.Connector.ID,
		state.Connector.Revision,
		ConnectorMutation{
			Type: MutationDisable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "disabled" ||
		observation.Freshness != SnapshotFreshnessInactive ||
		observation.Snapshot == nil ||
		observation.Snapshot.Collection.Sequence != sequence {
		t.Fatal("disabling did not preserve inactive observation")
	}

	_, err = r.MutateConfig(
		ctx,
		disabled.Connector.ID,
		disabled.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	observation = requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "unknown" ||
		observation.Freshness != SnapshotFreshnessStale ||
		observation.Snapshot == nil {
		t.Fatal("reenabling fabricated a fresh observation")
	}
}
func TestConnectorRepositoryObservationResourceCountMismatch(
	t *testing.T,
) {
	r, db := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	sequence := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	_, err := db.Exec(`
		UPDATE connector_collection_results
		SET resource_count = 2
		WHERE sequence = ?
	`,
		sequence,
	)
	if err != nil {
		t.Fatal(err)
	}

	observation, err := r.Observation(
		context.Background(),
		state.Connector.ID,
	)

	if !errors.Is(err, ErrInvalidStoredCollection) ||
		observation.Snapshot != nil {
		t.Fatal("inconsistent resource count returned observations")
	}
}

func TestConnectorRepositoryObservationInvalidStoredResource(
	t *testing.T,
) {
	r, db := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	// SQL validates identifier length, but
	// shared validation rejects traversal segments.
	_, err := db.Exec(`
		UPDATE connector_resources
		SET external_id = '../invalid'
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	observation, err := r.Observation(
		context.Background(),
		state.Connector.ID,
	)

	if !errors.Is(err, ErrInvalidStoredResource) ||
		observation.Snapshot != nil {
		t.Fatal("invalid persisted resource returned observations")
	}
}

func TestConnectorRepositoryObservationOwnership(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	first := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	*first.Latest.ResourceCount = 99

	if *first.Snapshot.Collection.ResourceCount != 1 {
		t.Fatal("observation metadata shares mutable pointers")
	}

	*first.Snapshot.Resources[0].Measurements.CPUCount = 99

	second := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if *second.Latest.ResourceCount != 1 ||
		*second.Snapshot.Resources[0].Measurements.CPUCount != 8 {
		t.Fatal("returned observations share persistent state")
	}
}
func TestConnectorRepositoryObservationMissingSnapshot(
	t *testing.T,
) {
	r, db := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	_, err := db.Exec(`
		DELETE FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = r.Observation(
		context.Background(),
		state.Connector.ID,
	)

	if !errors.Is(err, ErrInvalidStoredCollection) {
		t.Fatal("missing current successful snapshot was accepted")
	}
}

func TestConnectorRepositoryObservationCredentialsRemoved(
	t *testing.T,
) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	requirePublishedCollection(t, r, result)

	setObservationClock(
		r,
		result.CompletedAt.Add(time.Second),
	)

	_, err := r.RemoveCredentials(
		ctx,
		state.Connector.ID,
		state.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Availability != "disabled" ||
		observation.Freshness != SnapshotFreshnessNone ||
		observation.Snapshot != nil ||
		observation.Latest == nil {
		t.Fatal("credential removal exposed previous resource observations")
	}
}
func TestConnectorRepositoryCollectionHistoryEmpty(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, r)

	history, err := r.CollectionHistory(
		context.Background(),
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if history == nil || len(history) != 0 {
		t.Fatal("empty collection history was not preserved")
	}
}

func TestConnectorRepositoryCollectionHistoryOrder(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	first := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	second := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 2, CollectionTimeout),
	)

	third := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 3, CollectionSuccess),
	)

	history, err := r.CollectionHistory(
		context.Background(),
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 3 ||
		history[0].Sequence != third ||
		history[1].Sequence != second ||
		history[2].Sequence != first {
		t.Fatal("collection history ordering is incorrect")
	}

	if history[0].ResourceCount == nil ||
		history[1].ResourceCount != nil ||
		history[2].ResourceCount == nil {
		t.Fatal("history resource count semantics changed")
	}
}

func TestConnectorRepositoryCollectionHistoryRetention(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	pinned := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	var latest int64

	for offset := 2; offset <= MaxCollectionHistory+5; offset++ {
		latest = requirePublishedCollection(
			t,
			r,
			publicationTestResult(
				state,
				offset,
				CollectionTimeout,
			),
		)
	}

	history, err := r.CollectionHistory(
		context.Background(),
		state.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history) != MaxCollectionHistory ||
		history[0].Sequence != latest ||
		history[len(history)-1].Sequence != pinned {
		t.Fatal("history query lost pinned collection result")
	}

	observation := requireConnectorObservation(
		t,
		r,
		state.Connector.ID,
	)

	if observation.Snapshot == nil ||
		observation.Snapshot.Collection.Sequence != pinned ||
		observation.Freshness != SnapshotFreshnessStale {
		t.Fatal("extended outage lost retained observation")
	}
}
func TestConnectorRepositoryObservationMissingConnector(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	id := "00000000-0000-4000-8000-000000000001"

	_, err := r.Observation(context.Background(), id)

	if !errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("missing connector returned observation")
	}

	history, err := r.CollectionHistory(
		context.Background(),
		id,
	)

	if history != nil ||
		!errors.Is(err, ErrConnectorNotFound) {
		t.Fatal("missing connector returned history")
	}
}

func TestConnectorRepositoryObservationCanceled(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := createTestRepositoryConnector(t, r)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	_, err := r.Observation(
		ctx,
		state.Connector.ID,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled observation query succeeded")
	}

	history, err := r.CollectionHistory(
		ctx,
		state.Connector.ID,
	)

	if history != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled history query succeeded")
	}
}
