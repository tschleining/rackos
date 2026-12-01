package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/pki"
	"github.com/tschleining/rackos/internal/appliance/session"
)

const daemonAuthTestCookieName = "__Host-rackos_session"

func TestDaemonEnforcesManagementAuthentication(
	t *testing.T,
) {
	cfg := newAdministratorTestConfig(t)

	// Monitoring management integration must never
	// initiate outbound monitoring connections.
	cfg.MonitoringAllowedNetworks = ""

	seedDaemonAdministrator(
		t,
		cfg.DataDir,
	)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		45*time.Second,
	)
	defer cancel()

	db, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}

	const deviceID = "e2a104d8-9c72-4b31-8fa2-63001b24c9e8"

	const hostname = "daemon-auth-test.local"

	_, err = devices.NewRepository(db).Create(
		ctx,
		deviceID,
		devices.DeviceInfo{
			Hostname:     hostname,
			OS:           "linux",
			Architecture: "arm64",
			AgentVersion: "0.1.0-test",
		},
	)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	account, err := admin.NewRepository(db).
		Current(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	// Create a session before daemon startup.
	// The startup invalidation must make this
	// token unusable through the live API.
	previousSession, err :=
		session.NewRepository(db).Issue(
			ctx,
			account,
		)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	addresses := make(chan string, 1)

	output := &retentionTestLogWriter{
		onWrite: func(line string) {
			if !strings.Contains(
				line,
				"Management server listening",
			) {
				return
			}

			for _, field := range strings.Fields(line) {
				address, found := strings.CutPrefix(
					field,
					"address=",
				)

				if !found {
					continue
				}

				select {
				case addresses <- address:
				default:
				}

				return
			}
		},
	}

	logger := slog.New(
		slog.NewTextHandler(
			output,
			nil,
		),
	)

	done := make(chan struct{})

	var runErr error

	go func() {
		defer close(done)

		runErr = run(
			ctx,
			cfg,
			logger,
		)
	}()

	defer func() {
		cancel()
		<-done

		if runErr != nil {
			t.Errorf(
				"daemon failed: %v",
				runErr,
			)
		}
	}()

	var address string

	select {
	case address = <-addresses:

	case <-done:
		t.Fatalf(
			"daemon exited during startup: %v",
			runErr,
		)

	case <-ctx.Done():
		t.Fatal(
			"timed out waiting for management startup",
		)
	}

	caPEM, err := os.ReadFile(
		pki.ManagementCAPath(cfg.DataDir),
	)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal(
			"invalid appliance management CA",
		)
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs: roots,

			MinVersion: tls.VersionTLS13,
		},
	}

	defer transport.CloseIdleConnections()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		Transport: transport,
		Jar:       jar,
		Timeout:   10 * time.Second,

		CheckRedirect: func(
			_ *http.Request,
			_ []*http.Request,
		) error {
			return http.ErrUseLastResponse
		},
	}

	origin := "https://" + address

	baseURL, err := url.Parse(origin)
	if err != nil {
		t.Fatal(err)
	}

	request := func(
		method string,
		path string,
		body string,
		csrf bool,
		replayToken string,
		expected int,
	) (*http.Response, []byte) {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			origin+path,
			strings.NewReader(body),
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

		if method == http.MethodPost {
			req.Header.Set(
				"Origin",
				origin,
			)
		}

		if csrf {
			req.Header.Set(
				"X-RackOS-CSRF",
				"1",
			)
		}

		if body != "" {
			req.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		if replayToken != "" {
			req.AddCookie(&http.Cookie{
				Name:  daemonAuthTestCookieName,
				Value: replayToken,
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
				"%s %s: expected HTTP %d, got HTTP %d",
				method,
				path,
				expected,
				response.StatusCode,
			)
		}

		if response.TLS == nil ||
			response.TLS.Version != tls.VersionTLS13 ||
			len(response.TLS.VerifiedChains) == 0 {
			t.Fatal(
				"management response did not use verified TLS 1.3",
			)
		}

		if response.Header.Get(
			"Cache-Control",
		) != "no-store" {
			t.Fatal(
				"missing management cache protection",
			)
		}

		if response.Header.Get(
			"Access-Control-Allow-Origin",
		) != "" {
			t.Fatal(
				"unexpected cross-origin authorization",
			)
		}

		return response, payload
	}

	protectedPaths := []string{
		"/api/v1/monitoring/checks",
		"/api/v1/devices",
		"/api/v1/devices/summary",
		"/api/v1/devices/" + deviceID,
		"/api/v1/devices/" + deviceID + "/inventory",
		"/api/v1/devices/" + deviceID + "/performance/latest",
		"/api/v1/devices/" + deviceID + "/performance/history",
		"/api/v1/auth/session",
		"/api/v1/future",
	}

	// Phase 1: public status endpoints
	// remain accessible without authentication.
	for _, path := range []string{
		"/healthz",
		"/readyz",
		"/api/v1/version",
	} {
		request(
			http.MethodGet,
			path,
			"",
			false,
			"",
			http.StatusOK,
		)
	}

	// Phase 2: all protected management
	// endpoints reject anonymous requests.
	for _, path := range protectedPaths {
		response, payload := request(
			http.MethodGet,
			path,
			"",
			false,
			"",
			http.StatusUnauthorized,
		)

		if strings.Contains(
			string(payload),
			hostname,
		) {
			t.Fatal(
				"anonymous response exposed device data",
			)
		}

		if len(response.Cookies()) != 0 {
			t.Fatal(
				"anonymous response modified authentication cookies",
			)
		}
	}

	// Unknown endpoints must not bypass
	// authentication through unsupported methods.
	request(
		http.MethodPost,
		"/api/v1/future",
		"",
		true,
		"",
		http.StatusUnauthorized,
	)

	// Previously persisted sessions must
	// be invalidated before serving requests.
	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		previousSession.Token(),
		http.StatusUnauthorized,
	)

	// Noncanonical paths must not inherit public
	// authentication exceptions through routing
	// or URL normalization.
	for _, path := range []string{
		"/api/v1/auth/login/",
		"/api/v1/auth//login",
		"/api/v1/auth/./login",
		"/api/v1/auth/%6cogin",
		"/api/v1/%61uth/login",
		"/api/v1/auth/LOGIN",
	} {
		response, _ := request(
			http.MethodPost,
			path,
			`{}`,
			true,
			"",
			http.StatusUnauthorized,
		)

		if response.Header.Get("Location") != "" {
			t.Fatal("noncanonical login path redirected")
		}

		if len(response.Cookies()) != 0 {
			t.Fatal("noncanonical login path modified cookies")
		}
	}

	// Public endpoint exceptions apply only to
	// explicitly permitted paths and methods.
	for _, path := range []string{
		"/api/v1/version/",
		"/api/v1/%76ersion",
		"/healthz/",
		"/readyz/",
	} {
		request(
			http.MethodGet,
			path,
			"",
			false,
			"",
			http.StatusUnauthorized,
		)
	}

	request(
		http.MethodPost,
		"/api/v1/version",
		"",
		true,
		"",
		http.StatusUnauthorized,
	)

	request(
		http.MethodHead,
		"/api/v1/devices",
		"",
		false,
		"",
		http.StatusUnauthorized,
	)

	// Phase 3: administrator login.
	//
	// This synthetic credential matches the
	// isolated seedDaemonAdministrator fixture.
	const password = "violet-orbit-frost-lantern-72"

	loginBody := `{"username":"admin","password":"` +
		password +
		`"}`

	// Login cannot bypass CSRF protection.
	request(
		http.MethodPost,
		"/api/v1/auth/login",
		loginBody,
		false,
		"",
		http.StatusForbidden,
	)

	response, payload := request(
		http.MethodPost,
		"/api/v1/auth/login",
		loginBody,
		true,
		"",
		http.StatusOK,
	)

	cookies := response.Cookies()

	if len(cookies) != 1 {
		t.Fatal(
			"login did not issue exactly one cookie",
		)
	}

	cookie := cookies[0]

	if cookie.Name != daemonAuthTestCookieName ||
		!cookie.Secure ||
		!cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteStrictMode ||
		cookie.Path != "/" ||
		cookie.Domain != "" {
		t.Fatal(
			"incorrect administrator session cookie",
		)
	}

	if cookie.Value == "" {
		t.Fatal(
			"missing administrator session token",
		)
	}

	if strings.Contains(
		string(payload),
		cookie.Value,
	) || strings.Contains(
		string(payload),
		password,
	) {
		t.Fatal(
			"login response exposed authentication secrets",
		)
	}

	storedCookies := jar.Cookies(baseURL)

	if len(storedCookies) != 1 ||
		storedCookies[0].Name != daemonAuthTestCookieName ||
		storedCookies[0].Value != cookie.Value {
		t.Fatal(
			"client did not retain session cookie",
		)
	}

	// Phase 4: authenticated management
	// requests return actual persisted data.
	_, payload = request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		"",
		http.StatusOK,
	)

	if !strings.Contains(
		string(payload),
		hostname,
	) {
		t.Fatal(
			"authenticated device list missing registered device",
		)
	}

	for _, path := range []string{
		"/api/v1/devices/summary",
		"/api/v1/devices/" + deviceID,
	} {
		request(
			http.MethodGet,
			path,
			"",
			false,
			"",
			http.StatusOK,
		)
	}

	// Native monitoring is available through the
	// authenticated production management server.
	_, monitoringPayload := request(
		http.MethodGet,
		"/api/v1/monitoring/checks",
		"",
		false,
		"",
		http.StatusOK,
	)

	var monitoringList struct {
		Checks []json.RawMessage `json:"checks"`
		Total  int               `json:"total"`
	}

	if err := json.Unmarshal(
		monitoringPayload,
		&monitoringList,
	); err != nil {
		t.Fatal(err)
	}

	if monitoringList.Checks == nil ||
		len(monitoringList.Checks) != 0 ||
		monitoringList.Total != 0 {
		t.Fatal("incorrect initial daemon monitoring list")
	}

	// Exercise the complete production monitoring API
	// using the authenticated appliance connection.
	exerciseDaemonMonitoringManagement(
		t,
		ctx,
		client,
		origin,
		cookie.Value,
		previousSession.Token(),
		cfg.DataDir,
		account.ID,
	)

	// Unregistered API routes remain
	// ordinary HTTP errors after authentication.
	request(
		http.MethodGet,
		"/api/v1/future",
		"",
		false,
		"",
		http.StatusNotFound,
	)

	type publicSession struct {
		AdministratorID string    `json:"administrator_id"`
		CreatedAt       time.Time `json:"created_at"`
		LastActivityAt  time.Time `json:"last_activity_at"`
		ExpiresAt       time.Time `json:"expires_at"`
		IdleExpiresAt   time.Time `json:"idle_expires_at"`
	}

	readSession := func(
		payload []byte,
	) publicSession {
		t.Helper()

		var result publicSession

		if err := json.Unmarshal(
			payload,
			&result,
		); err != nil {
			t.Fatal(err)
		}

		if result.AdministratorID != account.ID {
			t.Fatal(
				"incorrect authenticated administrator",
			)
		}

		return result
	}

	// A valid administrator session must never
	// override local management security checks.
	securityClient := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,

		CheckRedirect: client.CheckRedirect,
	}

	validCookieHeader :=
		daemonAuthTestCookieName + "=" + cookie.Value

	securityCases := []struct {
		name      string
		host      string
		origin    string
		fetchSite string
		cookies   []string
		expected  int
	}{
		{
			name:     "valid session control",
			cookies:  []string{validCookieHeader},
			expected: http.StatusOK,
		},
		{
			name:     "foreign origin",
			origin:   "https://example.com",
			cookies:  []string{validCookieHeader},
			expected: http.StatusForbidden,
		},
		{
			name:     "incorrect origin scheme",
			origin:   "http://" + address,
			cookies:  []string{validCookieHeader},
			expected: http.StatusForbidden,
		},
		{
			name:      "cross-site fetch metadata",
			fetchSite: "cross-site",
			cookies:   []string{validCookieHeader},
			expected:  http.StatusForbidden,
		},
		{
			name:      "same-site different origin",
			fetchSite: "same-site",
			cookies:   []string{validCookieHeader},
			expected:  http.StatusForbidden,
		},
		{
			name:     "incorrect host",
			host:     "localhost:" + baseURL.Port(),
			cookies:  []string{validCookieHeader},
			expected: http.StatusForbidden,
		},
		{
			name: "duplicate session cookies",
			cookies: []string{
				validCookieHeader + "; " + validCookieHeader,
			},
			expected: http.StatusUnauthorized,
		},
		{
			name: "duplicate cookie headers",
			cookies: []string{
				validCookieHeader,
				validCookieHeader,
			},
			expected: http.StatusUnauthorized,
		},
		{
			name: "malformed session token",
			cookies: []string{
				daemonAuthTestCookieName + "=invalid-token",
			},
			expected: http.StatusUnauthorized,
		},
		{
			name: "quoted session token",
			cookies: []string{
				daemonAuthTestCookieName + `="` + cookie.Value + `"`,
			},
			expected: http.StatusUnauthorized,
		},
		{
			name: "unrelated cookie",
			cookies: []string{
				"unrelated=value",
			},
			expected: http.StatusUnauthorized,
		},
	}

	for _, tc := range securityCases {
		req, err := http.NewRequestWithContext(
			ctx,
			http.MethodGet,
			origin+"/api/v1/devices",
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Accept", "application/json")

		if tc.host != "" {
			req.Host = tc.host
		}

		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}

		if tc.fetchSite != "" {
			req.Header.Set(
				"Sec-Fetch-Site",
				tc.fetchSite,
			)
		}

		for _, header := range tc.cookies {
			req.Header.Add("Cookie", header)
		}

		response, err := securityClient.Do(req)
		if err != nil {
			t.Fatalf(
				"%s: request failed: %v",
				tc.name,
				err,
			)
		}

		payload, readErr := io.ReadAll(response.Body)
		response.Body.Close()

		if readErr != nil {
			t.Fatal(readErr)
		}

		if response.StatusCode != tc.expected {
			t.Fatalf(
				"%s: expected HTTP %d, got HTTP %d",
				tc.name,
				tc.expected,
				response.StatusCode,
			)
		}

		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf(
				"%s: missing cache protection",
				tc.name,
			)
		}

		if len(response.Cookies()) != 0 {
			t.Fatalf(
				"%s: unexpected cookie modification",
				tc.name,
			)
		}

		if response.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf(
				"%s: unexpected CORS authorization",
				tc.name,
			)
		}

		if tc.expected != http.StatusOK &&
			strings.Contains(string(payload), hostname) {
			t.Fatalf(
				"%s: rejected request exposed device data",
				tc.name,
			)
		}
	}

	// Phase 5: read-only session inspection.
	_, payload = request(
		http.MethodGet,
		"/api/v1/auth/session",
		"",
		false,
		"",
		http.StatusOK,
	)

	original := readSession(payload)

	if original.ExpiresAt.Sub(
		original.CreatedAt,
	) != session.AbsoluteLifetime {
		t.Fatal(
			"incorrect absolute session lifetime",
		)
	}

	if original.IdleExpiresAt.Sub(
		original.LastActivityAt,
	) != session.IdleTimeout {
		t.Fatal(
			"incorrect initial session idle timeout",
		)
	}

	// Management polling must not
	// extend the inactivity deadline.
	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		"",
		http.StatusOK,
	)

	_, payload = request(
		http.MethodGet,
		"/api/v1/auth/session",
		"",
		false,
		"",
		http.StatusOK,
	)

	if current := readSession(payload); current != original {
		t.Fatal(
			"read-only management requests modified session state",
		)
	}

	// Ensure activity occurs after the original
	// millisecond-resolution timestamp.
	for time.Now().UnixMilli() <=
		original.LastActivityAt.UnixMilli() {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())

		case <-time.After(time.Millisecond):
		}
	}

	// Phase 6: explicit activity renewal.
	response, payload = request(
		http.MethodPost,
		"/api/v1/auth/activity",
		"",
		true,
		"",
		http.StatusOK,
	)

	renewed := readSession(payload)

	if !renewed.LastActivityAt.After(
		original.LastActivityAt,
	) {
		t.Fatal(
			"administrator activity was not renewed",
		)
	}

	if !renewed.ExpiresAt.Equal(
		original.ExpiresAt,
	) {
		t.Fatal(
			"activity extended absolute expiration",
		)
	}

	if !renewed.CreatedAt.Equal(
		original.CreatedAt,
	) {
		t.Fatal(
			"activity replaced session creation time",
		)
	}

	if len(response.Cookies()) != 0 {
		t.Fatal(
			"activity renewal replaced session cookie",
		)
	}

	// Phase 7: logout must enforce CSRF
	// protection and revoke persistent state.
	request(
		http.MethodPost,
		"/api/v1/auth/logout",
		"",
		false,
		"",
		http.StatusForbidden,
	)

	response, payload = request(
		http.MethodPost,
		"/api/v1/auth/logout",
		"",
		true,
		"",
		http.StatusNoContent,
	)

	if len(payload) != 0 {
		t.Fatal(
			"logout returned an unexpected response body",
		)
	}

	if len(jar.Cookies(baseURL)) != 0 {
		t.Fatal(
			"logout did not remove session cookie",
		)
	}

	// Phase 8: management access is
	// protected again after logout.
	for _, path := range protectedPaths {
		request(
			http.MethodGet,
			path,
			"",
			false,
			"",
			http.StatusUnauthorized,
		)
	}

	// Replaying the previous cookie must fail
	// even though its value was once valid.
	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		cookie.Value,
		http.StatusUnauthorized,
	)

	request(
		http.MethodPost,
		"/api/v1/auth/activity",
		"",
		true,
		cookie.Value,
		http.StatusUnauthorized,
	)

	// A revoked administrator session must not
	// authorize monitoring configuration creation.
	request(
		http.MethodPost,
		daemonMonitoringChecksPath,
		daemonMonitoringCreatePayload,
		true,
		cookie.Value,
		http.StatusUnauthorized,
	)

	// Public status remains available.
	request(
		http.MethodGet,
		"/healthz",
		"",
		false,
		"",
		http.StatusOK,
	)

	// Verify that startup invalidation and
	// logout affected the persisted database.
	inspectionDB, err := database.OpenExisting(
		ctx,
		cfg.DataDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer inspectionDB.Close()

	assertDaemonSessionCount(
		t,
		inspectionDB,
		0,
	)
	// Phase 9: persistent authentication failure modes.
	//
	// Use the isolated inspection database to
	// simulate storage failures without modifying
	// production repository behavior.
	failureRepository :=
		session.NewRepository(inspectionDB)

	failureSession, err :=
		failureRepository.Issue(ctx, account)
	if err != nil {
		t.Fatal(err)
	}

	failureToken := failureSession.Token()

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		failureToken,
		http.StatusOK,
	)

	// Force logout audit recording to fail.
	// Session deletion must roll back.
	_, err = inspectionDB.ExecContext(ctx, `
	CREATE TRIGGER test_reject_daemon_logout_audit
	BEFORE INSERT ON audit_events
	WHEN NEW.event_type = 'auth.logout'
	BEGIN
		SELECT RAISE(
			ABORT,
			'private-daemon-logout-error'
		);
	END
`)
	if err != nil {
		t.Fatal(err)
	}

	response, payload = request(
		http.MethodPost,
		"/api/v1/auth/logout",
		"",
		true,
		failureToken,
		http.StatusServiceUnavailable,
	)

	if len(response.Cookies()) != 0 {
		t.Fatal("failed logout modified session cookie")
	}

	if strings.Contains(
		string(payload),
		"private-daemon-logout-error",
	) {
		t.Fatal("logout exposed internal database error")
	}

	// The failed transaction must preserve the
	// original session rather than partially revoke it.
	assertDaemonSessionCount(
		t,
		inspectionDB,
		1,
	)

	request(
		http.MethodGet,
		"/api/v1/auth/session",
		"",
		false,
		failureToken,
		http.StatusOK,
	)

	_, err = inspectionDB.ExecContext(ctx, `
	DROP TRIGGER test_reject_daemon_logout_audit
`)
	if err != nil {
		t.Fatal(err)
	}

	// Logout must recover after the underlying
	// storage failure has been resolved.
	request(
		http.MethodPost,
		"/api/v1/auth/logout",
		"",
		true,
		failureToken,
		http.StatusNoContent,
	)

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		failureToken,
		http.StatusUnauthorized,
	)

	assertDaemonSessionCount(
		t,
		inspectionDB,
		0,
	)

	// Phase 10: session validation infrastructure failure.
	unavailableSession, err :=
		failureRepository.Issue(ctx, account)
	if err != nil {
		t.Fatal(err)
	}

	unavailableToken := unavailableSession.Token()

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		unavailableToken,
		http.StatusOK,
	)

	// Temporarily make the session table unavailable.
	// This is intentionally confined to the disposable
	// integration test database.
	_, err = inspectionDB.ExecContext(ctx, `
	ALTER TABLE administrator_sessions
	RENAME TO test_unavailable_administrator_sessions
`)
	if err != nil {
		t.Fatal(err)
	}

	response, payload = request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		unavailableToken,
		http.StatusServiceUnavailable,
	)

	if len(response.Cookies()) != 0 {
		t.Fatal("validation failure modified session cookie")
	}

	if strings.Contains(
		string(payload),
		"administrator_sessions",
	) {
		t.Fatal("validation failure exposed storage details")
	}

	if strings.Contains(
		string(payload),
		hostname,
	) {
		t.Fatal("validation failure exposed device data")
	}

	// Liveness does not require successful
	// administrator session validation.
	request(
		http.MethodGet,
		"/healthz",
		"",
		false,
		"",
		http.StatusOK,
	)

	// Restore normal session storage.
	_, err = inspectionDB.ExecContext(ctx, `
	ALTER TABLE test_unavailable_administrator_sessions
	RENAME TO administrator_sessions
`)
	if err != nil {
		t.Fatal(err)
	}

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		unavailableToken,
		http.StatusOK,
	)
	// Phase 11: an inactive administrator must
	// immediately lose management access.
	_, err = inspectionDB.ExecContext(ctx, `
	UPDATE administrators
	SET disabled_at = updated_at
	WHERE id = ?
`, account.ID)
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range protectedPaths {
		request(
			http.MethodGet,
			path,
			"",
			false,
			unavailableToken,
			http.StatusUnauthorized,
		)
	}

	// Activity cannot restore access for an
	// inactive administrator.
	request(
		http.MethodPost,
		"/api/v1/auth/activity",
		"",
		true,
		unavailableToken,
		http.StatusUnauthorized,
	)

	// A disabled account cannot establish a
	// new administrator session.
	response, _ = request(
		http.MethodPost,
		"/api/v1/auth/login",
		loginBody,
		true,
		"",
		http.StatusUnauthorized,
	)

	if len(response.Cookies()) != 0 {
		t.Fatal("inactive administrator received a cookie")
	}

	// Remove invalid sessions using the existing
	// repository cleanup implementation.
	if _, err := failureRepository.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}

	assertDaemonSessionCount(
		t,
		inspectionDB,
		0,
	)
}
