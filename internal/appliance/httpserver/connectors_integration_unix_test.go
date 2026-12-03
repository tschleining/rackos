//go:build linux || darwin

package httpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type persistentConnectorHTTPFixture struct {
	db         *sql.DB
	repository *connectors.Repository
	sessions   *session.Repository

	account admin.Administrator
	issued  session.IssuedSession

	server *httptest.Server
	client *http.Client
}

func newPersistentConnectorHTTPFixture(
	t *testing.T,
) *persistentConnectorHTTPFixture {
	t.Helper()

	ctx := context.Background()

	dataDir := t.TempDir()

	// Credential key storage requires a private
	// appliance data directory.
	if err := os.Chmod(dataDir, 0700); err != nil {
		t.Fatal(err)
	}

	db, err := database.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	administrators := admin.NewRepository(db)
	sessions := session.NewRepository(db)

	account, err := administrators.CreateInitial(
		ctx,
		"admin",
		admin.PasswordDigest{
			Scheme: admin.PasswordScheme,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	issued, err := sessions.Issue(ctx, account)
	if err != nil {
		t.Fatal(err)
	}

	// Explicitly initialize the isolated test key.
	// Production startup must not implicitly
	// initialize credential encryption keys.
	keys := connectors.NewCredentialKeyRepository(db)

	if err := keys.Initialize(ctx); err != nil {
		t.Fatal(err)
	}

	repository := connectors.NewRepository(db)

	administrative :=
		connectors.NewAdministrativeRepository(
			repository,
			sessions,
		)

	management, err :=
		NewAuthenticatedManagementServerWithConnectors(
			"127.0.0.1:0",
			"0.1.0-test",
			db.PingContext,
			testManagementDeviceReader(),
			nil,
			nil,
			administrators,
			sessions,
			nil,
			nil,
			repository,
			administrative,
		)
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewUnstartedServer(
		management.Handler,
	)

	server.TLS = &tls.Config{
		MinVersion: tls.VersionTLS13,
	}

	server.StartTLS()

	t.Cleanup(server.Close)

	client := server.Client()

	client.Timeout = 10 * time.Second

	client.CheckRedirect = func(
		req *http.Request,
		via []*http.Request,
	) error {
		return http.ErrUseLastResponse
	}

	return &persistentConnectorHTTPFixture{
		db:         db,
		repository: repository,
		sessions:   sessions,

		account: account,
		issued:  issued,

		server: server,
		client: client,
	}
}
func (f *persistentConnectorHTTPFixture) request(
	t *testing.T,
	method string,
	path string,
	payload string,
	authenticated bool,
	csrf bool,
	expectedStatus int,
) ([]byte, http.Header) {
	t.Helper()

	req, err := http.NewRequestWithContext(
		context.Background(),
		method,
		f.server.URL+path,
		strings.NewReader(payload),
	)
	if err != nil {
		t.Fatal(err)
	}

	if payload != "" {
		req.Header.Set(
			"Content-Type",
			"application/json",
		)
	}

	if authenticated {
		req.AddCookie(
			&http.Cookie{
				Name:  sessionCookieName,
				Value: f.issued.Token(),
			},
		)
	}

	if csrf {
		req.Header.Set(
			"Origin",
			f.server.URL,
		)

		req.Header.Set(
			authCSRFHeaderName,
			authCSRFHeaderValue,
		)
	}

	response, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	if response.StatusCode != expectedStatus {
		t.Fatalf(
			"%s %s: expected HTTP %d, got %d",
			method,
			path,
			expectedStatus,
			response.StatusCode,
		)
	}

	if response.TLS == nil ||
		response.TLS.Version != tls.VersionTLS13 ||
		len(response.TLS.VerifiedChains) == 0 {
		t.Fatal("connector request did not use verified TLS 1.3")
	}

	if response.Header.Get("Cache-Control") !=
		"no-store" {
		t.Fatal("connector response was cacheable")
	}

	if response.Header.Get("Set-Cookie") != "" {
		t.Fatal("connector operation modified session cookie")
	}

	if expectedStatus >= 400 &&
		response.Header.Get("Location") != "" {
		t.Fatal("failed connector operation returned Location")
	}

	if expectedStatus == http.StatusNoContent &&
		len(body) != 0 {
		t.Fatal("successful deletion returned a body")
	}

	// Never include potentially sensitive response
	// contents in failure diagnostics.
	for _, sensitive := range []string{
		f.issued.Token(),
		testConnectorRequestTokenID,
		testConnectorRequestTokenSecret,
		testPersistentReplacementTokenSecret,
		"BEGIN CERTIFICATE",
		`"token_secret"`,
		`"ca_bundle"`,
		`"envelope"`,
		`"fingerprint"`,
	} {
		if bytes.Contains(
			body,
			[]byte(sensitive),
		) {
			t.Fatal("connector response exposed protected material")
		}
	}

	return body, response.Header.Clone()
}

const testPersistentReplacementTokenSecret = "8a91c6d3-24f7-4be2-936a-05c8d17e624f"

func decodePersistentConnectorJSON[T any](
	t *testing.T,
	payload []byte,
) T {
	t.Helper()

	var response T

	if err := json.Unmarshal(
		payload,
		&response,
	); err != nil {
		t.Fatal(err)
	}

	return response
}
func (f *persistentConnectorHTTPFixture) assertCount(
	t *testing.T,
	query string,
	expected int,
	args ...any,
) {
	t.Helper()

	var actual int

	err := f.db.QueryRowContext(
		context.Background(),
		query,
		args...,
	).Scan(&actual)

	if err != nil {
		t.Fatal(err)
	}

	if actual != expected {
		t.Fatalf(
			"expected persistent count %d, got %d",
			expected,
			actual,
		)
	}
}

func (f *persistentConnectorHTTPFixture) assertAuditCount(
	t *testing.T,
	expected int,
) {
	t.Helper()

	f.assertCount(
		t,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'connector'`,
		expected,
	)
}

func (f *persistentConnectorHTTPFixture) assertReservations(
	t *testing.T,
	expected int,
) {
	t.Helper()

	f.assertCount(
		t,
		`SELECT encryption_reservations
		 FROM connector_key_metadata
		 WHERE id = 1`,
		expected,
	)
}

func (f *persistentConnectorHTTPFixture) assertSessionUnchanged(
	t *testing.T,
) {
	t.Helper()

	current, err := f.sessions.Validate(
		context.Background(),
		f.issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != f.issued.Session {
		t.Fatal("connector operation modified administrator session")
	}
}

func (f *persistentConnectorHTTPFixture) assertRecordCounts(
	t *testing.T,
	credentials int,
	history int,
	snapshots int,
	resources int,
) {
	t.Helper()

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connector_credentials`,
		credentials,
	)

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connector_collection_results`,
		history,
	)

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connector_resource_snapshots`,
		snapshots,
	)

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connector_resources`,
		resources,
	)
}

// publishSuccess simulates a completed scheduler
// execution against the authoritative connector
// configuration.
//
// The real publication transaction persists the
// collection result and normalized resource snapshot.
func (f *persistentConnectorHTTPFixture) publishSuccess(
	t *testing.T,
	id string,
) int64 {
	t.Helper()

	ctx := context.Background()

	state, err := f.repository.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if !state.Connector.Config.Enabled ||
		!state.Provisioned {
		t.Fatal("collection fixture connector is not enabled")
	}

	startedAt := state.Connector.UpdatedAt

	result := connectors.CollectionResult{
		ConnectorID: id,
		Revision:    state.Connector.Revision,

		StartedAt:   startedAt,
		CompletedAt: startedAt,

		Duration: 0,

		Classification: connectors.CollectionSuccess,

		Resources: []connectors.Resource{
			testConnectorResponseResource(),
		},
	}

	sequence, err := f.repository.PublishCollection(
		ctx,
		result,
	)
	if err != nil {
		t.Fatal(err)
	}

	if sequence < 1 {
		t.Fatal("invalid persisted collection sequence")
	}

	return sequence
}
func TestConnectorHTTPPersistentLifecycle(
	t *testing.T,
) {
	ctx := context.Background()

	f := newPersistentConnectorHTTPFixture(t)

	call := func(
		method string,
		path string,
		payload string,
		status int,
	) []byte {
		t.Helper()

		csrf := method != http.MethodGet &&
			method != http.MethodHead

		body, _ := f.request(
			t,
			method,
			path,
			payload,
			true,
			csrf,
			status,
		)

		return body
	}

	decodeConfig := func(
		payload []byte,
	) connectorConfigResponse {
		t.Helper()

		return decodePersistentConnectorJSON[connectorConfigResponse](t, payload)
	}

	assertState := func(
		state connectorConfigResponse,
		revision string,
		generation string,
		provisioned bool,
		enabled bool,
	) {
		t.Helper()

		if !connectors.ValidConnectorID(state.ID) ||
			state.Revision != revision ||
			state.CredentialGeneration != generation ||
			state.CredentialsProvisioned != provisioned ||
			state.Enabled != enabled {
			t.Fatal("incorrect persisted connector configuration")
		}

		stored, err := f.repository.Get(
			ctx,
			state.ID,
		)
		if err != nil {
			t.Fatal(err)
		}

		expected, err :=
			toConnectorConfigResponse(stored)

		if err != nil {
			t.Fatal(err)
		}

		if state != expected {
			t.Fatal("HTTP response disagrees with persisted connector")
		}
	}

	revisionPayload := func(revision string) string {
		return `{"expected_revision":"` +
			revision + `"}`
	}

	credentialPayload := func(
		revision string,
	) string {
		return strings.Replace(
			testConnectorCredentialRequestJSON(),
			`"expected_revision":"3"`,
			`"expected_revision":"`+revision+`"`,
			1,
		)
	}

	f.assertAuditCount(t, 0)
	f.assertReservations(t, 0)
	f.assertRecordCounts(t, 0, 0, 0, 0)

	// A new appliance has an empty connector inventory.
	inventory := decodePersistentConnectorJSON[connectorListResponse](
		t,
		call(
			http.MethodGet,
			connectorsPath,
			"",
			http.StatusOK,
		),
	)

	if inventory.Total != 0 ||
		inventory.Connectors == nil ||
		len(inventory.Connectors) != 0 {
		t.Fatal("incorrect initial connector inventory")
	} // Reject anonymous creation.
	f.request(
		t,
		http.MethodPost,
		connectorsPath,
		testConnectorConfigRequestJSON,
		false,
		true,
		http.StatusUnauthorized,
	)

	// Reject creation without CSRF protection.
	f.request(
		t,
		http.MethodPost,
		connectorsPath,
		testConnectorConfigRequestJSON,
		true,
		false,
		http.StatusForbidden,
	)

	f.assertAuditCount(t, 0)

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connectors`,
		0,
	)

	body, headers := f.request(
		t,
		http.MethodPost,
		connectorsPath,
		testConnectorConfigRequestJSON,
		true,
		true,
		http.StatusCreated,
	)

	created := decodeConfig(body)

	assertState(
		created,
		"1",
		"0",
		false,
		false,
	)

	id := created.ID

	path := connectorsPath + "/" + id

	if headers.Get("Location") != path {
		t.Fatal("incorrect connector creation Location")
	}

	f.assertAuditCount(t, 1)
	f.assertReservations(t, 0)
	f.assertRecordCounts(t, 0, 0, 0, 0)

	// An unprovisioned connector cannot be enabled.
	call(
		http.MethodPost,
		path+"/enable",
		revisionPayload("1"),
		http.StatusConflict,
	)

	f.assertAuditCount(t, 1)
	f.assertReservations(t, 0)
	updatePayload := strings.Replace(
		testConnectorUpdateRequestJSON(`"1"`),
		"Proxmox Homelab",
		"Updated Proxmox",
		1,
	)

	updated := decodeConfig(
		call(
			http.MethodPut,
			path,
			updatePayload,
			http.StatusOK,
		),
	)

	assertState(
		updated,
		"2",
		"0",
		false,
		false,
	)

	if updated.Name != "Updated Proxmox" {
		t.Fatal("connector update did not persist name")
	}

	// Replaying an obsolete revision must fail.
	call(
		http.MethodPut,
		path,
		updatePayload,
		http.StatusConflict,
	)

	// Repeating the same configuration against
	// the current revision must be a no-op.
	noOpPayload := strings.Replace(
		updatePayload,
		`"expected_revision":"1"`,
		`"expected_revision":"2"`,
		1,
	)

	unchanged := decodeConfig(
		call(
			http.MethodPut,
			path,
			noOpPayload,
			http.StatusOK,
		),
	)

	if unchanged != updated {
		t.Fatal("configuration no-op modified persistent state")
	}

	f.assertAuditCount(t, 2)
	f.assertReservations(t, 0)
	provisionPayload := strings.Replace(
		credentialPayload("2"),
		"Proxmox Homelab",
		"Updated Proxmox",
		1,
	)

	// Rejected credential requests must not
	// consume encryption reservations.
	f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		provisionPayload,
		false,
		true,
		http.StatusUnauthorized,
	)

	f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		provisionPayload,
		true,
		false,
		http.StatusForbidden,
	)

	f.assertReservations(t, 0)
	f.assertAuditCount(t, 2)

	provisioned := decodeConfig(
		call(
			http.MethodPut,
			path+"/credentials",
			provisionPayload,
			http.StatusOK,
		),
	)

	assertState(
		provisioned,
		"3",
		"1",
		true,
		false,
	)

	f.assertReservations(t, 1)
	f.assertAuditCount(t, 3)
	f.assertRecordCounts(t, 1, 0, 0, 0)

	// Confirm that an actual protected credential
	// record exists in persistent storage.
	_, protected, err :=
		f.repository.CollectionInput(ctx, id)

	if err != nil {
		t.Fatal(err)
	}

	if protected == nil ||
		protected.ConnectorID != id ||
		protected.Generation != 1 ||
		len(protected.Envelope) == 0 {
		t.Fatal("credential provisioning did not persist protected record")
	}

	if protected.Trust.Mode !=
		connectors.TrustModeSystem {
		t.Fatal("incorrect persisted certificate trust mode")
	}

	for _, plaintext := range []string{
		testConnectorRequestTokenID,
		testConnectorRequestTokenSecret,
	} {
		if bytes.Contains(
			protected.Envelope,
			[]byte(plaintext),
		) {
			t.Fatal("protected record contains plaintext credential material")
		}
	}

	// Stale credential replacement must fail
	// before consuming another reservation.
	call(
		http.MethodPut,
		path+"/credentials",
		provisionPayload,
		http.StatusConflict,
	)

	f.assertReservations(t, 1)
	f.assertAuditCount(t, 3)
	enabled := decodeConfig(
		call(
			http.MethodPost,
			path+"/enable",
			revisionPayload("3"),
			http.StatusOK,
		),
	)

	assertState(
		enabled,
		"4",
		"1",
		true,
		true,
	)

	f.assertAuditCount(t, 4)

	observation := decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "unknown" ||
		observation.Freshness != "none" ||
		observation.LatestCollection != nil ||
		observation.Snapshot != nil {
		t.Fatal("newly enabled connector has invalid observation")
	}

	sequence := f.publishSuccess(t, id)

	sequenceString := strconv.FormatInt(
		sequence,
		10,
	)

	f.assertRecordCounts(t, 1, 1, 1, 1)

	observation = decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "available" ||
		observation.Freshness != "fresh" ||
		observation.LatestCollection == nil ||
		observation.Snapshot == nil {
		t.Fatal("successful collection was not exposed")
	}

	if observation.LatestCollection.Sequence !=
		sequenceString ||
		observation.Snapshot.Collection.Sequence !=
			sequenceString ||
		observation.Snapshot.Collection.Revision != "4" ||
		len(observation.Snapshot.Resources) != 1 ||
		observation.Snapshot.Resources[0].ExternalID !=
			"pve01" {
		t.Fatal("incorrect persisted resource snapshot")
	}

	history := decodePersistentConnectorJSON[connectorHistoryResponse](
		t,
		call(
			http.MethodGet,
			path+"/history",
			"",
			http.StatusOK,
		),
	)

	if len(history.Results) != 1 ||
		history.Results[0].Sequence != sequenceString ||
		history.Results[0].Revision != "4" {
		t.Fatal("incorrect persistent collection history")
	}

	// Collection publication is not an
	// administrative configuration mutation.
	f.assertAuditCount(t, 4)
	f.assertReservations(t, 1)
	disabled := decodeConfig(
		call(
			http.MethodPost,
			path+"/disable",
			revisionPayload("4"),
			http.StatusOK,
		),
	)

	assertState(
		disabled,
		"5",
		"1",
		true,
		false,
	)

	observation = decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "disabled" ||
		observation.Freshness != "inactive" ||
		observation.Snapshot == nil ||
		observation.Snapshot.Collection.Sequence !=
			sequenceString {
		t.Fatal("disabling connector discarded retained snapshot")
	}

	f.assertRecordCounts(t, 1, 1, 1, 1)
	f.assertAuditCount(t, 5)

	reenabled := decodeConfig(
		call(
			http.MethodPost,
			path+"/enable",
			revisionPayload("5"),
			http.StatusOK,
		),
	)

	assertState(
		reenabled,
		"6",
		"1",
		true,
		true,
	)

	observation = decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "unknown" ||
		observation.Freshness != "stale" ||
		observation.Snapshot == nil {
		t.Fatal("re-enabled connector exposed obsolete resources as fresh")
	}

	f.assertAuditCount(t, 6)
	f.assertReservations(t, 1)
	f.assertRecordCounts(t, 1, 1, 1, 1)
	// Ordinary configuration updates cannot
	// change credential-sensitive endpoint binding.
	endpointUpdate := strings.Replace(
		testConnectorUpdateRequestJSON(`"6"`),
		"Proxmox Homelab",
		"Updated Proxmox",
		1,
	)

	endpointUpdate = strings.Replace(
		endpointUpdate,
		`"port": 8006`,
		`"port": 8007`,
		1,
	)

	call(
		http.MethodPut,
		path,
		endpointUpdate,
		http.StatusConflict,
	)

	f.assertAuditCount(t, 6)
	f.assertReservations(t, 1)

	// Replace credentials and endpoint binding
	// together through the authorized credential API.
	replacementPayload :=
		testConnectorCustomTrustRequestJSON(
			t,
			testConnectorRequestCABundle(t),
		)

	replacementPayload = strings.Replace(
		replacementPayload,
		`"expected_revision":"3"`,
		`"expected_revision":"6"`,
		1,
	)

	replacementPayload = strings.Replace(
		replacementPayload,
		"Proxmox Homelab",
		"Updated Proxmox",
		1,
	)

	replacementPayload = strings.Replace(
		replacementPayload,
		`"port": 8006`,
		`"port": 8007`,
		1,
	)

	replacementPayload = strings.Replace(
		replacementPayload,
		testConnectorRequestTokenSecret,
		testPersistentReplacementTokenSecret,
		1,
	)

	replaced := decodeConfig(
		call(
			http.MethodPut,
			path+"/credentials",
			replacementPayload,
			http.StatusOK,
		),
	)

	assertState(
		replaced,
		"7",
		"2",
		true,
		false,
	)

	if replaced.Port != 8007 {
		t.Fatal("credential replacement did not update endpoint binding")
	}

	_, replacementRecord, err :=
		f.repository.CollectionInput(ctx, id)

	if err != nil {
		t.Fatal(err)
	}

	if replacementRecord == nil ||
		replacementRecord.Generation != 2 ||
		len(replacementRecord.Trust.CABundle) == 0 ||
		string(replacementRecord.Trust.Mode) != "custom" ||
		bytes.Equal(
			replacementRecord.Envelope,
			protected.Envelope,
		) {
		t.Fatal("incorrect persisted replacement credential record")
	}

	observation = decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "disabled" ||
		observation.Freshness != "none" ||
		observation.Snapshot != nil ||
		observation.LatestCollection == nil ||
		observation.LatestCollection.Sequence !=
			sequenceString {
		t.Fatal("credential replacement did not invalidate snapshot correctly")
	}

	f.assertReservations(t, 2)
	f.assertAuditCount(t, 7)
	f.assertRecordCounts(t, 1, 1, 0, 0)
	enabledAgain := decodeConfig(
		call(
			http.MethodPost,
			path+"/enable",
			revisionPayload("7"),
			http.StatusOK,
		),
	)

	assertState(
		enabledAgain,
		"8",
		"2",
		true,
		true,
	)

	secondSequence := f.publishSuccess(t, id)

	if secondSequence <= sequence {
		t.Fatal("collection publication sequence did not increase")
	}

	f.assertRecordCounts(t, 1, 2, 1, 1)
	f.assertAuditCount(t, 8)

	removed := decodeConfig(
		call(
			http.MethodDelete,
			path+"/credentials?expected_revision=8",
			"",
			http.StatusOK,
		),
	)

	assertState(
		removed,
		"9",
		"2",
		false,
		false,
	)

	f.assertRecordCounts(t, 0, 2, 0, 0)
	f.assertReservations(t, 2)
	f.assertAuditCount(t, 9)

	_, absent, err :=
		f.repository.CollectionInput(ctx, id)

	if err != nil {
		t.Fatal(err)
	}

	if absent != nil {
		t.Fatal("credential removal retained protected record")
	}

	observation = decodePersistentConnectorJSON[connectorObservationResponse](
		t,
		call(
			http.MethodGet,
			path,
			"",
			http.StatusOK,
		),
	)

	if observation.Availability != "disabled" ||
		observation.Freshness != "none" ||
		observation.Snapshot != nil ||
		observation.LatestCollection == nil {
		t.Fatal("credential removal produced incorrect observation")
	}

	// Current-revision removal of already absent
	// credentials must remain an authorized no-op.
	unchangedRemoval := decodeConfig(
		call(
			http.MethodDelete,
			path+"/credentials?expected_revision=9",
			"",
			http.StatusOK,
		),
	)

	if unchangedRemoval != removed {
		t.Fatal("credential removal no-op modified configuration")
	}

	call(
		http.MethodPost,
		path+"/enable",
		revisionPayload("9"),
		http.StatusConflict,
	)

	f.assertReservations(t, 2)
	f.assertAuditCount(t, 9)
	reprovisionPayload := strings.Replace(
		credentialPayload("9"),
		"Proxmox Homelab",
		"Updated Proxmox",
		1,
	)

	reprovisionPayload = strings.Replace(
		reprovisionPayload,
		`"port": 8006`,
		`"port": 8007`,
		1,
	)

	reprovisioned := decodeConfig(
		call(
			http.MethodPut,
			path+"/credentials",
			reprovisionPayload,
			http.StatusOK,
		),
	)

	assertState(
		reprovisioned,
		"10",
		"3",
		true,
		false,
	)

	f.assertReservations(t, 3)
	f.assertAuditCount(t, 10)
	f.assertRecordCounts(t, 1, 2, 0, 0)

	// The inventory endpoint must agree with
	// authoritative persisted configuration.
	inventory = decodePersistentConnectorJSON[connectorListResponse](
		t,
		call(
			http.MethodGet,
			connectorsPath,
			"",
			http.StatusOK,
		),
	)

	if inventory.Total != 1 ||
		len(inventory.Connectors) != 1 ||
		inventory.Connectors[0] != reprovisioned {
		t.Fatal("connector inventory disagrees with committed state")
	}

	// Deletion must reject an obsolete revision.
	call(
		http.MethodDelete,
		path+"?expected_revision=9",
		"",
		http.StatusConflict,
	)

	f.assertAuditCount(t, 10)

	// Permanently delete the connector and
	// all cascading connector-owned records.
	call(
		http.MethodDelete,
		path+"?expected_revision=10",
		"",
		http.StatusNoContent,
	)

	f.assertRecordCounts(t, 0, 0, 0, 0)
	f.assertReservations(t, 3)
	f.assertAuditCount(t, 11)

	f.assertCount(
		t,
		`SELECT COUNT(*) FROM connectors`,
		0,
	)

	call(
		http.MethodGet,
		path,
		"",
		http.StatusNotFound,
	)

	call(
		http.MethodGet,
		path+"/history",
		"",
		http.StatusNotFound,
	)

	inventory = decodePersistentConnectorJSON[connectorListResponse](
		t,
		call(
			http.MethodGet,
			connectorsPath,
			"",
			http.StatusOK,
		),
	)

	if inventory.Total != 0 ||
		inventory.Connectors == nil ||
		len(inventory.Connectors) != 0 {
		t.Fatal("deleted connector remained in inventory")
	}
	// Audit records survive connector deletion
	// and retain authoritative administrator identity.
	for _, event := range []struct {
		kind  audit.EventType
		count int
	}{
		{audit.EventConnectorCreated, 1},
		{audit.EventConnectorUpdated, 1},
		{audit.EventConnectorEnabled, 3},
		{audit.EventConnectorDisabled, 1},
		{audit.EventConnectorCredentialsProvisioned, 2},
		{audit.EventConnectorCredentialsReplaced, 1},
		{audit.EventConnectorCredentialsRemoved, 1},
		{audit.EventConnectorDeleted, 1},
	} {
		f.assertCount(
			t,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE event_type = ?
			   AND target_kind = 'connector'
			   AND target_id = ?
			   AND actor_kind = 'administrator'
			   AND actor_id = ?
			   AND outcome = 'success'`,
			event.count,
			string(event.kind),
			id,
			f.account.ID,
		)
	}

	f.assertAuditCount(t, 11)
	f.assertReservations(t, 3)
	f.assertSessionUnchanged(t)
}

