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
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestMonitoringHTTPPersistentMutationIntegration(
	t *testing.T,
) {
	ctx := context.Background()

	db, err := database.Open(
		ctx,
		t.TempDir(),
	)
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

	issued, err := sessions.Issue(
		ctx,
		account,
	)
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

	// Do not follow redirects automatically.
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
	) ([]byte, http.Header) {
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

		req.Header.Set(
			"Content-Type",
			"application/json",
		)

		if authenticated {
			req.AddCookie(&http.Cookie{
				Name:  sessionCookieName,
				Value: issued.Token(),
			})
		}

		if csrf {
			req.Header.Set(
				"Origin",
				server.URL,
			)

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
			t.Fatal("request did not use verified TLS 1.3")
		}

		if response.Header.Get("Cache-Control") != "no-store" ||
			response.Header.Get("Set-Cookie") != "" {
			t.Fatal("incorrect mutation response security headers")
		}

		return body, response.Header.Clone()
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
				"expected %d monitoring audit events, got %d",
				expected,
				count,
			)
		}
	}

	// Reject anonymous and CSRF-invalid requests
	// without creating persistent configuration.
	request(
		http.MethodPost,
		monitoringChecksPath,
		testMonitoringCreatePayload,
		false,
		true,
		http.StatusUnauthorized,
	)

	request(
		http.MethodPost,
		monitoringChecksPath,
		testMonitoringCreatePayload,
		true,
		false,
		http.StatusForbidden,
	)

	assertAuditCount(0)

	checks, err := repository.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(checks) != 0 {
		t.Fatal("rejected request created monitoring configuration")
	}

	// Create through the real authenticated API.
	payload, headers := request(
		http.MethodPost,
		monitoringChecksPath,
		testMonitoringCreatePayload,
		true,
		true,
		http.StatusCreated,
	)

	created := decodeStatus(payload)

	if !monitoring.ValidCheckID(created.ID) ||
		created.Revision != "1" ||
		created.Enabled ||
		created.State != "disabled" ||
		created.LatestResult != nil {
		t.Fatal("incorrect persisted creation response")
	}

	path := monitoringChecksPath + "/" + created.ID

	if headers.Get("Location") != path {
		t.Fatal("incorrect persisted creation Location")
	}

	assertAuditCount(1)

	// Update using the current revision.
	updatePayload := strings.Replace(
		testMonitoringUpdatePayload(`"1"`),
		"NAS HTTPS",
		"Updated NAS HTTPS",
		1,
	)

	payload, _ = request(
		http.MethodPut,
		path,
		updatePayload,
		true,
		true,
		http.StatusOK,
	)

	updated := decodeStatus(payload)

	if updated.ID != created.ID ||
		updated.Revision != "2" ||
		updated.Name != "Updated NAS HTTPS" ||
		updated.Enabled {
		t.Fatal("incorrect persisted configuration replacement")
	}

	assertAuditCount(2)

	// Repeating a stale request must fail even
	// when its configuration is now identical.
	request(
		http.MethodPut,
		path,
		updatePayload,
		true,
		true,
		http.StatusConflict,
	)

	assertAuditCount(2)

	// An identical current-revision update is a no-op.
	noOpPayload := strings.Replace(
		updatePayload,
		`"expected_revision":"1"`,
		`"expected_revision":"2"`,
		1,
	)

	payload, _ = request(
		http.MethodPut,
		path,
		noOpPayload,
		true,
		true,
		http.StatusOK,
	)

	unchanged := decodeStatus(payload)

	if unchanged.Revision != "2" ||
		!unchanged.UpdatedAt.Equal(updated.UpdatedAt) {
		t.Fatal("identical replacement consumed a revision")
	}

	assertAuditCount(2)

	// Use the administrative repository directly
	// because the enable endpoint is not exposed yet.
	enabled, err := administrative.SetCheckEnabled(
		ctx,
		issued.Token(),
		issued.Session,
		created.ID,
		2,
		true,
	)
	if err != nil {
		t.Fatal(err)
	}

	if enabled.Check.Revision != 3 {
		t.Fatal("incorrect enabled revision")
	}

	// Verify that HTTP replacement preserves an
	// enabled check without accepting enabled input.
	enabledUpdate := strings.Replace(
		testMonitoringUpdatePayload(`"3"`),
		"NAS HTTPS",
		"Enabled NAS HTTPS",
		1,
	)

	payload, _ = request(
		http.MethodPut,
		path,
		enabledUpdate,
		true,
		true,
		http.StatusOK,
	)

	final := decodeStatus(payload)

	if !final.Enabled ||
		final.Revision != "4" ||
		final.State != "unknown" ||
		final.LatestResult != nil {
		t.Fatal("HTTP replacement failed to preserve enabled state")
	}

	assertAuditCount(4)

	// Read the final persisted configuration
	// through the original status endpoint.
	payload, _ = request(
		http.MethodGet,
		path,
		"",
		true,
		false,
		http.StatusOK,
	)

	stored := decodeStatus(payload)

	if stored.ID != final.ID ||
		stored.Revision != final.Revision ||
		stored.Name != final.Name ||
		stored.Enabled != final.Enabled {
		t.Fatal("read endpoint disagrees with mutation response")
	}

	// Audit metadata must identify the authenticated
	// administrator and actual monitoring resource.
	var count int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'monitoring_check'
		   AND target_id = ?
		   AND actor_kind = 'administrator'
		   AND actor_id = ?
		   AND outcome = 'success'`,
		created.ID,
		account.ID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 4 {
		t.Fatal("incorrect committed administrative audit metadata")
	}

	current, err := sessions.Validate(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != issued.Session {
		t.Fatal("monitoring mutations renewed administrator session")
	}

	// A revoked persistent session must no longer
	// be permitted to change configuration.
	revoked, err := sessions.Revoke(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if !revoked {
		t.Fatal("failed to revoke administrator session")
	}

	request(
		http.MethodPut,
		path,
		testMonitoringUpdatePayload(`"4"`),
		true,
		true,
		http.StatusUnauthorized,
	)

	assertAuditCount(4)

	check, err := repository.Get(
		ctx,
		created.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if check.Revision != 4 ||
		check.Config.Name != "Enabled NAS HTTPS" {
		t.Fatal("unauthorized mutation changed persisted configuration")
	}
}
