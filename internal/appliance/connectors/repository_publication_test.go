package connectors

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func publicationTestValue[T any](value T) *T {
	return &value
}

func publicationTestState(
	t *testing.T,
	r *Repository,
) ConnectorCredentialState {
	t.Helper()

	current := seedRepositoryProvisionedConnector(t, r)

	enabled, err := r.MutateConfig(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	return enabled
}

func publicationTestResult(
	state ConnectorCredentialState,
	offset int,
	classification CollectionClassification,
) CollectionResult {
	started := state.Connector.UpdatedAt.Add(
		time.Duration(offset) * time.Second,
	)

	result := CollectionResult{
		ConnectorID: state.Connector.ID,
		Revision:    state.Connector.Revision,

		StartedAt:   started,
		CompletedAt: started.Add(125 * time.Millisecond),
		Duration:    125 * time.Millisecond,

		Classification: classification,
	}

	if classification == CollectionSuccess {
		result.Resources = []Resource{
			{
				Kind:       ResourceNode,
				ExternalID: "pve01",
				Name:       "pve01",
				State:      ResourceStateOnline,

				Measurements: ResourceMeasurements{
					CPUUtilization: publicationTestValue(0.25),
					CPUCount:       publicationTestValue(int64(8)),

					MemoryUsedBytes: publicationTestValue(
						int64(4294967296),
					),

					MemoryTotalBytes: publicationTestValue(
						int64(17179869184),
					),
				},
			},
		}
	}

	return result
}

func requirePublishedCollection(
	t *testing.T,
	r *Repository,
	result CollectionResult,
) int64 {
	t.Helper()

	sequence, err := r.PublishCollection(
		context.Background(),
		result,
	)

	if err != nil {
		t.Fatal(err)
	}

	if sequence < 1 {
		t.Fatal("invalid publication sequence")
	}

	return sequence
}

func requirePublishedSnapshot(
	t *testing.T,
	r *Repository,
	id string,
	expectedSequence int64,
	expectedCount int,
) {
	t.Helper()

	var sequence int64

	err := r.db.QueryRow(`
		SELECT collection_sequence
		FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		id,
	).Scan(&sequence)

	if err != nil {
		t.Fatal(err)
	}

	if sequence != expectedSequence {
		t.Fatal("incorrect retained snapshot sequence")
	}

	var count int

	err = r.db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_resources
		WHERE connector_id = ?
	`,
		id,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expectedCount {
		t.Fatalf(
			"expected %d resources, got %d",
			expectedCount,
			count,
		)
	}
}

func requirePublicationHistoryCount(
	t *testing.T,
	r *Repository,
	id string,
	expected int,
) {
	t.Helper()

	var count int

	err := r.db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_collection_results
		WHERE connector_id = ?
	`,
		id,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d history records, got %d",
			expected,
			count,
		)
	}
}
func TestConnectorRepositoryPublishCollectionSuccess(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	sequence := requirePublishedCollection(t, r, result)

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		sequence, 1,
	)

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 1,
	)

	var classification string
	var revision int64
	var duration int64
	var resourceCount sql.NullInt64

	err := r.db.QueryRow(`
		SELECT
			classification,
			revision,
			duration_ms,
			resource_count
		FROM connector_collection_results
		WHERE sequence = ?
	`,
		sequence,
	).Scan(
		&classification,
		&revision,
		&duration,
		&resourceCount,
	)

	if err != nil {
		t.Fatal(err)
	}

	if classification != string(CollectionSuccess) ||
		revision != state.Connector.Revision ||
		duration != 125 ||
		!resourceCount.Valid ||
		resourceCount.Int64 != 1 {
		t.Fatal("incorrect persisted collection result")
	}
}

func TestConnectorRepositoryPublishCollectionFailureRetention(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	success := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	failure := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 2, CollectionTimeout),
	)

	if failure <= success {
		t.Fatal("publication sequence did not advance")
	}

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		success, 1,
	)

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 2,
	)

	var resourceCount sql.NullInt64

	err := r.db.QueryRow(`
		SELECT resource_count
		FROM connector_collection_results
		WHERE sequence = ?
	`,
		failure,
	).Scan(&resourceCount)

	if err != nil {
		t.Fatal(err)
	}

	if resourceCount.Valid {
		t.Fatal("failed observation has a resource count")
	}
}

func TestConnectorRepositoryPublishCollectionReplacement(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	first := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	result := publicationTestResult(
		state,
		2,
		CollectionSuccess,
	)

	result.Resources[0].ExternalID = "pve02"
	result.Resources[0].Name = "pve02"

	second := requirePublishedCollection(t, r, result)

	if second <= first {
		t.Fatal("publication sequence did not advance")
	}

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		second, 1,
	)

	var externalID string

	err := r.db.QueryRow(`
		SELECT external_id
		FROM connector_resources
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	).Scan(&externalID)

	if err != nil {
		t.Fatal(err)
	}

	if externalID != "pve02" {
		t.Fatal("previous resource survived replacement")
	}
}

func TestConnectorRepositoryPublishCollectionEmptySnapshot(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	empty := publicationTestResult(
		state,
		2,
		CollectionSuccess,
	)

	empty.Resources = []Resource{}

	sequence := requirePublishedCollection(t, r, empty)

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		sequence, 0,
	)

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 2,
	)
}
func TestConnectorRepositoryPublishCollectionObsoleteRevision(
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

	cfg := state.Connector.Config
	cfg.Name = "Updated configuration"

	_, err := r.MutateConfig(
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

	sequence, err := r.PublishCollection(ctx, result)

	if sequence != 0 ||
		!errors.Is(err, ErrCollectionPublicationObsolete) {
		t.Fatal("obsolete collection revision was published")
	}

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 0,
	)
}

