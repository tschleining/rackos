package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/auth"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/inventory"
	"github.com/tschleining/rackos/internal/appliance/performance"
	"github.com/tschleining/rackos/internal/appliance/session"
	"github.com/tschleining/rackos/internal/appliance/webconsole"
)

func TestAuthenticatedManagementServerRequiresRepositories(
	t *testing.T,
) {
	server, err := NewAuthenticatedManagementServer(
		"127.0.0.1:8080",
		"0.1.0-test",
		alwaysReady,
		nil,
		nil,
		nil,
		nil,
		nil,
	)

	if !errors.Is(
		err,
		ErrAdministratorRepositoryRequired,
	) {
		t.Fatalf(
			"expected missing administrator repository error, got %v",
			err,
		)
	}

	if server != nil {
		t.Fatal(
			"constructed server without administrator repository",
		)
	}

	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	server, err = NewAuthenticatedManagementServer(
		"127.0.0.1:8080",
		"0.1.0-test",
		alwaysReady,
		nil,
		nil,
		nil,
		admin.NewRepository(db),
		nil,
	)

	if !errors.Is(
		err,
		ErrSessionRepositoryRequired,
	) {
		t.Fatalf(
			"expected missing session repository error, got %v",
			err,
		)
	}

	if server != nil {
		t.Fatal(
			"constructed server without session repository",
		)
	}
}

func TestAuthenticatedManagementServerResourceLimits(
	t *testing.T,
) {
	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	server, err := NewAuthenticatedManagementServer(
		"127.0.0.1:8443",
		"0.1.0-test",
		db.PingContext,
		devices.NewRepository(db),
		performance.NewRepository(db),
		inventory.NewRepository(db),
		admin.NewRepository(db),
		session.NewRepository(db),
	)
	if err != nil {
		t.Fatal(err)
	}

	if server.Addr != "127.0.0.1:8443" {
		t.Fatal("incorrect management address")
	}

	if server.Handler == nil {
		t.Fatal("missing management handler")
	}

	if server.ReadHeaderTimeout != 5*time.Second {
		t.Fatal("incorrect header timeout")
	}

	if server.ReadTimeout != 10*time.Second {
		t.Fatal("incorrect read timeout")
	}

	if server.WriteTimeout != 10*time.Second {
		t.Fatal("incorrect write timeout")
	}

	if server.IdleTimeout != 60*time.Second {
		t.Fatal("incorrect idle timeout")
	}

	if server.MaxHeaderBytes != 1<<20 {
		t.Fatal("incorrect maximum header size")
	}
}

