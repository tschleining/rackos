//go:build linux || darwin

package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/database"
)

func openIntegrationRepository(
	t *testing.T,
) (*connectors.Repository, *sql.DB, string) {
	t.Helper()

	// Create a dedicated appliance data directory
	// with the required credential storage permissions.
	dir := filepath.Join(t.TempDir(), "data")

	db, err := database.Open(
		context.Background(),
		dir,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	keys := connectors.NewCredentialKeyRepository(db)

	if err := keys.Initialize(
		context.Background(),
	); err != nil {
		t.Fatal(err)
	}

	return connectors.NewRepository(db), db, dir
}

func provisionIntegrationCredentials(
	t *testing.T,
	repository *connectors.Repository,
	current connectors.ConnectorCredentialState,
	secret string,
) connectors.ConnectorCredentialState {
	t.Helper()

	credential, err := NewCredential(
		testTokenID,
		secret,
	)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := EncodeCredential(credential)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(encoded)

	cfg := current.Connector.Config
	cfg.Enabled = false

	next, err := repository.ReplaceCredentials(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		cfg,
		connectors.CertificateTrustConfig{
			Mode: connectors.TrustModeSystem,
		},
		encoded,
	)
	if err != nil {
		t.Fatal(err)
	}

	return next
}

func enableIntegrationConnector(
	t *testing.T,
	repository *connectors.Repository,
	current connectors.ConnectorCredentialState,
) connectors.ConnectorCredentialState {
	t.Helper()

	next, err := repository.MutateConfig(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		connectors.ConnectorMutation{
			Type: connectors.MutationEnable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	return next
}

func createIntegrationConnector(
	t *testing.T,
	repository *connectors.Repository,
) connectors.ConnectorCredentialState {
	t.Helper()

	cfg := testProxmoxClientConfig()
	cfg.Enabled = false

	current, err := repository.Create(
		context.Background(),
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	current = provisionIntegrationCredentials(
		t,
		repository,
		current,
		testTokenSecret,
	)

	return enableIntegrationConnector(
		t,
		repository,
		current,
	)
}
func executeIntegrationCollection(
	t *testing.T,
	repository *connectors.Repository,
	db *sql.DB,
	id string,
	secret string,
	status int,
	body string,
) connectors.CollectionResult {
	t.Helper()

	ctx := context.Background()

	state, record, err := repository.CollectionInput(
		ctx,
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	keys := connectors.NewCredentialKeyRepository(db)

	protector, err := keys.LoadProtector(ctx)
	if err != nil {
		t.Fatal(err)
	}

	collector := testCollector(t, protector)

	calls := 0

	setCollectionTransport(
		collector,
		func(
			_ context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			calls++

			if path != clusterResourcesPath {
				t.Fatal("unexpected integration collection endpoint")
			}

			expected := "PVEAPIToken=" +
				testTokenID + "=" + secret

			if authorization != expected {
				t.Fatal("incorrect integration collection credential")
			}

			return connectors.HTTPSResponse{
				StatusCode: status,
				Body:       []byte(body),
			}, nil
		},
	)

	result, err := collector.Collect(
		ctx,
		state,
		record,
	)
	if err != nil {
		t.Fatal(err)
	}

	if calls != 1 {
		t.Fatal("unexpected integration API request count")
	}

	if err := result.ValidateForConnector(
		state.Connector,
	); err != nil {
		t.Fatal(err)
	}

	return result
}

func publishIntegrationCollection(
	t *testing.T,
	repository *connectors.Repository,
	result connectors.CollectionResult,
) int64 {
	t.Helper()

	sequence, err := repository.PublishCollection(
		context.Background(),
		result,
	)
	if err != nil {
		t.Fatal(err)
	}

	if sequence < 1 {
		t.Fatal("invalid integration publication sequence")
	}

	return sequence
}

func requireIntegrationObservation(
	t *testing.T,
	repository *connectors.Repository,
	id string,
) connectors.ConnectorObservation {
	t.Helper()

	observation, err := repository.Observation(
		context.Background(),
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	return observation
}

// The repository rejects identical collection start
// timestamps within a configuration revision.
//
// Integration tests execute collections immediately
// rather than waiting for the configured interval.
func advanceIntegrationCollectionClock(
	t *testing.T,
	previous time.Time,
) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)

	for !time.Now().UTC().Truncate(
		time.Millisecond,
	).After(previous) {
		if time.Now().After(deadline) {
			t.Fatal("collection clock did not advance")
		}

		time.Sleep(time.Millisecond)
	}
}

func requireIntegrationResources(
	t *testing.T,
	expected []connectors.Resource,
	actual []connectors.Resource,
) {
	t.Helper()

	if actual == nil ||
		len(actual) != len(expected) {
		t.Fatal("incorrect persisted resource count")
	}

	// Persistent resources are returned in
	// deterministic kind and identity order,
	// not necessarily original API response order.
	byKey := make(
		map[connectors.ResourceKey]connectors.Resource,
		len(expected),
	)

	for _, resource := range expected {
		byKey[resource.Key()] = resource
	}

	for _, resource := range actual {
		want, exists := byKey[resource.Key()]

		if !exists ||
			!reflect.DeepEqual(want, resource) {
			t.Fatal("persisted resource differs from collected resource")
		}

		delete(byKey, resource.Key())
	}

	if len(byKey) != 0 {
		t.Fatal("persisted snapshot lost collected resources")
	}
}
func TestProxmoxPersistenceIntegrationRestart(t *testing.T) {
	ctx := context.Background()

	repository, db, dir := openIntegrationRepository(t)

	state := createIntegrationConnector(
		t,
		repository,
	)

	id := state.Connector.ID

	if state.Connector.Revision != 3 ||
		state.Generation != 1 ||
		!state.Provisioned ||
		!state.Connector.Config.Enabled {
		t.Fatal("incorrect provisioned connector state")
	}

	result := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if result.Classification != connectors.CollectionSuccess ||
		len(result.Resources) != 4 {
		t.Fatal("initial integration collection failed")
	}

	sequence := publishIntegrationCollection(
		t,
		repository,
		result,
	)

	before := requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if before.Availability != "available" ||
		before.Freshness != connectors.SnapshotFreshnessFresh ||
		before.Snapshot == nil ||
		before.Latest == nil ||
		before.Latest.Sequence != sequence {
		t.Fatal("incorrect initial persistent observation")
	}

	requireIntegrationResources(
		t,
		result.Resources,
		before.Snapshot.Resources,
	)

	// Close the database to simulate an appliance
	// process restart.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.OpenExisting(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	repository = connectors.NewRepository(reopened)

	after := requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if !reflect.DeepEqual(before.State, after.State) {
		t.Fatal("connector configuration changed after restart")
	}

	if !reflect.DeepEqual(before.Latest, after.Latest) ||
		!reflect.DeepEqual(before.Snapshot, after.Snapshot) {
		t.Fatal("persistent observation changed after restart")
	}

	// Execute another collection using credentials
	// loaded from persistent storage after restart.
	advanceIntegrationCollectionClock(
		t,
		result.StartedAt,
	)

	restarted := executeIntegrationCollection(
		t,
		repository,
		reopened,
		id,
		testTokenSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if restarted.Classification != connectors.CollectionSuccess {
		t.Fatal("restarted appliance could not collect")
	}

	second := publishIntegrationCollection(
		t,
		repository,
		restarted,
	)

	if second <= sequence {
		t.Fatal("publication sequence did not survive restart")
	}

	history, err := repository.CollectionHistory(
		ctx,
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 2 ||
		history[0].Sequence != second ||
		history[1].Sequence != sequence {
		t.Fatal("persistent collection history was lost")
	}

	// Collection and credential decryption must
	// not consume new encryption reservations.
	var reservations int64

	err = reopened.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if reservations != 1 {
		t.Fatal("collection changed encryption usage accounting")
	}
}
func TestProxmoxPersistenceIntegrationRecovery(t *testing.T) {
	repository, db, _ := openIntegrationRepository(t)

	state := createIntegrationConnector(
		t,
		repository,
	)

	id := state.Connector.ID

	success := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if success.Classification != connectors.CollectionSuccess {
		t.Fatal("initial collection failed")
	}

	first := publishIntegrationCollection(
		t,
		repository,
		success,
	)

	advanceIntegrationCollectionClock(
		t,
		success.StartedAt,
	)

	// Simulate an unavailable external API.
	failure := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusServiceUnavailable,
		"",
	)

	if failure.Classification !=
		connectors.CollectionHTTPStatusFailure ||
		failure.Resources != nil {
		t.Fatal("incorrect external failure classification")
	}

	second := publishIntegrationCollection(
		t,
		repository,
		failure,
	)

	outage := requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if outage.Availability != "unavailable" ||
		outage.Freshness != connectors.SnapshotFreshnessStale ||
		outage.Latest == nil ||
		outage.Snapshot == nil {
		t.Fatal("incorrect retained outage observation")
	}

	if outage.Latest.Sequence != second ||
		outage.Snapshot.Collection.Sequence != first {
		t.Fatal("failed collection replaced successful snapshot")
	}

	requireIntegrationResources(
		t,
		success.Resources,
		outage.Snapshot.Resources,
	)

	advanceIntegrationCollectionClock(
		t,
		failure.StartedAt,
	)

	// Simulate successful connectivity with no
	// resources visible to the current API token.
	recovered := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusOK,
		`{"data":[]}`,
	)

	if recovered.Classification != connectors.CollectionSuccess ||
		recovered.Resources == nil ||
		len(recovered.Resources) != 0 {
		t.Fatal("empty successful collection was lost")
	}

	third := publishIntegrationCollection(
		t,
		repository,
		recovered,
	)

	observation := requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if observation.Availability != "available" ||
		observation.Freshness != connectors.SnapshotFreshnessFresh ||
		observation.Snapshot == nil ||
		observation.Latest == nil {
		t.Fatal("successful collection did not restore availability")
	}

	if observation.Snapshot.Collection.Sequence != third ||
		observation.Latest.Sequence != third {
		t.Fatal("recovered collection was not retained")
	}

	if observation.Snapshot.Resources == nil ||
		len(observation.Snapshot.Resources) != 0 {
		t.Fatal("empty successful snapshot retained old resources")
	}
}
func TestProxmoxPersistenceIntegrationCredentialReplacement(
	t *testing.T,
) {
	ctx := context.Background()

	repository, db, _ := openIntegrationRepository(t)

	state := createIntegrationConnector(
		t,
		repository,
	)

	id := state.Connector.ID

	initial := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if initial.Classification != connectors.CollectionSuccess {
		t.Fatal("initial collection failed")
	}

	publishIntegrationCollection(
		t,
		repository,
		initial,
	)

	advanceIntegrationCollectionClock(
		t,
		initial.StartedAt,
	)

	// Execute a second collection but delay its
	// publication until after credential replacement.
	obsolete := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		testTokenSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if obsolete.Classification != connectors.CollectionSuccess {
		t.Fatal("obsolete collection fixture failed")
	}

	const replacementSecret = "11234567-89ab-4def-8123-456789abcdef"

	replaced := provisionIntegrationCredentials(
		t,
		repository,
		state,
		replacementSecret,
	)

	if replaced.Generation != state.Generation+1 ||
		replaced.Connector.Revision != state.Connector.Revision+1 ||
		replaced.Connector.Config.Enabled ||
		!replaced.Provisioned {
		t.Fatal("incorrect credential replacement state")
	}

	observation := requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if observation.Snapshot != nil ||
		observation.Latest == nil ||
		observation.Freshness != connectors.SnapshotFreshnessNone ||
		observation.Availability != "disabled" {
		t.Fatal("credential replacement retained unauthorized snapshot")
	}

	enabled := enableIntegrationConnector(
		t,
		repository,
		replaced,
	)

	// Attempt to publish a collection executed
	// with the previous credential generation.
	sequence, err := repository.PublishCollection(
		ctx,
		obsolete,
	)

	if sequence != 0 ||
		!errors.Is(
			err,
			connectors.ErrCollectionPublicationObsolete,
		) {
		t.Fatal("obsolete collection restored previous resources")
	}

	observation = requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if observation.Snapshot != nil ||
		observation.Availability != "unknown" {
		t.Fatal("obsolete publication changed current observation")
	}

	// Collect using the replacement API token.
	current := executeIntegrationCollection(
		t,
		repository,
		db,
		id,
		replacementSecret,
		http.StatusOK,
		testClusterResourcesJSON,
	)

	if current.Classification != connectors.CollectionSuccess ||
		current.Revision != enabled.Connector.Revision {
		t.Fatal("replacement credential collection failed")
	}

	published := publishIntegrationCollection(
		t,
		repository,
		current,
	)

	observation = requireIntegrationObservation(
		t,
		repository,
		id,
	)

	if observation.Availability != "available" ||
		observation.Freshness != connectors.SnapshotFreshnessFresh ||
		observation.Snapshot == nil ||
		observation.Snapshot.Collection.Sequence != published {
		t.Fatal("replacement credentials did not restore observations")
	}

	requireIntegrationResources(
		t,
		current.Resources,
		observation.Snapshot.Resources,
	)

	history, err := repository.CollectionHistory(
		ctx,
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 2 {
		t.Fatal("obsolete collection created persistent history")
	}

	var reservations int64

	err = db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if reservations != 2 {
		t.Fatal("incorrect credential replacement encryption accounting")
	}
}
