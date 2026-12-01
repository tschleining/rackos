package httpserver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestMonitoringHTTPPersistentLifecycleIntegration(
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
		authenticated bool,
		csrf bool,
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

		if payload != "" {
			req.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		if authenticated {
			req.AddCookie(&http.Cookie{
				Name:  sessionCookieName,
				Value: issued.Token(),
			})
		}

		if csrf {
			req.Header.Set("Origin", server.URL)

			req.Header.Set(
				authCSRFHeaderName,
				authCSRFHeaderValue,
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
				"%s %s: expected %d, got %d: %s",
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
			t.Fatal("lifecycle request did not use verified TLS")
		}

		if response.Header.Get("Cache-Control") != "no-store" ||
			response.Header.Get("Set-Cookie") != "" {
			t.Fatal("incorrect lifecycle security headers")
		}

		return body
	}

	decodeStatus := func(
		body []byte,
	) monitoringStatusResponse {
		t.Helper()

		var status monitoringStatusResponse

		if err := json.Unmarshal(body, &status); err != nil {
			t.Fatal(err)
		}

		return status
	}

	assertAuditCount := func(expected int) {
		t.Helper()

		var count int

		err := db.QueryRowContext(
			ctx,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE target_kind = 'monitoring_check'`,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != expected {
			t.Fatalf(
				"expected %d audit events, got %d",
				expected,
				count,
			)
		}
	}

	revisionPayload := func(revision string) string {
		return `{"expected_revision":"` +
			revision + `"}`
	}

	// Creation must produce a disabled check.
	created := decodeStatus(
		request(
			http.MethodPost,
			monitoringChecksPath,
			testMonitoringCreatePayload,
			true,
			true,
			http.StatusCreated,
		),
	)

	if created.Enabled ||
		created.Revision != "1" ||
		created.State != "disabled" {
		t.Fatal("incorrect initial monitoring state")
	}

	path := monitoringChecksPath + "/" + created.ID

	assertAuditCount(1)

	// Reject unauthenticated and CSRF-invalid enables.
	request(
		http.MethodPost,
		path+"/enable",
		revisionPayload("1"),
		false,
		true,
		http.StatusUnauthorized,
	)

	request(
		http.MethodPost,
		path+"/enable",
		revisionPayload("1"),
		true,
		false,
		http.StatusForbidden,
	)

	assertAuditCount(1)

	// Explicitly enable the check.
	enabled := decodeStatus(
		request(
			http.MethodPost,
			path+"/enable",
			revisionPayload("1"),
			true,
			true,
			http.StatusOK,
		),
	)

	if !enabled.Enabled ||
		enabled.Revision != "2" ||
		enabled.State != "unknown" ||
		enabled.LatestResult != nil {
		t.Fatal("incorrect newly enabled status")
	}

	assertAuditCount(2)

	// Simulate a completed scheduler execution.
	check, err := repository.Get(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}

	result, err := repository.PublishResult(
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

	// A current-revision enable no-op must preserve
	// the configuration and applicable result.
	unchanged := decodeStatus(
		request(
			http.MethodPost,
			path+"/enable",
			revisionPayload("2"),
			true,
			true,
			http.StatusOK,
		),
	)

	if unchanged.Revision != "2" ||
		unchanged.State != "healthy" ||
		unchanged.LatestResult == nil ||
		unchanged.LatestResult.ID != result.ID ||
		!unchanged.UpdatedAt.Equal(enabled.UpdatedAt) {
		t.Fatal("enable no-op changed monitoring status")
	}

	assertAuditCount(2)

	// Stale revisions cannot authorize even no-ops.
	request(
		http.MethodPost,
		path+"/enable",
		revisionPayload("1"),
		true,
		true,
		http.StatusConflict,
	)

	request(
		http.MethodPost,
		path+"/disable",
		revisionPayload("1"),
		true,
		true,
		http.StatusConflict,
	)

	assertAuditCount(2)

	// Disable the current revision.
	disabled := decodeStatus(
		request(
			http.MethodPost,
			path+"/disable",
			revisionPayload("2"),
			true,
			true,
			http.StatusOK,
		),
	)

	if disabled.Enabled ||
		disabled.Revision != "3" ||
		disabled.State != "disabled" ||
		disabled.LatestResult != nil {
		t.Fatal("incorrect disabled monitoring state")
	}

	assertAuditCount(3)

	// Disable no-op must not consume another revision.
	unchanged = decodeStatus(
		request(
			http.MethodPost,
			path+"/disable",
			revisionPayload("3"),
			true,
			true,
			http.StatusOK,
		),
	)

	if unchanged.Revision != "3" ||
		!unchanged.UpdatedAt.Equal(disabled.UpdatedAt) {
		t.Fatal("disable no-op modified configuration")
	}

	assertAuditCount(3)

	// The previous execution remains available
	// through history despite disabling the check.
	body := request(
		http.MethodGet,
		path+"/history",
		"",
		true,
		false,
		http.StatusOK,
	)

	var history monitoringHistoryResponse

	if err := json.Unmarshal(body, &history); err != nil {
		t.Fatal(err)
	}

	if len(history.Results) != 1 ||
		history.Results[0].ID != result.ID ||
		history.Results[0].Revision != "2" {
		t.Fatal("disable removed historical execution")
	}

	// Re-enabling must not restore stale health.
	reenabled := decodeStatus(
		request(
			http.MethodPost,
			path+"/enable",
			revisionPayload("3"),
			true,
			true,
			http.StatusOK,
		),
	)

	if reenabled.Revision != "4" ||
		!reenabled.Enabled ||
		reenabled.State != "unknown" ||
		reenabled.LatestResult != nil {
		t.Fatal("re-enable restored obsolete execution health")
	}

	assertAuditCount(4)

	// Deletion remains protected by authentication,
	// CSRF and optimistic concurrency.
	request(
		http.MethodDelete,
		path+"?expected_revision=4",
		"",
		false,
		true,
		http.StatusUnauthorized,
	)

	request(
		http.MethodDelete,
		path+"?expected_revision=4",
		"",
		true,
		false,
		http.StatusForbidden,
	)

	request(
		http.MethodDelete,
		path+"?expected_revision=3",
		"",
		true,
		true,
		http.StatusConflict,
	)

	assertAuditCount(4)

	// Successful deletion returns no representation.
	body = request(
		http.MethodDelete,
		path+"?expected_revision=4",
		"",
		true,
		true,
		http.StatusNoContent,
	)

	if len(body) != 0 {
		t.Fatal("successful deletion returned a body")
	}

	assertAuditCount(5)

	request(
		http.MethodGet,
		path,
		"",
		true,
		false,
		http.StatusNotFound,
	)

	request(
		http.MethodGet,
		path+"/history",
		"",
		true,
		false,
		http.StatusNotFound,
	)

	request(
		http.MethodDelete,
		path+"?expected_revision=4",
		"",
		true,
		true,
		http.StatusNotFound,
	)

	var remainingResults int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM monitoring_results
		 WHERE check_id = ?`,
		created.ID,
	).Scan(&remainingResults)

	if err != nil {
		t.Fatal(err)
	}

	if remainingResults != 0 {
		t.Fatal("deletion retained execution history")
	}

	// Audit records survive permanent deletion.
	for _, event := range []struct {
		kind  audit.EventType
		count int
	}{
		{audit.EventMonitoringCheckCreated, 1},
		{audit.EventMonitoringCheckEnabled, 2},
		{audit.EventMonitoringCheckDisabled, 1},
		{audit.EventMonitoringCheckDeleted, 1},
		{audit.EventMonitoringCheckUpdated, 0},
	} {
		var count int

		err := db.QueryRowContext(
			ctx,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE event_type = ?
			   AND target_kind = 'monitoring_check'
			   AND target_id = ?
			   AND actor_kind = 'administrator'
			   AND actor_id = ?
			   AND outcome = 'success'`,
			string(event.kind),
			created.ID,
			account.ID,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != event.count {
			t.Fatalf(
				"incorrect audit count for %s: %d",
				event.kind,
				count,
			)
		}
	}

	current, err := sessions.Validate(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != issued.Session {
		t.Fatal("lifecycle mutations renewed session activity")
	}

	assertAuditCount(5)
}