func TestAuthenticatedManagementServerConsoleLifecycle(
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

	const username = "admin"

	// Synthetic credential used only by this
	// isolated test database.
	const password = "violet-orbit-frost-lantern-72"

	passwordBytes := []byte(password)
	defer clear(passwordBytes)

	digest, err := auth.HashPassword(
		ctx,
		username,
		passwordBytes,
	)

	clear(passwordBytes)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(digest.Salt[:])
	defer clear(digest.Hash[:])

	_, err = administrators.CreateInitial(
		ctx,
		username,
		digest,
	)
	if err != nil {
		t.Fatal(err)
	}

	server, err := NewAuthenticatedManagementServer(
		"127.0.0.1:8443",
		"0.1.0-test",
		db.PingContext,
		devices.NewRepository(db),
		performance.NewRepository(db),
		inventory.NewRepository(db),
		administrators,
		sessions,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Supply synthetic console assets so the
	// routing behavior can be tested without
	// requiring a production frontend build.
	assets := fstest.MapFS{
		"index.html": {
			Data: []byte(
				"<!doctype html><html><body>RackOS test console</body></html>",
			),
		},

		"assets/index-abcdefgh.js": {
			Data: []byte(
				"console.log('RackOS test');",
			),
		},
	}

	console, err := webconsole.New(assets)
	if err != nil {
		t.Fatal(err)
	}

	server.Handler = mountWebConsole(
		server.Handler,
		console,
	)

	// Exercise actual TLS transport using
	// the isolated httptest certificate.
	testServer := httptest.NewUnstartedServer(
		server.Handler,
	)

	testServer.TLS = &tls.Config{
		MinVersion: tls.VersionTLS13,
	}

	testServer.StartTLS()
	defer testServer.Close()

	client := testServer.Client()

	client.Timeout = 10 * time.Second

	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	request := func(
		method string,
		path string,
		body string,
		csrf bool,
		acceptHTML bool,
		expected int,
	) (*http.Response, string) {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			testServer.URL+path,
			strings.NewReader(body),
		)
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set(
			"Sec-Fetch-Site",
			"same-origin",
		)

		if acceptHTML {
			req.Header.Set(
				"Accept",
				"text/html",
			)
		} else {
			req.Header.Set(
				"Accept",
				"application/json",
			)
		}

		if method == http.MethodPost {
			req.Header.Set(
				"Origin",
				testServer.URL,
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

		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		data, err := io.ReadAll(response.Body)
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

		return response, string(data)
	}

	// The console shell must remain publicly
	// available so anonymous administrators
	// can access the login interface.
	response, body := request(
		http.MethodGet,
		"/",
		"",
		false,
		true,
		http.StatusOK,
	)

	if !strings.Contains(
		body,
		"RackOS test console",
	) {
		t.Fatal("missing console shell")
	}

	if response.Header.Get(
		"Cache-Control",
	) != "no-store" {
		t.Fatal("missing console cache protection")
	}

	// Direct navigation to a protected
	// frontend route still serves the shell.
	request(
		http.MethodGet,
		"/devices",
		"",
		false,
		true,
		http.StatusOK,
	)

	// Public frontend resources remain
	// available before authentication.
	request(
		http.MethodGet,
		"/assets/index-abcdefgh.js",
		"",
		false,
		false,
		http.StatusOK,
	)

	// Public appliance status endpoints.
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
			false,
			http.StatusOK,
		)
	}

	// Protected management data must not
	// be exposed to anonymous requests.
	for _, path := range []string{
		"/api/v1/devices",
		"/api/v1/devices/summary",
		"/api/v1/auth/session",
		"/api/v1/future",
	} {
		response, _ := request(
			http.MethodGet,
			path,
			"",
			false,
			false,
			http.StatusUnauthorized,
		)

		if response.Header.Get(
			"Cache-Control",
		) != "no-store" {
			t.Fatal(
				"missing management cache protection",
			)
		}
	}

	loginBody := `{"username":"` +
		username +
		`","password":"` +
		password +
		`"}`

	// Login cannot bypass CSRF protection.
	request(
		http.MethodPost,
		"/api/v1/auth/login",
		loginBody,
		false,
		false,
		http.StatusForbidden,
	)

	// Authenticate using real password
	// verification and persistent sessions.
	response, _ = request(
		http.MethodPost,
		"/api/v1/auth/login",
		loginBody,
		true,
		false,
		http.StatusOK,
	)

	var authenticationCookie *http.Cookie

	for _, cookie := range response.Cookies() {
		if cookie.Name == "__Host-rackos_session" {
			authenticationCookie = cookie
			break
		}
	}

	if authenticationCookie == nil {
		t.Fatal(
			"login did not issue authentication cookie",
		)
	}

	if !authenticationCookie.Secure {
		t.Fatal("authentication cookie is not secure")
	}

	if !authenticationCookie.HttpOnly {
		t.Fatal("authentication cookie is not HttpOnly")
	}

	if authenticationCookie.SameSite !=
		http.SameSiteStrictMode {
		t.Fatal("incorrect SameSite cookie policy")
	}

	if authenticationCookie.Path != "/" {
		t.Fatal("incorrect authentication cookie path")
	}

	if authenticationCookie.Domain != "" {
		t.Fatal("unexpected authentication cookie domain")
	}

	// The cookie jar automatically sends
	// the issued authentication cookie.
	request(
		http.MethodGet,
		"/api/v1/auth/session",
		"",
		false,
		false,
		http.StatusOK,
	)

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		false,
		http.StatusOK,
	)

	request(
		http.MethodGet,
		"/api/v1/devices/summary",
		"",
		false,
		false,
		http.StatusOK,
	)

	request(
		http.MethodPost,
		"/api/v1/auth/activity",
		"",
		true,
		false,
		http.StatusOK,
	)

	// Logout must revoke the persistent
	// session and remove the browser cookie.
	request(
		http.MethodPost,
		"/api/v1/auth/logout",
		"",
		true,
		false,
		http.StatusNoContent,
	)

	request(
		http.MethodGet,
		"/api/v1/auth/session",
		"",
		false,
		false,
		http.StatusUnauthorized,
	)

	request(
		http.MethodGet,
		"/api/v1/devices",
		"",
		false,
		false,
		http.StatusUnauthorized,
	)

	// Explicitly replay the old cookie to
	// verify server-side session revocation,
	// rather than relying on cookie removal.
	replay, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		testServer.URL+"/api/v1/devices",
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	replay.AddCookie(authenticationCookie)

	response, err = client.Do(replay)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	if response.StatusCode !=
		http.StatusUnauthorized {
		t.Fatal(
			"revoked authentication cookie was accepted",
		)
	}
}
