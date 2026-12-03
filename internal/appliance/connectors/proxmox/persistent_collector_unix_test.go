//go:build linux || darwin

package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func newPersistentTestCollector(
	t *testing.T,
	db *sql.DB,
) *Collector {
	t.Helper()

	collector := NewPersistentCollector(
		outbound.DestinationPolicy{},
		connectors.NewCredentialKeyRepository(db),
	)

	// Controlled authorization avoids dependence
	// on the host's network interfaces.
	collector.authorize = func(netip.Addr) error {
		return nil
	}

	return collector
}

func requirePersistentCollectorResult(
	t *testing.T,
	collector *Collector,
	state connectors.ConnectorCredentialState,
	record *connectors.ProtectedCredentialRecord,
	expected connectors.CollectionClassification,
) connectors.CollectionResult {
	t.Helper()

	result, err := collector.Collect(
		context.Background(),
		state,
		record,
	)
	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != expected {
		t.Fatalf(
			"expected classification %s, got %s",
			expected,
			result.Classification,
		)
	}

	if err := result.ValidateForConnector(
		state.Connector,
	); err != nil {
		t.Fatal(err)
	}

	if expected != connectors.CollectionSuccess &&
		result.Resources != nil {
		t.Fatal("failed collection returned resources")
	}

	return result
}
func TestPersistentCollectorKeyLifecycle(t *testing.T) {
	ctx := context.Background()

	repository, db, dir := openIntegrationRepository(t)

	current := createIntegrationConnector(
		t,
		repository,
	)

	state, record, err := repository.CollectionInput(
		ctx,
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	collector := newPersistentTestCollector(t, db)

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
				t.Fatal("unexpected collection endpoint")
			}

			expected := "PVEAPIToken=" +
				testTokenID + "=" + testTokenSecret

			if authorization != expected {
				t.Fatal("incorrect persistent credential")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(testClusterResourcesJSON),
			}, nil
		},
	)

	first := requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		connectors.CollectionSuccess,
	)

	if calls != 1 || len(first.Resources) != 4 {
		t.Fatal("initial persistent collection failed")
	}

	keyPath := filepath.Join(
		dir,
		"connector-secrets",
		"credential.key",
	)

	heldPath := keyPath + ".held"

	// Temporarily remove the isolated test key.
	if err := os.Rename(keyPath, heldPath); err != nil {
		t.Fatal(err)
	}

	requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		"credential_unavailable",
	)

	if calls != 1 {
		t.Fatal("missing key permitted external collection")
	}

	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatal("collection regenerated missing key")
	}

	// Restore the original key.
	if err := os.Rename(heldPath, keyPath); err != nil {
		t.Fatal(err)
	}

	recovered := requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		connectors.CollectionSuccess,
	)

	if calls != 2 {
		t.Fatal("persistent key recovery was not observed")
	}

	requireIntegrationResources(
		t,
		first.Resources,
		recovered.Resources,
	)

	if collector.protector != nil {
		t.Fatal("persistent collector retained loaded protector")
	}

	requirePersistentCollectorReservations(t, db, 1)
}