// persistentConnectorCredentialPayload builds a
// complete credential replacement request using
// synthetic test credentials.
func persistentConnectorCredentialPayload(
	revision string,
	port uint16,
	secret string,
) string {
	payload := strings.Replace(
		testConnectorCredentialRequestJSON(),
		`"expected_revision":"3"`,
		`"expected_revision":"`+revision+`"`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"port": 8006`,
		`"port": `+strconv.Itoa(int(port)),
		1,
	)

	return strings.Replace(
		payload,
		testConnectorRequestTokenSecret,
		secret,
		1,
	)
}

// createObservedPersistentConnector establishes
// an enabled and provisioned connector containing
// a successful persisted resource snapshot.
func createObservedPersistentConnector(
	t *testing.T,
	f *persistentConnectorHTTPFixture,
) connectorConfigResponse {
	t.Helper()

	body, _ := f.request(
		t,
		http.MethodPost,
		connectorsPath,
		testConnectorConfigRequestJSON,
		true,
		true,
		http.StatusCreated,
	)

	created := decodePersistentConnectorJSON[connectorConfigResponse](t, body)

	path := connectorsPath + "/" + created.ID

	f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		persistentConnectorCredentialPayload(
			"1",
			8006,
			testConnectorRequestTokenSecret,
		),
		true,
		true,
		http.StatusOK,
	)

	body, _ = f.request(
		t,
		http.MethodPost,
		path+"/enable",
		`{"expected_revision":"2"}`,
		true,
		true,
		http.StatusOK,
	)

	enabled := decodePersistentConnectorJSON[connectorConfigResponse](t, body)

	if enabled.Revision != "3" ||
		enabled.CredentialGeneration != "1" ||
		!enabled.Enabled ||
		!enabled.CredentialsProvisioned {
		t.Fatal("incorrect persistent failure fixture state")
	}

	f.publishSuccess(t, enabled.ID)

	f.assertAuditCount(t, 3)
	f.assertReservations(t, 1)
	f.assertRecordCounts(t, 1, 1, 1, 1)

	return enabled
}

func requirePersistentConnectorError(
	t *testing.T,
	body []byte,
	expected string,
) {
	t.Helper()

	response := decodePersistentConnectorJSON[map[string]string](t, body)

	if len(response) != 1 ||
		response["error"] != expected {
		t.Fatal("incorrect sanitized connector error")
	}
}

func (f *persistentConnectorHTTPFixture) exec(
	t *testing.T,
	statement string,
) {
	t.Helper()

	if _, err := f.db.ExecContext(
		context.Background(),
		statement,
	); err != nil {
		t.Fatal(err)
	}
}

// persistentConnectorTransactionState captures
// the connector-owned records that must remain
// unchanged after a failed administrative mutation.
//
// Encryption reservations are intentionally
// excluded because they commit independently.
type persistentConnectorTransactionState struct {
	state connectors.ConnectorCredentialState

	credential *connectors.ProtectedCredentialRecord

	history  []connectors.CollectionSummary
	latest   *connectors.CollectionSummary
	snapshot *connectors.ResourceSnapshot
}

func (f *persistentConnectorHTTPFixture) captureTransactionState(
	t *testing.T,
	id string,
) persistentConnectorTransactionState {
	t.Helper()

	ctx := context.Background()

	state, credential, err :=
		f.repository.CollectionInput(
			ctx,
			id,
		)
	if err != nil {
		t.Fatal(err)
	}

	history, err := f.repository.CollectionHistory(
		ctx,
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	observation, err := f.repository.Observation(
		ctx,
		id,
	)
	if err != nil {
		t.Fatal(err)
	}

	return persistentConnectorTransactionState{
		state:      state,
		credential: credential,

		history:  history,
		latest:   observation.Latest,
		snapshot: observation.Snapshot,
	}
}

func (f *persistentConnectorHTTPFixture) assertTransactionStateUnchanged(
	t *testing.T,
	id string,
	expected persistentConnectorTransactionState,
) {
	t.Helper()

	actual := f.captureTransactionState(
		t,
		id,
	)

	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("failed mutation changed persistent connector state")
	}
}
func TestConnectorHTTPPersistentAtomicity(
	t *testing.T,
) {
	failures := []struct {
		name    string
		trigger string
		status  int
		message string
	}{
		{
			name: "audit insertion failure",

			trigger: `
				CREATE TRIGGER test_connector_atomicity
				BEFORE INSERT ON audit_events
				WHEN NEW.target_kind = 'connector'
				BEGIN
					SELECT RAISE(
						ABORT,
						'private connector audit diagnostic'
					);
				END
			`,

			status:  http.StatusInternalServerError,
			message: "connector mutation failed",
		},
		{
			name: "final session authorization failure",

			trigger: `
				CREATE TRIGGER test_connector_atomicity
				AFTER INSERT ON audit_events
				WHEN NEW.target_kind = 'connector'
				BEGIN
					DELETE FROM administrator_sessions
					WHERE administrator_id = NEW.actor_id;
				END
			`,

			status:  http.StatusUnauthorized,
			message: "authentication required",
		},
	}

	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			f := newPersistentConnectorHTTPFixture(t)

			enabled := createObservedPersistentConnector(
				t,
				f,
			)

			id := enabled.ID

			path := connectorsPath + "/" + id

			baseline := f.captureTransactionState(
				t,
				id,
			)

			if baseline.credential == nil ||
				baseline.snapshot == nil ||
				len(baseline.history) != 1 {
				t.Fatal("incorrect transaction rollback fixture")
			}

			f.exec(t, failure.trigger)

			operations := []struct {
				name         string
				method       string
				path         string
				payload      string
				reservations int
			}{
				{
					name:   "replace credentials",
					method: http.MethodPut,
					path:   path + "/credentials",

					payload: persistentConnectorCredentialPayload(
						"3",
						8007,
						testPersistentReplacementTokenSecret,
					),

					reservations: 2,
				},
				{
					name:   "remove credentials",
					method: http.MethodDelete,

					path: path +
						"/credentials?expected_revision=3",

					reservations: 2,
				},
				{
					name:   "disable connector",
					method: http.MethodPost,
					path:   path + "/disable",

					payload: `{"expected_revision":"3"}`,

					reservations: 2,
				},
				{
					name:   "delete connector",
					method: http.MethodDelete,

					path: path +
						"?expected_revision=3",

					reservations: 2,
				},
			}

			for _, operation := range operations {
				t.Run(operation.name, func(t *testing.T) {
					body, _ := f.request(
						t,
						operation.method,
						operation.path,
						operation.payload,
						true,
						true,
						failure.status,
					)

					requirePersistentConnectorError(
						t,
						body,
						failure.message,
					)

					f.assertTransactionStateUnchanged(
						t,
						id,
						baseline,
					)

					f.assertAuditCount(t, 3)

					f.assertReservations(
						t,
						operation.reservations,
					)

					f.assertRecordCounts(
						t,
						1,
						1,
						1,
						1,
					)

					// Session deletion within the
					// failed transaction must also
					// have been rolled back.
					f.assertSessionUnchanged(t)
				})
			}

			// A valid no-op does not insert an
			// administrative audit event and
			// must remain authorized.
			body, _ := f.request(
				t,
				http.MethodPost,
				path+"/enable",
				`{"expected_revision":"3"}`,
				true,
				true,
				http.StatusOK,
			)

			unchanged := decodePersistentConnectorJSON[connectorConfigResponse](t, body)

			if unchanged != enabled {
				t.Fatal("authorized no-op modified connector state")
			}

			f.assertTransactionStateUnchanged(
				t,
				id,
				baseline,
			)

			f.assertAuditCount(t, 3)
			f.assertReservations(t, 2)
			f.assertSessionUnchanged(t)

			// Remove the injected transaction
			// failure and verify recovery.
			f.exec(
				t,
				`DROP TRIGGER test_connector_atomicity`,
			)

			body, _ = f.request(
				t,
				http.MethodPut,
				path+"/credentials",
				persistentConnectorCredentialPayload(
					"3",
					8007,
					testPersistentReplacementTokenSecret,
				),
				true,
				true,
				http.StatusOK,
			)

			recovered := decodePersistentConnectorJSON[connectorConfigResponse](t, body)

			if recovered.Revision != "4" ||
				recovered.CredentialGeneration != "2" ||
				recovered.Enabled ||
				!recovered.CredentialsProvisioned ||
				recovered.Port != 8007 {
				t.Fatal("credential replacement did not recover")
			}

			f.assertAuditCount(t, 4)
			f.assertReservations(t, 3)

			f.assertRecordCounts(
				t,
				1,
				1,
				0,
				0,
			)

			f.assertSessionUnchanged(t)
		})
	}
}
func TestConnectorHTTPPersistentReservationRevocation(
	t *testing.T,
) {
	ctx := context.Background()

	f := newPersistentConnectorHTTPFixture(t)

	enabled := createObservedPersistentConnector(
		t,
		f,
	)

	id := enabled.ID

	path := connectorsPath + "/" + id

	baseline := f.captureTransactionState(
		t,
		id,
	)

	// Revoke the session during the independently
	// committed encryption reservation transaction.
	f.exec(
		t,
		`
			CREATE TRIGGER test_connector_reservation_revocation
			AFTER UPDATE OF encryption_reservations
			ON connector_key_metadata
			WHEN NEW.encryption_reservations >
				OLD.encryption_reservations
			BEGIN
				DELETE FROM administrator_sessions;
			END
		`,
	)

	payload := persistentConnectorCredentialPayload(
		"3",
		8007,
		testPersistentReplacementTokenSecret,
	)

	body, _ := f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		payload,
		true,
		true,
		http.StatusUnauthorized,
	)

	requirePersistentConnectorError(
		t,
		body,
		"authentication required",
	)

	f.assertTransactionStateUnchanged(
		t,
		id,
		baseline,
	)

	f.assertAuditCount(t, 3)
	f.assertReservations(t, 2)
	f.assertRecordCounts(t, 1, 1, 1, 1)

	// Unlike final transaction rollback, this
	// session revocation must remain committed.
	_, err := f.sessions.Validate(
		ctx,
		f.issued.Token(),
	)

	if !errors.Is(
		err,
		session.ErrInvalidSession,
	) {
		t.Fatal("reservation transaction did not persist session revocation")
	}

	// The revoked session must no longer be
	// permitted to read connector observations.
	f.request(
		t,
		http.MethodGet,
		path,
		"",
		true,
		false,
		http.StatusUnauthorized,
	)

	// Replaying the revoked credential mutation
	// must not consume another reservation.
	f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		payload,
		true,
		true,
		http.StatusUnauthorized,
	)

	f.assertAuditCount(t, 3)
	f.assertReservations(t, 2)

	f.assertTransactionStateUnchanged(
		t,
		id,
		baseline,
	)

	f.exec(
		t,
		`DROP TRIGGER test_connector_reservation_revocation`,
	)

	// Establish a new valid administrator session.
	issued, err := f.sessions.Issue(
		ctx,
		f.account,
	)
	if err != nil {
		t.Fatal(err)
	}

	f.issued = issued

	body, _ = f.request(
		t,
		http.MethodPut,
		path+"/credentials",
		payload,
		true,
		true,
		http.StatusOK,
	)

	recovered := decodePersistentConnectorJSON[connectorConfigResponse](t, body)

	if recovered.Revision != "4" ||
		recovered.CredentialGeneration != "2" ||
		recovered.Enabled ||
		!recovered.CredentialsProvisioned ||
		recovered.Port != 8007 {
		t.Fatal("new session could not complete credential replacement")
	}

	f.assertAuditCount(t, 4)
	f.assertReservations(t, 3)
	f.assertRecordCounts(t, 1, 1, 0, 0)

	f.assertSessionUnchanged(t)
}
func TestConnectorHTTPPersistentConcurrentReplacement(
	t *testing.T,
) {
	ctx := context.Background()

	f := newPersistentConnectorHTTPFixture(t)

	enabled := createObservedPersistentConnector(
		t,
		f,
	)

	id := enabled.ID

	path := connectorsPath + "/" + id

	operations := []struct {
		port   uint16
		secret string
	}{
		{
			port:   8007,
			secret: testConnectorRequestTokenSecret,
		},
		{
			port:   8008,
			secret: testPersistentReplacementTokenSecret,
		},
	}

	type replacementResult struct {
		index  int
		status int

		body    []byte
		headers http.Header

		verifiedTLS bool

		err error
	}

	requests := make(
		[]*http.Request,
		len(operations),
	)

	// Construct both requests before starting
	// concurrent execution.
	for i, operation := range operations {
		payload := persistentConnectorCredentialPayload(
			"3",
			operation.port,
			operation.secret,
		)

		request, err := http.NewRequestWithContext(
			ctx,
			http.MethodPut,
			f.server.URL+path+"/credentials",
			strings.NewReader(payload),
		)
		if err != nil {
			t.Fatal(err)
		}

		request.Header.Set(
			"Content-Type",
			"application/json",
		)

		request.Header.Set(
			"Origin",
			f.server.URL,
		)

		request.Header.Set(
			authCSRFHeaderName,
			authCSRFHeaderValue,
		)

		request.AddCookie(
			&http.Cookie{
				Name:  sessionCookieName,
				Value: f.issued.Token(),
			},
		)

		requests[i] = request
	}

	start := make(chan struct{})

	results := make(
		chan replacementResult,
		len(requests),
	)

	for i, request := range requests {
		go func(
			index int,
			req *http.Request,
		) {
			<-start

			response, err := f.client.Do(req)
			if err != nil {
				results <- replacementResult{
					index: index,
					err:   err,
				}

				return
			}

			body, err := io.ReadAll(
				response.Body,
			)

			closeErr := response.Body.Close()

			if err == nil {
				err = closeErr
			}

			verifiedTLS :=
				response.TLS != nil &&
					response.TLS.Version ==
						tls.VersionTLS13 &&
					len(response.TLS.VerifiedChains) != 0

			results <- replacementResult{
				index:  index,
				status: response.StatusCode,

				body:    body,
				headers: response.Header.Clone(),

				verifiedTLS: verifiedTLS,

				err: err,
			}
		}(i, request)
	}

	// Release both requests simultaneously.
	close(start)

	completed := make(
		[]replacementResult,
		0,
		len(requests),
	)

	// Collect every result before asserting.
	// Worker goroutines never call testing.Fatal.
	for range requests {
		completed = append(
			completed,
			<-results,
		)
	}

	successes := 0
	conflicts := 0

	winner := -1

	var winningResponse connectorConfigResponse

	for _, result := range completed {
		if result.err != nil {
			t.Fatal("concurrent credential request failed at transport boundary")
		}

		if !result.verifiedTLS ||
			result.headers.Get("Cache-Control") != "no-store" ||
			result.headers.Get("Set-Cookie") != "" ||
			result.headers.Get("Location") != "" {
			t.Fatal("incorrect concurrent response security contract")
		}

		for _, sensitive := range []string{
			f.issued.Token(),
			testConnectorRequestTokenID,
			testConnectorRequestTokenSecret,
			testPersistentReplacementTokenSecret,
			`"token_secret"`,
			`"ca_bundle"`,
			`"envelope"`,
		} {
			if bytes.Contains(
				result.body,
				[]byte(sensitive),
			) {
				t.Fatal("concurrent response exposed protected material")
			}
		}

		switch result.status {
		case http.StatusOK:
			successes++

			winner = result.index

			winningResponse =
				decodePersistentConnectorJSON[connectorConfigResponse](t, result.body)

		case http.StatusConflict:
			conflicts++

			requirePersistentConnectorError(
				t,
				result.body,
				"connector revision conflict",
			)

		default:
			t.Fatalf(
				"unexpected concurrent replacement status %d",
				result.status,
			)
		}
	}

	if successes != 1 ||
		conflicts != 1 ||
		winner < 0 {
		t.Fatal("concurrent replacement did not produce exactly one winner")
	}

	if winningResponse.ID != id ||
		winningResponse.Revision != "4" ||
		winningResponse.CredentialGeneration != "2" ||
		winningResponse.Enabled ||
		!winningResponse.CredentialsProvisioned ||
		winningResponse.Port != operations[winner].port {
		t.Fatal("incorrect winning credential replacement response")
	}

	// The persisted configuration must correspond
	// exactly to the successful HTTP response.
	stored, protected, err :=
		f.repository.CollectionInput(
			ctx,
			id,
		)
	if err != nil {
		t.Fatal(err)
	}

	expected, err :=
		toConnectorConfigResponse(stored)

	if err != nil {
		t.Fatal(err)
	}

	if expected != winningResponse ||
		protected == nil ||
		protected.Generation != 2 {
		t.Fatal("concurrent replacement committed incorrect persistent state")
	}

	// Exactly one administrative replacement
	// event and one configuration revision commit.
	f.assertAuditCount(t, 4)

	f.assertCount(
		t,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE event_type = ?
		   AND target_kind = 'connector'
		   AND target_id = ?
		   AND actor_id = ?
		   AND outcome = 'success'`,
		1,
		string(audit.EventConnectorCredentialsReplaced),
		id,
		f.account.ID,
	)

	f.assertRecordCounts(t, 1, 1, 0, 0)

	// Depending on scheduling, the losing request
	// may reserve encryption before discovering
	// the revision conflict.
	var reservations int

	err = f.db.QueryRowContext(
		ctx,
		`SELECT encryption_reservations
		 FROM connector_key_metadata
		 WHERE id = 1`,
	).Scan(&reservations)

	if err != nil {
		t.Fatal(err)
	}

	if reservations != 2 &&
		reservations != 3 {
		t.Fatal("incorrect concurrent encryption reservation accounting")
	}

	baseline := f.captureTransactionState(
		t,
		id,
	)

	// Once the winning revision is committed,
	// replaying either stale request must fail
	// without consuming further reservations.
	for _, operation := range operations {
		body, _ := f.request(
			t,
			http.MethodPut,
			path+"/credentials",
			persistentConnectorCredentialPayload(
				"3",
				operation.port,
				operation.secret,
			),
			true,
			true,
			http.StatusConflict,
		)

		requirePersistentConnectorError(
			t,
			body,
			"connector revision conflict",
		)

		f.assertTransactionStateUnchanged(
			t,
			id,
			baseline,
		)

		f.assertReservations(
			t,
			reservations,
		)

		f.assertAuditCount(t, 4)
	}

	f.assertSessionUnchanged(t)
}
