package httpserver

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestMonitoringHTTPPersistentReadIntegration(
	t *testing.T,
) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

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

	repository := monitoring.NewRepository(db)

	// This integration test exercises persistent
	// session authorization rather than password
	// verification.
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

	cfg := monitoring.DefaultCheckConfig(
		monitoring.TypeHTTPS,
	)

	cfg.Name = "Integration HTTPS check"

	cfg.Address = netip.MustParseAddr(
		"192.168.1.10",
	)

	cfg.Path = "/health"
	cfg.ServerName = "nas.home.arpa"
	cfg.Enabled = true

	enabled, err := repository.Create(
		ctx,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg.Name = "Integration disabled check"
	cfg.Enabled = false

	disabled, err := repository.Create(
		ctx,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Publish a synthetic historical result using
	// the real repository validation contract.
	//
	// No outbound network connection is performed.
	published, err := repository.PublishResult(
		ctx,
		monitoring.ExecutionResult{
			ID:       testMonitoringResponseResultID,
			CheckID:  enabled.ID,
			Revision: enabled.Revision,

			StartedAt:   enabled.CreatedAt,
			CompletedAt: enabled.CreatedAt,
			Duration:    0,

			Classification: monitoring.ResultSuccess,
			HTTPStatus:     200,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	management, err :=
		NewAuthenticatedManagementServerWithMonitoring(
			"127.0.0.1:0",
			"0.1.0-test",
			db.PingContext,
			nil,
			nil,
			nil,
			administrators,
			sessions,
			nil,
			repository,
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
	defer server.Close()

	client := server.Client()
	client.Timeout = 10 * time.Second

	client.CheckRedirect = func(
		_ *http.Request,
		_ []*http.Request,
	) error {
		return http.ErrUseLastResponse
	}

	request := func(
		method string,
		path string,
		authenticated bool,
		expected int,
	) []byte {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			server.URL+path,
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set(
			"Sec-Fetch-Site",
			"same-origin",
		)

		if authenticated {
			req.AddCookie(&http.Cookie{
				Name:  sessionCookieName,
				Value: issued.Token(),
			})
		}

		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		payload, err := io.ReadAll(
			response.Body,
		)
		if err != nil {
			t.Fatal(err)
		}

		if response.StatusCode != expected {
			t.Fatalf(
				"%s %s: expected %d, got %d: %s",
				method,
				path,
				expected,
				response.StatusCode,
				payload,
			)
		}

		if response.Header.Get(
			"Cache-Control",
		) != "no-store" {
			t.Fatal("missing monitoring cache protection")
		}

		if response.TLS == nil ||
			response.TLS.Version != tls.VersionTLS13 ||
			len(response.TLS.VerifiedChains) == 0 {
			t.Fatal("monitoring response did not use verified TLS 1.3")
		}

		if len(response.Cookies()) != 0 {
			t.Fatal("monitoring request modified session cookie")
		}

		return payload
	}

	enabledPath := monitoringChecksPath +
		"/" + enabled.ID

	disabledPath := monitoringChecksPath +
		"/" + disabled.ID

	// Anonymous access must not disclose persisted
	// monitoring configuration or execution results.
	for _, path := range []string{
		monitoringChecksPath,
		enabledPath,
		disabledPath,
	} {
		request(
			http.MethodGet,
			path,
			false,
			http.StatusUnauthorized,
		)
	}

	originalSession, err := sessions.Validate(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	payload := request(
		http.MethodGet,
		monitoringChecksPath,
		true,
		http.StatusOK,
	)

	var list monitoringListResponse

	if err := json.Unmarshal(
		payload,
		&list,
	); err != nil {
		t.Fatal(err)
	}

	if list.Total != 2 ||
		len(list.Checks) != 2 {
		t.Fatal("incorrect persistent monitoring list")
	}

	byID := make(
		map[string]monitoringStatusResponse,
	)

	for _, record := range list.Checks {
		byID[record.ID] = record
	}

	enabledResponse := byID[enabled.ID]

	if enabledResponse.ID != enabled.ID ||
		enabledResponse.State != "healthy" ||
		enabledResponse.LatestResult == nil ||
		enabledResponse.LatestResult.ID != published.ID {
		t.Fatal("incorrect persisted enabled check status")
	}

	disabledResponse := byID[disabled.ID]

	if disabledResponse.ID != disabled.ID ||
		disabledResponse.State != "disabled" ||
		disabledResponse.LatestResult != nil {
		t.Fatal("incorrect persisted disabled check status")
	}

	for _, path := range []string{
		enabledPath,
		disabledPath,
	} {
		payload := request(
			http.MethodGet,
			path,
			true,
			http.StatusOK,
		)

		var detail monitoringStatusResponse

		if err := json.Unmarshal(
			payload,
			&detail,
		); err != nil {
			t.Fatal(err)
		}

		expected, exists := byID[detail.ID]

		if !exists {
			t.Fatal("detail returned unrelated monitoring identity")
		}

		expectedJSON, err := json.Marshal(expected)
		if err != nil {
			t.Fatal(err)
		}

		actualJSON, err := json.Marshal(detail)
		if err != nil {
			t.Fatal(err)
		}

		if string(actualJSON) != string(expectedJSON) {
			t.Fatal("persistent list and detail responses differ")
		}
	}

	// A real HTTP server must suppress response
	// bodies for HEAD requests.
	for _, path := range []string{
		monitoringChecksPath,
		enabledPath,
		disabledPath,
	} {
		payload := request(
			http.MethodHead,
			path,
			true,
			http.StatusOK,
		)

		if len(payload) != 0 {
			t.Fatal("HEAD returned a response body")
		}
	}

	request(
		http.MethodGet,
		monitoringChecksPath+
			"/00000000-0000-4000-8000-000000000099",
		true,
		http.StatusNotFound,
	)

	exerciseMonitoringHistoryIntegration(
		t,
		ctx,
		repository,
		enabled,
		disabled,
		published,
		request,
	)

	// Read-only monitoring requests must not renew
	// administrator session activity.
	currentSession, err := sessions.Validate(
		ctx,
		issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if currentSession != originalSession {
		t.Fatal("monitoring requests changed session state")
	}

	// Verify that monitoring queries did not modify
	// either persisted configuration.
	for _, expected := range []monitoring.Check{
		enabled,
		disabled,
	} {
		actual, err := repository.Get(
			ctx,
			expected.ID,
		)
		if err != nil {
			t.Fatal(err)
		}

		if actual != expected {
			t.Fatal("monitoring query modified configuration")
		}
	}

	history, err := repository.ListResults(
		ctx,
		enabled.ID,
		monitoring.HistoryQuery{},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history.Results) != 1 ||
		history.Results[0] != published {
		t.Fatal("monitoring query modified execution history")
	}
}