func requirePersistentCollectorReservations(
	t *testing.T,
	db *sql.DB,
	expected int64,
) {
	t.Helper()

	var reservations int64

	err := db.QueryRow(`
		SELECT encryption_reservations
		FROM connector_key_metadata
		WHERE id = 1
	`).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if reservations != expected {
		t.Fatalf(
			"expected %d encryption reservations, got %d",
			expected,
			reservations,
		)
	}
}
func TestPersistentCollectorRejectsInvalidKey(t *testing.T) {
	ctx := context.Background()

	repository, db, dir := openIntegrationRepository(t)

	current := createIntegrationConnector(
		t,
		repository,
	)

	state, record, err := repository.CollectionInput(
		ctx,
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	collector := newPersistentTestCollector(t, db)

	calls := 0

	setCollectionTransport(
		collector,
		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			calls++

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(testClusterResourcesJSON),
			}, nil
		},
	)

	keyPath := filepath.Join(
		dir,
		"connector-secrets",
		"credential.key",
	)

	original, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(original)

	if len(original) != 32 {
		t.Fatal("incorrect test key length")
	}

	mismatched := append([]byte(nil), original...)
	defer clear(mismatched)

	mismatched[0] ^= 0x01

	if err := os.WriteFile(
		keyPath,
		mismatched,
		0600,
	); err != nil {
		t.Fatal(err)
	}

	requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		"credential_unavailable",
	)

	if calls != 0 {
		t.Fatal("mismatched key permitted external collection")
	}

	if err := os.WriteFile(
		keyPath,
		original,
		0600,
	); err != nil {
		t.Fatal(err)
	}

	// Deliberately weaken the temporary test
	// key's filesystem permissions.
	if err := os.Chmod(keyPath, 0644); err != nil {
		t.Fatal(err)
	}

	requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		"credential_unavailable",
	)

	if calls != 0 {
		t.Fatal("unsafe key permitted external collection")
	}

	if err := os.Chmod(keyPath, 0600); err != nil {
		t.Fatal(err)
	}

	requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		connectors.CollectionSuccess,
	)

	if calls != 1 {
		t.Fatal("restored key did not permit collection")
	}

	requirePersistentCollectorReservations(t, db, 1)
}
func TestPersistentCollectorPolicyBeforeKeyLoading(
	t *testing.T,
) {
	repository, db, _ := openIntegrationRepository(t)

	current := createIntegrationConnector(
		t,
		repository,
	)

	state, record, err := repository.CollectionInput(
		context.Background(),
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Use the actual default-deny destination
	// policy rather than overriding authorization.
	collector := NewPersistentCollector(
		outbound.DestinationPolicy{},
		connectors.NewCredentialKeyRepository(db),
	)

	keyLoads := 0
	requests := 0

	collector.loadProtector = func(
		context.Context,
	) (*connectors.CredentialProtector, error) {
		keyLoads++

		return nil,
			connectors.ErrCredentialCipherUnavailable
	}

	setCollectionTransport(
		collector,
		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			requests++

			return connectors.HTTPSResponse{}, nil
		},
	)

	requirePersistentCollectorResult(
		t,
		collector,
		state,
		record,
		"policy_denied",
	)

	if keyLoads != 0 {
		t.Fatal("denied destination initiated credential key loading")
	}

	if requests != 0 {
		t.Fatal("denied destination initiated external request")
	}

	requirePersistentCollectorReservations(t, db, 1)
}
func TestPersistentCollectorDoesNotInitializeKey(
	t *testing.T,
) {
	ctx := context.Background()

	dir := filepath.Join(t.TempDir(), "data")

	db, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	collector := NewPersistentCollector(
		outbound.DestinationPolicy{},
		connectors.NewCredentialKeyRepository(db),
	)

	if collector == nil ||
		collector.protector != nil ||
		collector.loadProtector == nil {
		t.Fatal("incorrect persistent collector construction")
	}

	keyDir := filepath.Join(
		dir,
		"connector-secrets",
	)

	if _, err := os.Stat(keyDir); !os.IsNotExist(err) {
		t.Fatal("collector construction created key storage")
	}

	protector, err := collector.protectorForCollection(ctx)

	if protector != nil ||
		!errors.Is(
			err,
			connectors.ErrCredentialCipherUnavailable,
		) {
		t.Fatal("uninitialized credential key was accepted")
	}

	if _, err := os.Stat(keyDir); !os.IsNotExist(err) {
		t.Fatal("credential loading initialized key storage")
	}

	var started int64

	err = db.QueryRow(`
		SELECT started
		FROM connector_key_initialization
		WHERE id = 1
	`).Scan(&started)

	if err != nil {
		t.Fatal(err)
	}

	var metadata int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM connector_key_metadata
	`).Scan(&metadata)

	if err != nil {
		t.Fatal(err)
	}

	if started != 0 || metadata != 0 {
		t.Fatal("collector modified persistent key initialization state")
	}
}
func TestPersistentCollectorCanceledKeyLoading(t *testing.T) {
	repository, db, _ := openIntegrationRepository(t)

	current := createIntegrationConnector(
		t,
		repository,
	)

	state, record, err := repository.CollectionInput(
		context.Background(),
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	collector := newPersistentTestCollector(t, db)

	loads := 0
	requests := 0

	collector.loadProtector = func(
		context.Context,
	) (*connectors.CredentialProtector, error) {
		loads++

		cancel()

		return nil,
			connectors.ErrCredentialCipherUnavailable
	}

	setCollectionTransport(
		collector,
		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			requests++

			return connectors.HTTPSResponse{}, nil
		},
	)

	_, err = collector.Collect(
		ctx,
		state,
		record,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("key loading failure took precedence over cancellation")
	}

	if loads != 1 {
		t.Fatal("unexpected credential key loading count")
	}

	if requests != 0 {
		t.Fatal("canceled key loading initiated external request")
	}

	requirePersistentCollectorReservations(t, db, 1)
}
func TestPersistentCollectorUnavailableProtector(t *testing.T) {
	ctx := context.Background()

	synthetic := errors.New(
		"synthetic sensitive key loading error",
	)

	tests := []struct {
		name      string
		collector *Collector
	}{
		{
			name: "nil key repository",
			collector: NewPersistentCollector(
				outbound.DestinationPolicy{},
				nil,
			),
		},
		{
			name: "nil fixed protector",
			collector: NewCollector(
				outbound.DestinationPolicy{},
				nil,
			),
		},
		{
			name: "nil loaded protector",
			collector: &Collector{
				loadProtector: func(
					context.Context,
				) (*connectors.CredentialProtector, error) {
					return nil, nil
				},
			},
		},
		{
			name: "unexpected loader error",
			collector: &Collector{
				loadProtector: func(
					context.Context,
				) (*connectors.CredentialProtector, error) {
					return nil, synthetic
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			protector, err :=
				tt.collector.protectorForCollection(ctx)

			if protector != nil ||
				err != connectors.ErrCredentialCipherUnavailable {
				t.Fatal("unavailable protector was not rejected")
			}

			if errors.Is(err, synthetic) {
				t.Fatal("internal key loading error was exposed")
			}
		})
	}
}
