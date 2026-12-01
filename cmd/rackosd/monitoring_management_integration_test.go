package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const daemonMonitoringChecksPath = "/api/v1/monitoring/checks"

const daemonMonitoringCreatePayload = `{
	"name": "Daemon monitoring management test",
	"type": "tcp",
	"address": "192.168.1.10",
	"port": 443,
	"path": "",
	"server_name": "",
	"interval_seconds": 60,
	"timeout_seconds": 5
}`

type daemonMonitoringResultResponse struct {
	ID             string `json:"id"`
	CheckID        string `json:"check_id"`
	Revision       string `json:"revision"`
	Sequence       string `json:"sequence"`
	Classification string `json:"classification"`
	HTTPStatus     *int   `json:"http_status"`
}

type daemonMonitoringStatusResponse struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	State    string `json:"state"`

	LatestResult *daemonMonitoringResultResponse `json:"latest_result"`
}

type daemonMonitoringHistoryResponse struct {
	Results    []daemonMonitoringResultResponse `json:"results"`
	NextCursor *string                          `json:"next_cursor"`
}

// exerciseDaemonMonitoringManagement verifies the
// complete administrative monitoring API against
// the running production appliance.
//
// The caller must configure an empty monitoring
// destination allowlist before daemon startup.
func exerciseDaemonMonitoringManagement(
	t *testing.T,
	ctx context.Context,
	authenticatedClient *http.Client,
	origin string,
	token string,
	previousToken string,
	dataDir string,
	administratorID string,
) {
	t.Helper()

	// Reuse the verified management transport,
	// but omit the browser cookie jar so anonymous,
	// stale and valid tokens can be tested explicitly.
	client := &http.Client{
		Transport: authenticatedClient.Transport,
		Timeout:   authenticatedClient.Timeout,

		CheckRedirect: func(
			_ *http.Request,
			_ []*http.Request,
		) error {
			return http.ErrUseLastResponse
		},
	}

	request := func(
		method string,
		path string,
		payload string,
		sessionToken string,
		requestOrigin string,
		csrf bool,
		expectedCode int,
	) ([]byte, http.Header) {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			origin+path,
			strings.NewReader(payload),
		)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set(
			"Accept",
			"application/json",
		)

		req.Header.Set(
			"Sec-Fetch-Site",
			"same-origin",
		)

		if sessionToken != "" {
			req.AddCookie(&http.Cookie{
				Name:  daemonAuthTestCookieName,
				Value: sessionToken,
			})
		}

		if requestOrigin != "" {
			req.Header.Set(
				"Origin",
				requestOrigin,
			)
		}

		if csrf {
			req.Header.Set(
				"X-RackOS-CSRF",
				"1",
			)
		}

		if payload != "" {
			req.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}

		if response.StatusCode != expectedCode {
			t.Fatalf(
				"%s %s: expected HTTP %d, got %d: %s",
				method,
				path,
				expectedCode,
				response.StatusCode,
				body,
			)
		}

		if response.TLS == nil ||
			response.TLS.Version != tls.VersionTLS13 ||
			len(response.TLS.VerifiedChains) == 0 {
			t.Fatal("monitoring request did not use verified appliance TLS")
		}

		if response.Header.Get("Cache-Control") != "no-store" ||
			response.Header.Get("Set-Cookie") != "" ||
			response.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("incorrect monitoring response security headers")
		}

		if expectedCode != http.StatusCreated &&
			response.Header.Get("Location") != "" {
			t.Fatal("unexpected monitoring response Location")
		}

		if sessionToken != "" &&
			bytes.Contains(body, []byte(sessionToken)) {
			t.Fatal("monitoring response exposed authentication token")
		}

		return body, response.Header.Clone()
	}

	read := func(path string) []byte {
		t.Helper()

		body, _ := request(
			http.MethodGet,
			path,
			"",
			token,
			"",
			false,
			http.StatusOK,
		)

		return body
	}

	mutate := func(
		method string,
		path string,
		payload string,
		expectedCode int,
	) []byte {
		t.Helper()

		body, _ := request(
			method,
			path,
			payload,
			token,
			origin,
			true,
			expectedCode,
		)

		return body
	}

	decodeStatus := func(
		body []byte,
	) daemonMonitoringStatusResponse {
		t.Helper()

		var status daemonMonitoringStatusResponse

		if err := json.Unmarshal(
			body,
			&status,
		); err != nil {
			t.Fatal(err)
		}

		return status
	}

	decodeHistory := func(
		body []byte,
	) daemonMonitoringHistoryResponse {
		t.Helper()

		var history daemonMonitoringHistoryResponse

		if err := json.Unmarshal(
			body,
			&history,
		); err != nil {
			t.Fatal(err)
		}

		return history
	}

	assertEmptyList := func() {
		t.Helper()

		var response struct {
			Checks []daemonMonitoringStatusResponse `json:"checks"`
			Total  int                              `json:"total"`
		}

		if err := json.Unmarshal(
			read(daemonMonitoringChecksPath),
			&response,
		); err != nil {
			t.Fatal(err)
		}

		if response.Checks == nil ||
			len(response.Checks) != 0 ||
			response.Total != 0 {
			t.Fatal("expected an empty monitoring collection")
		}
	}

	// Capture the session before administrative
	// operations to verify that no implicit renewal
	// occurs during monitoring management.
	originalSession := read(
		"/api/v1/auth/session",
	)

	assertEmptyList()

	// Anonymous requests must not reach either
	// read or administrative monitoring operations.
	const missingID = "00000000-0000-4000-8000-000000000099"

	missingPath := daemonMonitoringChecksPath +
		"/" + missingID

	for _, operation := range []struct {
		method  string
		path    string
		payload string
	}{
		{
			http.MethodGet,
			daemonMonitoringChecksPath,
			"",
		},
		{
			http.MethodPost,
			daemonMonitoringChecksPath,
			daemonMonitoringCreatePayload,
		},
		{
			http.MethodPut,
			missingPath,
			`{}`,
		},
		{
			http.MethodPost,
			missingPath + "/enable",
			`{"expected_revision":"1"}`,
		},
		{
			http.MethodPost,
			missingPath + "/disable",
			`{"expected_revision":"1"}`,
		},
		{
			http.MethodDelete,
			missingPath + "?expected_revision=1",
			"",
		},
		{
			http.MethodGet,
			missingPath + "/history",
			"",
		},
	} {
		request(
			operation.method,
			operation.path,
			operation.payload,
			"",
			origin,
			true,
			http.StatusUnauthorized,
		)
	}

	// A session invalidated during startup cannot
	// authorize a monitoring mutation.
	request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		previousToken,
		origin,
		true,
		http.StatusUnauthorized,
	)

	// Valid sessions cannot override CSRF or
	// same-origin security requirements.
	request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		token,
		origin,
		false,
		http.StatusForbidden,
	)

	request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		token,
		"",
		true,
		http.StatusForbidden,
	)

	request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		token,
		"https://example.com",
		true,
		http.StatusForbidden,
	)

	// Noncanonical mutation paths must not
	// redirect or reach the administration layer.
	for _, path := range []string{
		"/api/v1/monitoring//checks",
		"/api/v1/monitoring/./checks",
		"/api/v1/monitoring/%63hecks",
		daemonMonitoringChecksPath + "/",
		"/" + daemonMonitoringChecksPath,
		"/other/.." + daemonMonitoringChecksPath,
	} {
		request(
			http.MethodPost,
			path,
			daemonMonitoringCreatePayload,
			token,
			origin,
			true,
			http.StatusBadRequest,
		)
	}

	assertEmptyList()

	// Create a real persisted configuration through
	// the production management API.
	body, headers := request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		token,
		origin,
		true,
		http.StatusCreated,
	)

	created := decodeStatus(body)

	if !monitoring.ValidCheckID(created.ID) ||
		created.Revision != "1" ||
		created.Enabled ||
		created.State != "disabled" ||
		created.LatestResult != nil {
		t.Fatal("incorrect daemon monitoring creation")
	}

	path := daemonMonitoringChecksPath +
		"/" + created.ID

	if headers.Get("Location") != path {
		t.Fatal("incorrect daemon monitoring creation Location")
	}

	// A disabled configuration must have no
	// execution history.
	history := decodeHistory(
		read(path + "/history"),
	)

	if history.Results == nil ||
		len(history.Results) != 0 ||
		history.NextCursor != nil {
		t.Fatal("disabled monitoring check has execution history")
	}

	// Replace the configuration before enabling it.
	updatePayload := strings.Replace(
		daemonMonitoringCreatePayload,
		"Daemon monitoring management test",
		"Updated daemon monitoring check",
		1,
	)

	updatePayload = strings.TrimSuffix(
		updatePayload,
		"}",
	) + `,"expected_revision":"1"}`

	updated := decodeStatus(
		mutate(
			http.MethodPut,
			path,
			updatePayload,
			http.StatusOK,
		),
	)

	if updated.ID != created.ID ||
		updated.Revision != "2" ||
		updated.Name != "Updated daemon monitoring check" ||
		updated.Enabled ||
		updated.State != "disabled" {
		t.Fatal("incorrect daemon monitoring replacement")
	}

	// The previous revision is no longer valid.
	mutate(
		http.MethodPut,
		path,
		updatePayload,
		http.StatusConflict,
	)

	// Enable the check through the management API.
	enabled := decodeStatus(
		mutate(
			http.MethodPost,
			path+"/enable",
			`{"expected_revision":"2"}`,
			http.StatusOK,
		),
	)

	if enabled.ID != created.ID ||
		enabled.Revision != "3" ||
		!enabled.Enabled ||
		enabled.State != "unknown" ||
		enabled.LatestResult != nil {
		t.Fatal("incorrect daemon monitoring enable response")
	}

	// The actual production scheduler must discover
	// the enabled revision and publish an execution.
	//
	// No synthetic result is inserted by this test.
	// The empty destination allowlist must produce
	// a policy_denied classification without dialing.
	pollDeadline := time.NewTimer(
		10 * time.Second,
	)
	defer pollDeadline.Stop()

	ticker := time.NewTicker(
		100 * time.Millisecond,
	)
	defer ticker.Stop()

	var published daemonMonitoringResultResponse

	for {
		status := decodeStatus(
			read(path),
		)

		if status.ID != created.ID ||
			status.Revision != "3" ||
			!status.Enabled ||
			status.State != "unknown" {
			t.Fatal("incorrect live scheduler monitoring status")
		}

		if status.LatestResult != nil {
			published = *status.LatestResult

			if !monitoring.ValidCheckID(published.ID) ||
				published.CheckID != created.ID ||
				published.Revision != "3" ||
				published.Sequence == "" ||
				published.Sequence == "0" ||
				published.Classification !=
					string(monitoring.ResultPolicyDenied) ||
				published.HTTPStatus != nil {
				t.Fatalf(
					"unexpected daemon scheduler result: %+v",
					published,
				)
			}

			break
		}

		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())

		case <-pollDeadline.C:
			t.Fatal("scheduler did not publish monitoring result")

		case <-ticker.C:
		}
	}

	// The scheduler-generated result must appear
	// in the history API as well as current status.
	history = decodeHistory(
		read(path + "/history"),
	)

	if len(history.Results) != 1 ||
		history.Results[0] != published ||
		history.NextCursor != nil {
		t.Fatal("scheduler result missing from monitoring history")
	}

	// An identical enable request must preserve
	// the current revision and execution result.
	unchanged := decodeStatus(
		mutate(
			http.MethodPost,
			path+"/enable",
			`{"expected_revision":"3"}`,
			http.StatusOK,
		),
	)

	if unchanged.Revision != "3" ||
		!unchanged.Enabled ||
		unchanged.LatestResult == nil ||
		*unchanged.LatestResult != published {
		t.Fatal("daemon monitoring no-op modified current status")
	}

	// Disable through the production API.
	disabled := decodeStatus(
		mutate(
			http.MethodPost,
			path+"/disable",
			`{"expected_revision":"3"}`,
			http.StatusOK,
		),
	)

	if disabled.Revision != "4" ||
		disabled.Enabled ||
		disabled.State != "disabled" ||
		disabled.LatestResult != nil {
		t.Fatal("incorrect daemon monitoring disable response")
	}

	// Prior results remain available in history,
	// but cannot establish health for revision 4.
	history = decodeHistory(
		read(path + "/history"),
	)

	if len(history.Results) != 1 ||
		history.Results[0] != published {
		t.Fatal("disabling check removed execution history")
	}

	// Reject deletion using a stale revision.
	mutate(
		http.MethodDelete,
		path+"?expected_revision=3",
		"",
		http.StatusConflict,
	)

	// Delete the current revision.
	body = mutate(
		http.MethodDelete,
		path+"?expected_revision=4",
		"",
		http.StatusNoContent,
	)

	if len(body) != 0 {
		t.Fatal("daemon monitoring deletion returned a body")
	}

	request(
		http.MethodGet,
		path,
		"",
		token,
		"",
		false,
		http.StatusNotFound,
	)

	request(
		http.MethodGet,
		path+"/history",
		"",
		token,
		"",
		false,
		http.StatusNotFound,
	)

	assertEmptyList()

	// Monitoring operations must not renew the
	// administrator's session or replace its token.
	currentSession := read(
		"/api/v1/auth/session",
	)

	if !bytes.Equal(
		originalSession,
		currentSession,
	) {
		t.Fatal("daemon monitoring operations changed session state")
	}

	// Inspect the live database using a separate
	// connection without applying migrations.
	db, err := database.OpenExisting(
		ctx,
		dataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, statement := range []string{
		"SELECT COUNT(*) FROM monitoring_checks",
		"SELECT COUNT(*) FROM monitoring_results",
	} {
		var count int

		if err := db.QueryRowContext(
			ctx,
			statement,
		).Scan(&count); err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatal("deleted monitoring data remained persisted")
		}
	}

	// Every successful configuration mutation
	// records exactly one administrative event.
	// Rejected requests, scheduler executions and
	// authorized no-ops must not add such events.
	for _, event := range []audit.EventType{
		audit.EventMonitoringCheckCreated,
		audit.EventMonitoringCheckUpdated,
		audit.EventMonitoringCheckEnabled,
		audit.EventMonitoringCheckDisabled,
		audit.EventMonitoringCheckDeleted,
	} {
		var count int

		err := db.QueryRowContext(
			ctx,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE event_type = ?
			   AND actor_kind = 'administrator'
			   AND actor_id = ?
			   AND target_kind = 'monitoring_check'
			   AND target_id = ?
			   AND outcome = 'success'`,
			string(event),
			administratorID,
			created.ID,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 1 {
			t.Fatalf(
				"expected one committed %s audit event, got %d",
				event,
				count,
			)
		}
	}

	var totalAuditEvents int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'monitoring_check'`,
	).Scan(&totalAuditEvents)

	if err != nil {
		t.Fatal(err)
	}

	if totalAuditEvents != 5 {
		t.Fatalf(
			"expected five monitoring audit events, got %d",
			totalAuditEvents,
		)
	}
}