func TestConnectorRepositoryPublishCollectionDisabled(
	t *testing.T,
) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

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

	result := publicationTestResult(
		disabled,
		1,
		CollectionSuccess,
	)

	sequence, err := r.PublishCollection(ctx, result)

	if sequence != 0 ||
		!errors.Is(err, ErrCollectionPublicationObsolete) {
		t.Fatal("disabled connector published resources")
	}
}

func TestConnectorRepositoryPublishCollectionDeleted(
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

	if err := r.Delete(
		ctx,
		state.Connector.ID,
		state.Connector.Revision,
	); err != nil {
		t.Fatal(err)
	}

	sequence, err := r.PublishCollection(ctx, result)

	if sequence != 0 ||
		!errors.Is(err, ErrCollectionPublicationObsolete) {
		t.Fatal("deleted connector published resources")
	}
}

func TestConnectorRepositoryPublishCollectionOrdering(
	t *testing.T,
) {
	ctx := context.Background()
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	current := publicationTestResult(
		state,
		3,
		CollectionSuccess,
	)

	sequence := requirePublishedCollection(t, r, current)

	for _, offset := range []int{1, 2, 3} {
		obsolete := publicationTestResult(
			state,
			offset,
			CollectionSuccess,
		)

		inserted, err := r.PublishCollection(
			ctx,
			obsolete,
		)

		if inserted != 0 ||
			!errors.Is(err, ErrCollectionPublicationObsolete) {
			t.Fatal("duplicate or older observation published")
		}
	}

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		sequence, 1,
	)

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 1,
	)
}

func TestConnectorRepositoryPublishCollectionInvalidResult(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	// A duplicate normalized resource invalidates
	// the complete collection.
	result.Resources = append(
		result.Resources,
		result.Resources[0],
	)

	sequence, err := r.PublishCollection(
		context.Background(),
		result,
	)

	if sequence != 0 || err == nil {
		t.Fatal("invalid collection result was published")
	}

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 0,
	)
}
func TestConnectorRepositoryPublishCollectionRollback(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	first := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	// Inject a failure after the previous snapshot
	// has been removed and replacement has begun.
	_, err := r.db.Exec(`
		CREATE TRIGGER test_reject_resource_insertion
		BEFORE INSERT ON connector_resources
		WHEN NEW.external_id = 'pve02'
		BEGIN
			SELECT RAISE(ABORT, 'synthetic failure');
		END
	`)

	if err != nil {
		t.Fatal(err)
	}

	replacement := publicationTestResult(
		state,
		2,
		CollectionSuccess,
	)

	replacement.Resources = append(
		replacement.Resources,
		Resource{
			Kind:       ResourceNode,
			ExternalID: "pve02",
			Name:       "pve02",
			State:      ResourceStateOnline,
		},
	)

	sequence, err := r.PublishCollection(
		context.Background(),
		replacement,
	)

	if sequence != 0 ||
		!errors.Is(err, ErrConnectorRepositoryFailure) {
		t.Fatal("injected publication failure was not rejected")
	}

	requirePublishedSnapshot(
		t, r, state.Connector.ID,
		first, 1,
	)

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 1,
	)
}

