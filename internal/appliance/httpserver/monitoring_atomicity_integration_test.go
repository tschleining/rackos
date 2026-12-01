package httpserver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// TestMonitoringHTTPAdministrativeAtomicity verifies
// that administrative monitoring mutations cannot
// commit without audit recording and final persistent
// session authorization.
func TestMonitoringHTTPAdministrativeAtomicity(
	t *testing.T,
) {
	ctx := context.Background()

	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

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

	repository := monitoring.NewRepository(db)

	administrative := monitoring.NewAdministrativeRepository(
		repository,
		sessions,
	)

	handler := NewAuthenticatedManagementHandlerWithMonitoring(
		"0.1.0-test",
		alwaysReady,
		testManagementDeviceReader(),
		nil,
		nil,
		administrators,
		sessions,
		nil,
		administrative,
	)

	server := httptest.NewUnstartedServer(handler)

	server.TLS = &tls.Config{
		MinVersion: tls.VersionTLS13,
	}

	server.StartTLS()
	defer server.Close()

	client := server.Client()

	client.CheckRedirect = func(
		req *http.Request,
		via []*http.Request,
	) error {
		return http.ErrUseLastResponse
	}

	request := func(
		method string,
		path string,
		payload string,
		expectedCode int,
	) []byte {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			server.URL+path,
			strings.NewReader(payload),
		)
		if err != nil {
			t.Fatal(err)
		}

		req.AddCookie(&http.Cookie{
			Name:  sessionCookieName,
			Value: issued.Token(),
		})

		req.Header.Set("Origin", server.URL)

		req.Header.Set(
			authCSRFHeaderName,
			authCSRFHeaderValue,
		)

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
			t.Fatal("mutation did not use verified TLS 1.3")
		}

		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("missing cache protection")
		}

		if response.Header.Get("Set-Cookie") != "" {
			t.Fatal("mutation modified session cookie")
		}

		if expectedCode >= 400 &&
			response.Header.Get("Location") != "" {
			t.Fatal("failed mutation returned Location")
		}

		if expectedCode == http.StatusNoContent &&
			len(body) != 0 {
			t.Fatal("deletion returned a response body")
		}

		return body
	}

	decodeStatus := func(
		payload []byte,
	) monitoringStatusResponse {
		t.Helper()

		var status monitoringStatusResponse

		if err := json.Unmarshal(
			payload,
			&status,
		); err != nil {
			t.Fatal(err)
		}

		return status
	}

	assertError := func(
		payload []byte,
		expected string,
	) {
		t.Helper()

		var response map[string]json.RawMessage

		if err := json.Unmarshal(
			payload,
			&response,
		); err != nil {
			t.Fatal(err)
		}

		if len(response) != 1 {
			t.Fatal("error response exposed unexpected fields")
		}

		var message string

		if err := json.Unmarshal(
			response["error"],
			&message,
		); err != nil {
			t.Fatal(err)
		}

		if message != expected {
			t.Fatalf(
				"expected error %q, got %q",
				expected,
				message,
			)
		}
	}

	// Establish one disabled check and one enabled
	// check containing persisted execution history.
	disabled := decodeStatus(
		request(
			http.MethodPost,
			monitoringChecksPath,
			testMonitoringCreatePayload,
			http.StatusCreated,
		),
	)

	enabled := decodeStatus(
		request(
			http.MethodPost,
			monitoringChecksPath,
			strings.Replace(
				testMonitoringCreatePayload,
				"NAS HTTPS",
				"Atomicity enabled check",
				1,
			),
			http.StatusCreated,
		),
	)

	disabledPath := monitoringChecksPath +
		"/" + disabled.ID

	enabledPath := monitoringChecksPath +
		"/" + enabled.ID

	enabled = decodeStatus(
		request(
			http.MethodPost,
			enabledPath+"/enable",
			`{"expected_revision":"1"}`,
			http.StatusOK,
		),
	)

	if disabled.Revision != "1" ||
		disabled.Enabled ||
		enabled.Revision != "2" ||
		!enabled.Enabled {
		t.Fatal("incorrect atomicity fixture state")
	}

	check, err := repository.Get(ctx, enabled.ID)
	if err != nil {
		t.Fatal(err)
	}

	published, err := repository.PublishResult(
		ctx,
		monitoring.ExecutionResult{
			ID:       testMonitoringResponseResultID,
			CheckID:  check.ID,
			Revision: check.Revision,

			StartedAt:   check.UpdatedAt,
			CompletedAt: check.UpdatedAt,

			Classification: monitoring.ResultSuccess,
			HTTPStatus:     200,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Capture complete monitoring configuration,
	// retained results, and administrative audit
	// metadata before injecting failures.
	type auditRecord struct {
		id         string
		occurredAt int64
		event      string
		actorKind  string
		actorID    string
		targetKind string
		targetID   string
		outcome    string
	}

	type persistedState struct {
		checks  []monitoring.Check
		history map[string]monitoring.HistoryPage
		audit   []auditRecord
	}

	snapshot := func() persistedState {
		t.Helper()

		checks, err := repository.List(ctx)
		if err != nil {
			t.Fatal(err)
		}

		state := persistedState{
			checks: checks,

			history: make(
				map[string]monitoring.HistoryPage,
			),

			audit: make([]auditRecord, 0),
		}

		for _, check := range checks {
			history, err := repository.ListResults(
				ctx,
				check.ID,
				monitoring.HistoryQuery{},
			)
			if err != nil {
				t.Fatal(err)
			}

			state.history[check.ID] = history
		}

		rows, err := db.QueryContext(
			ctx,
			`SELECT
				id,
				occurred_at,
				event_type,
				actor_kind,
				actor_id,
				target_kind,
				target_id,
				outcome
			 FROM audit_events
			 WHERE target_kind = 'monitoring_check'
			 ORDER BY occurred_at, id`,
		)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()

		for rows.Next() {
			var record auditRecord

			err := rows.Scan(
				&record.id,
				&record.occurredAt,
				&record.event,
				&record.actorKind,
				&record.actorID,
				&record.targetKind,
				&record.targetID,
				&record.outcome,
			)
			if err != nil {
				t.Fatal(err)
			}

			state.audit = append(
				state.audit,
				record,
			)
		}

		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}

		return state
	}

	baseline := snapshot()

	if len(baseline.checks) != 2 ||
		len(baseline.audit) != 3 ||
		len(baseline.history[enabled.ID].Results) != 1 {
		t.Fatal("incorrect initial persisted state")
	}

	assertUnchanged := func() {
		t.Helper()

		if !reflect.DeepEqual(
			snapshot(),
			baseline,
		) {
			t.Fatal("failed mutation changed persisted monitoring state")
		}

		current, err := sessions.Validate(
			ctx,
			issued.Token(),
		)
		if err != nil {
			t.Fatal(err)
		}

		if current != issued.Session {
			t.Fatal("mutation changed administrator session")
		}
	}

	operations := []struct {
		name    string
		method  string
		path    string
		payload string
	}{
		{
			name:    "create",
			method:  http.MethodPost,
			path:    monitoringChecksPath,
			payload: testMonitoringCreatePayload,
		},
		{
			name:   "update",
			method: http.MethodPut,
			path:   enabledPath,

			payload: strings.Replace(
				testMonitoringUpdatePayload(`"2"`),
				"NAS HTTPS",
				"Atomicity replacement",
				1,
			),
		},
		{
			name:    "enable",
			method:  http.MethodPost,
			path:    disabledPath + "/enable",
			payload: `{"expected_revision":"1"}`,
		},
		{
			name:    "disable",
			method:  http.MethodPost,
			path:    enabledPath + "/disable",
			payload: `{"expected_revision":"2"}`,
		},
		{
			name:   "delete",
			method: http.MethodDelete,

			path: enabledPath +
				"?expected_revision=2",
		},
	}

	failureModes := []struct {
		name     string
		trigger  string
		expected int
		message  string
	}{
		{
			name: "audit insertion failure",

			trigger: `
				CREATE TRIGGER test_monitoring_atomicity
				BEFORE INSERT ON audit_events
				WHEN NEW.target_kind = 'monitoring_check'
				BEGIN
					SELECT RAISE(
						ABORT,
						'private-audit-failure-diagnostic'
					);
				END
			`,

			expected: http.StatusInternalServerError,
			message:  "monitoring mutation failed",
		},
		{
			name: "final session authorization failure",

			trigger: `
				CREATE TRIGGER test_monitoring_atomicity
				AFTER INSERT ON audit_events
				WHEN NEW.target_kind = 'monitoring_check'
				BEGIN
					DELETE FROM administrator_sessions
					WHERE administrator_id = NEW.actor_id;
				END
			`,

			expected: http.StatusUnauthorized,
			message:  "authentication required",
		},
	}

	for _, failure := range failureModes {
		if _, err := db.ExecContext(
			ctx,
			failure.trigger,
		); err != nil {
			t.Fatal(err)
		}

		t.Run(failure.name, func(t *testing.T) {
			for _, operation := range operations {
				t.Run(operation.name, func(t *testing.T) {
					body := request(
						operation.method,
						operation.path,
						operation.payload,
						failure.expected,
					)

					assertError(
						body,
						failure.message,
					)

					assertUnchanged()
				})
			}

			// A valid no-op must not attempt to
			// insert another monitoring audit event.
			unchanged := decodeStatus(
				request(
					http.MethodPost,
					enabledPath+"/enable",
					`{"expected_revision":"2"}`,
					http.StatusOK,
				),
			)

			if unchanged.Revision != "2" ||
				!unchanged.Enabled ||
				unchanged.LatestResult == nil ||
				unchanged.LatestResult.ID != published.ID {
				t.Fatal("authorized no-op lost existing monitoring state")
			}

			assertUnchanged()
		})

		if _, err := db.ExecContext(
			ctx,
			`DROP TRIGGER test_monitoring_atomicity`,
		); err != nil {
			t.Fatal(err)
		}
	}

	// Stale revisions must also preserve every
	// existing configuration, result and audit event.
	stale := request(
		http.MethodDelete,
		enabledPath+"?expected_revision=1",
		"",
		http.StatusConflict,
	)

	assertError(
		stale,
		"monitoring check revision conflict",
	)

	assertUnchanged()

	// Once the injected failures are removed,
	// legitimate administrative operations recover.
	request(
		http.MethodDelete,
		enabledPath+"?expected_revision=2",
		"",
		http.StatusNoContent,
	)

	activated := decodeStatus(
		request(
			http.MethodPost,
			disabledPath+"/enable",
			`{"expected_revision":"1"}`,
			http.StatusOK,
		),
	)

	if !activated.Enabled ||
		activated.Revision != "2" ||
		activated.State != "unknown" {
		t.Fatal("monitoring mutation did not recover")
	}

	final := snapshot()

	if len(final.checks) != 1 ||
		final.checks[0].ID != disabled.ID ||
		len(final.audit) != len(baseline.audit)+2 {
		t.Fatal("incorrect recovered persisted state")
	}

	var remainingResults int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM monitoring_results
		 WHERE check_id = ?`,
		enabled.ID,
	).Scan(&remainingResults)

	if err != nil {
		t.Fatal(err)
	}

	if remainingResults != 0 {
		t.Fatal("successful deletion retained execution history")
	}

	deletedEvents := 0
	enabledEvents := 0

	for _, record := range final.audit {
		if record.actorKind != "administrator" ||
			record.actorID != account.ID ||
			record.targetKind != "monitoring_check" ||
			record.outcome != "success" {
			t.Fatal("incorrect persisted audit metadata")
		}

		if record.event == "monitoring.check.deleted" &&
			record.targetID == enabled.ID {
			deletedEvents++
		}

		if record.event == "monitoring.check.enabled" &&
			record.targetID == disabled.ID {
			enabledEvents++
		}
	}

	if deletedEvents != 1 || enabledEvents != 1 {
		t.Fatal("recovered mutation audit events are missing")
	}

	current, err := sessions.Validate(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != issued.Session {
		t.Fatal("recovered mutations renewed session activity")
	}
}