func TestConnectorRepositoryPublishCollectionMeasurements(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	result := publicationTestResult(
		state,
		1,
		CollectionSuccess,
	)

	const exactBytes int64 = 9007199254740993

	result.Resources = []Resource{
		{
			Kind:       ResourceVirtualMachine,
			ExternalID: "100",
			Name:       "web-server",
			State:      ResourceStateStopped,
			NodeID:     "pve01",

			Measurements: ResourceMeasurements{
				CPUUtilization: publicationTestValue(0.0),

				MemoryTotalBytes: publicationTestValue(
					exactBytes,
				),

				UptimeSeconds: publicationTestValue(int64(0)),
			},
		},
	}

	requirePublishedCollection(t, r, result)

	var cpu sql.NullFloat64
	var cpuCount sql.NullInt64
	var memoryUsed sql.NullInt64
	var memoryTotal sql.NullInt64
	var diskUsed sql.NullInt64
	var uptime sql.NullInt64

	err := r.db.QueryRow(`
		SELECT
			cpu_utilization,
			cpu_count,
			memory_used_bytes,
			memory_total_bytes,
			disk_used_bytes,
			uptime_seconds
		FROM connector_resources
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	).Scan(
		&cpu,
		&cpuCount,
		&memoryUsed,
		&memoryTotal,
		&diskUsed,
		&uptime,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !cpu.Valid || cpu.Float64 != 0 {
		t.Fatal("explicit zero CPU measurement was lost")
	}

	if cpuCount.Valid || memoryUsed.Valid || diskUsed.Valid {
		t.Fatal("missing measurements became explicit values")
	}

	if !memoryTotal.Valid || memoryTotal.Int64 != exactBytes {
		t.Fatal("integer measurement precision was lost")
	}

	if !uptime.Valid || uptime.Int64 != 0 {
		t.Fatal("explicit zero uptime was lost")
	}
}
func TestConnectorRepositoryPublishCollectionRetention(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	id := state.Connector.ID

	pinned := requirePublishedCollection(
		t,
		r,
		publicationTestResult(state, 1, CollectionSuccess),
	)

	var firstFailure int64
	var latestFailure int64

	for offset := 2; offset <= MaxCollectionHistory+5; offset++ {
		sequence := requirePublishedCollection(
			t,
			r,
			publicationTestResult(
				state,
				offset,
				CollectionTimeout,
			),
		)

		if offset == 2 {
			firstFailure = sequence
		}

		latestFailure = sequence
	}

	requirePublicationHistoryCount(
		t, r, id, MaxCollectionHistory,
	)

	requirePublishedSnapshot(
		t, r, id, pinned, 1,
	)

	var count int

	err := r.db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_collection_results
		WHERE sequence = ?
	`,
		firstFailure,
	).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("old unpinned failure was not pruned")
	}

	var newest int64

	err = r.db.QueryRow(`
		SELECT MAX(sequence)
		FROM connector_collection_results
		WHERE connector_id = ?
	`,
		id,
	).Scan(&newest)

	if err != nil || newest != latestFailure {
		t.Fatal("newest failure was not retained")
	}

	// A new success releases the previous
	// successful history record from retention.
	recovered := requirePublishedCollection(
		t,
		r,
		publicationTestResult(
			state,
			MaxCollectionHistory+6,
			CollectionSuccess,
		),
	)

	requirePublishedSnapshot(
		t, r, id, recovered, 1,
	)

	requirePublicationHistoryCount(
		t, r, id, MaxCollectionHistory,
	)

	err = r.db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_collection_results
		WHERE sequence = ?
	`,
		pinned,
	).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("previously pinned history was not released")
	}
}

func TestConnectorRepositoryPublishCollectionRetentionWithoutSuccess(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	for offset := 1; offset <= MaxCollectionHistory+2; offset++ {
		requirePublishedCollection(
			t,
			r,
			publicationTestResult(
				state,
				offset,
				CollectionAuthenticationFailed,
			),
		)
	}

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, MaxCollectionHistory,
	)

	var count int

	err := r.db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_resource_snapshots
		WHERE connector_id = ?
	`,
		state.Connector.ID,
	).Scan(&count)

	if err != nil || count != 0 {
		t.Fatal("failed observations fabricated a snapshot")
	}
}
func TestConnectorRepositoryPublishCollectionCanceled(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	state := publicationTestState(t, r)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	sequence, err := r.PublishCollection(
		ctx,
		publicationTestResult(
			state,
			1,
			CollectionSuccess,
		),
	)

	if sequence != 0 ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled collection was published")
	}

	requirePublicationHistoryCount(
		t, r, state.Connector.ID, 0,
	)
}
