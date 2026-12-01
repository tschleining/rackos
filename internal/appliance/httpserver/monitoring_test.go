package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type monitoringHTTPTestReader struct {
	statuses []monitoring.CheckStatus
	status   monitoring.CheckStatus
	history  monitoring.HistoryPage

	listErr    error
	getErr     error
	historyErr error

	listCalls    int
	getCalls     int
	historyCalls int

	requestedID    string
	requestedQuery monitoring.HistoryQuery

	requestContext context.Context

	deadline      time.Time
	deadlineFound bool
}

func (r *monitoringHTTPTestReader) captureContext(
	ctx context.Context,
) {
	r.requestContext = ctx

	r.deadline, r.deadlineFound =
		ctx.Deadline()
}

func (r *monitoringHTTPTestReader) ListStatuses(
	ctx context.Context,
) ([]monitoring.CheckStatus, error) {
	r.listCalls++

	r.captureContext(ctx)

	return r.statuses, r.listErr
}

func (r *monitoringHTTPTestReader) GetStatus(
	ctx context.Context,
	id string,
) (monitoring.CheckStatus, error) {
	r.getCalls++
	r.requestedID = id

	r.captureContext(ctx)

	return r.status, r.getErr
}

var _ MonitoringReader = (*monitoringHTTPTestReader)(nil)

func testMonitoringHTTPSessionStore() *authSessionTestStore {
	now := time.Now().UTC().
		Truncate(time.Millisecond)

	return &authSessionTestStore{
		current: session.Session{
			ID: "0123456789abcdef0123456789abcdef",

			AdministratorID: "12345678-1234-4000-8000-123456789abc",

			PasswordChangedAt: now,
			CreatedAt:         now,
			LastActivityAt:    now,

			ExpiresAt: now.Add(
				session.AbsoluteLifetime,
			),
		},
	}
}

func testMonitoringHTTPHandler(
	repository MonitoringReader,
	store AdministratorSessionStore,
) http.Handler {
	return NewAuthenticatedManagementHandlerWithMonitoring(
		"0.1.0-test",
		alwaysReady,
		testManagementDeviceReader(),
		nil,
		nil,
		nil,
		store,
		nil,
		repository,
	)
}

func addMonitoringHTTPTestCookie(
	request *http.Request,
) {
	request.AddCookie(
		&http.Cookie{
			Name: sessionCookieName,

			Value: base64.RawURLEncoding.EncodeToString(
				make([]byte, session.TokenSize),
			),
		},
	)
}

func TestMonitoringHTTPAccessPolicy(
	t *testing.T,
) {
	detailPath := monitoringChecksPath +
		"/" + testMonitoringResponseCheckID

	tests := []struct {
		name     string
		method   string
		path     string
		scheme   string
		noCookie bool
		origin   string
		host     string
		fetch    string

		authErr error

		expected int
		list     int
		get      int
		auth     int
		allow    string
	}{
		{
			name:     "authenticated list",
			path:     monitoringChecksPath,
			expected: http.StatusOK,
			list:     1,
			auth:     1,
		},
		{
			name:     "authenticated detail",
			path:     detailPath,
			expected: http.StatusOK,
			get:      1,
			auth:     1,
		},
		{
			name:     "authenticated HEAD list",
			method:   http.MethodHead,
			path:     monitoringChecksPath,
			expected: http.StatusOK,
			list:     1,
			auth:     1,
		},
		{
			name:     "authenticated HEAD detail",
			method:   http.MethodHead,
			path:     detailPath,
			expected: http.StatusOK,
			get:      1,
			auth:     1,
		},
		{
			name:     "anonymous list",
			path:     monitoringChecksPath,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "anonymous detail",
			path:     detailPath,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "anonymous HEAD",
			method:   http.MethodHead,
			path:     detailPath,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "anonymous mutation",
			method:   http.MethodPost,
			path:     monitoringChecksPath,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "invalid session",
			path:     monitoringChecksPath,
			authErr:  session.ErrInvalidSession,
			expected: http.StatusUnauthorized,
			auth:     1,
		},
		{
			name:     "authentication failure",
			path:     monitoringChecksPath,
			authErr:  errors.New("private-auth-error"),
			expected: http.StatusServiceUnavailable,
			auth:     1,
		},
		{
			name:     "plaintext request",
			path:     monitoringChecksPath,
			scheme:   "http",
			expected: http.StatusForbidden,
		},
		{
			name:     "foreign origin",
			path:     monitoringChecksPath,
			origin:   "https://example.com",
			expected: http.StatusForbidden,
		},
		{
			name:     "foreign host",
			path:     monitoringChecksPath,
			host:     "example.com",
			expected: http.StatusForbidden,
		},
		{
			name:     "cross-site fetch",
			path:     detailPath,
			fetch:    "cross-site",
			expected: http.StatusForbidden,
		},
		{
			name:     "POST list unsupported",
			method:   http.MethodPost,
			path:     monitoringChecksPath,
			expected: http.StatusMethodNotAllowed,
			auth:     1,
			allow:    "GET, HEAD",
		},
		{
			name:     "PUT detail unsupported",
			method:   http.MethodPut,
			path:     detailPath,
			expected: http.StatusMethodNotAllowed,
			auth:     1,
			allow:    "GET, HEAD",
		},
		{
			name:     "DELETE detail unsupported",
			method:   http.MethodDelete,
			path:     detailPath,
			expected: http.StatusMethodNotAllowed,
			auth:     1,
			allow:    "GET, HEAD",
		},
		{
			name:     "OPTIONS unsupported",
			method:   http.MethodOptions,
			path:     monitoringChecksPath,
			expected: http.StatusMethodNotAllowed,
			auth:     1,
			allow:    "GET, HEAD",
		},
		{
			name:     "anonymous encoded path",
			path:     "/api/v1/monitoring/%63hecks",
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "authenticated encoded path",
			path:     "/api/v1/monitoring/%63hecks",
			expected: http.StatusBadRequest,
			auth:     1,
		},
		{
			name:     "existing public health route",
			path:     "/healthz",
			noCookie: true,
			expected: http.StatusOK,
		},
		{
			name:     "existing device route",
			path:     "/api/v1/devices",
			expected: http.StatusOK,
			auth:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			repository := &monitoringHTTPTestReader{
				statuses: []monitoring.CheckStatus{
					status,
				},
				status: status,
			}

			store := testMonitoringHTTPSessionStore()
			store.err = tt.authErr

			handler := testMonitoringHTTPHandler(
				repository,
				store,
			)

			method := tt.method
			if method == "" {
				method = http.MethodGet
			}

			scheme := tt.scheme
			if scheme == "" {
				scheme = "https"
			}

			request := httptest.NewRequest(
				method,
				scheme+"://127.0.0.1:8443"+
					tt.path,
				nil,
			)

			if !tt.noCookie {
				addMonitoringHTTPTestCookie(
					request,
				)
			}

			if tt.origin != "" {
				request.Header.Set(
					"Origin",
					tt.origin,
				)
			}

			if tt.host != "" {
				request.Host = tt.host
			}

			if tt.fetch != "" {
				request.Header.Set(
					"Sec-Fetch-Site",
					tt.fetch,
				)
			}

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != tt.expected {
				t.Fatalf(
					"expected HTTP %d, got %d: %s",
					tt.expected,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if repository.listCalls != tt.list ||
				repository.getCalls != tt.get {
				t.Fatal("unexpected monitoring repository access")
			}

			if store.calls != tt.auth {
				t.Fatalf(
					"expected %d session validations, got %d",
					tt.auth,
					store.calls,
				)
			}

			if recorder.Header().Get(
				"Allow",
			) != tt.allow {
				t.Fatal("incorrect Allow header")
			}

			if recorder.Header().Get(
				"Cache-Control",
			) != "no-store" {
				t.Fatal("missing cache protection")
			}

			if recorder.Header().Get(
				"Set-Cookie",
			) != "" {
				t.Fatal("monitoring request modified cookie")
			}

			if recorder.Header().Get(
				"Access-Control-Allow-Origin",
			) != "" {
				t.Fatal("unexpected CORS authorization")
			}

			if strings.Contains(
				recorder.Body.String(),
				"private-auth-error",
			) {
				t.Fatal("authentication diagnostics were exposed")
			}
		})
	}
}

func TestMonitoringHTTPResponses(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	repository := &monitoringHTTPTestReader{
		statuses: []monitoring.CheckStatus{
			status,
		},
		status: status,
	}

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()

		req := httptest.NewRequest(
			http.MethodGet,
			"https://127.0.0.1:8443"+path,
			nil,
		)

		addMonitoringHTTPTestCookie(req)

		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusOK {
			t.Fatalf(
				"unexpected response: %d %s",
				recorder.Code,
				recorder.Body.String(),
			)
		}

		if recorder.Header().Get(
			"Content-Type",
		) != "application/json; charset=utf-8" {
			t.Fatal("incorrect response media type")
		}

		return recorder
	}

	recorder := request(
		monitoringChecksPath,
	)

	var list monitoringListResponse

	if err := json.Unmarshal(
		recorder.Body.Bytes(),
		&list,
	); err != nil {
		t.Fatal(err)
	}

	if list.Total != 1 ||
		len(list.Checks) != 1 {
		t.Fatal("incorrect monitoring list response")
	}

	if list.Checks[0].ID != status.Check.ID ||
		list.Checks[0].State != "healthy" ||
		list.Checks[0].LatestResult == nil ||
		list.Checks[0].LatestResult.Sequence != "42" {
		t.Fatal("incorrect monitoring list record")
	}

	recorder = request(
		monitoringChecksPath + "/" + status.Check.ID,
	)

	var detail monitoringStatusResponse

	if err := json.Unmarshal(
		recorder.Body.Bytes(),
		&detail,
	); err != nil {
		t.Fatal(err)
	}

	if detail.ID != status.Check.ID ||
		detail.Revision != "3" ||
		detail.State != "healthy" ||
		detail.LatestResult == nil {
		t.Fatal("incorrect monitoring detail response")
	}

	if repository.requestedID != status.Check.ID {
		t.Fatal("incorrect repository resource identity")
	}

	listJSON, err := json.Marshal(list.Checks[0])
	if err != nil {
		t.Fatal(err)
	}

	detailJSON, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}

	if string(listJSON) != string(detailJSON) {
		t.Fatal("list and detail representations differ")
	}

	repository.statuses = nil

	recorder = request(monitoringChecksPath)

	if strings.TrimSpace(
		recorder.Body.String(),
	) != `{"checks":[],"total":0}` {
		t.Fatal("incorrect empty monitoring list")
	}
}

func TestMonitoringHTTPInvalidQueries(
	t *testing.T,
) {
	detail := monitoringChecksPath +
		"/" + testMonitoringResponseCheckID

	tests := []struct {
		path    string
		message string
	}{
		{
			monitoringChecksPath + "?limit=10",
			"invalid monitoring query",
		},
		{
			monitoringChecksPath + "?",
			"invalid monitoring query",
		},
		{
			monitoringChecksPath + "?state=healthy",
			"invalid monitoring query",
		},
		{
			detail + "?refresh=true",
			"invalid monitoring query",
		},
		{
			detail + "?",
			"invalid monitoring query",
		},
		{
			monitoringChecksPath + "/invalid",
			"invalid monitoring check ID",
		},
		{
			monitoringChecksPath +
				"/AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
			"invalid monitoring check ID",
		},
		{
			monitoringChecksPath +
				"/00000000-0000-1000-8000-000000000001",
			"invalid monitoring check ID",
		},
		{
			monitoringChecksPath +
				"/%65" + testMonitoringResponseCheckID[1:],
			"invalid monitoring query",
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			repository := &monitoringHTTPTestReader{}

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := httptest.NewRequest(
				http.MethodGet,
				"https://127.0.0.1:8443"+
					tt.path,
				nil,
			)

			addMonitoringHTTPTestCookie(request)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf(
					"expected HTTP 400, got %d",
					recorder.Code,
				)
			}

			expected := `{"error":"` +
				tt.message + `"}`

			if strings.TrimSpace(
				recorder.Body.String(),
			) != expected {
				t.Fatal("incorrect validation response")
			}

			if repository.listCalls != 0 ||
				repository.getCalls != 0 {
				t.Fatal("invalid query reached repository")
			}
		})
	}
}

func TestMonitoringHTTPErrors(
	t *testing.T,
) {
	detail := monitoringChecksPath +
		"/" + testMonitoringResponseCheckID

	internalErr := errors.New(
		"private-monitoring-database-error",
	)

	tests := []struct {
		name   string
		path   string
		change func(*monitoringHTTPTestReader)

		expected int
		message  string
	}{
		{
			name: "missing check",
			path: detail,
			change: func(r *monitoringHTTPTestReader) {
				r.getErr = monitoring.ErrCheckNotFound
			},
			expected: http.StatusNotFound,
			message:  "monitoring check not found",
		},
		{
			name: "repository identity rejection",
			path: detail,
			change: func(r *monitoringHTTPTestReader) {
				r.getErr = monitoring.ErrInvalidCheckID
			},
			expected: http.StatusBadRequest,
			message:  "invalid monitoring check ID",
		},
		{
			name: "list repository failure",
			path: monitoringChecksPath,
			change: func(r *monitoringHTTPTestReader) {
				r.listErr = internalErr
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "detail repository failure",
			path: detail,
			change: func(r *monitoringHTTPTestReader) {
				r.getErr = internalErr
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "invalid stored list response",
			path: monitoringChecksPath,
			change: func(r *monitoringHTTPTestReader) {
				r.statuses = append(
					r.statuses,
					monitoring.CheckStatus{},
				)
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "incorrect resource identity",
			path: detail,
			change: func(r *monitoringHTTPTestReader) {
				r.status.Check.ID =
					testMonitoringResponseOtherID
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "invalid detail response",
			path: detail,
			change: func(r *monitoringHTTPTestReader) {
				r.status.Check.Revision = 0
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			repository := &monitoringHTTPTestReader{
				statuses: []monitoring.CheckStatus{
					status,
				},
				status: status,
			}

			tt.change(repository)

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := httptest.NewRequest(
				http.MethodGet,
				"https://127.0.0.1:8443"+
					tt.path,
				nil,
			)

			addMonitoringHTTPTestCookie(request)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != tt.expected {
				t.Fatalf(
					"expected HTTP %d, got %d",
					tt.expected,
					recorder.Code,
				)
			}

			expected := `{"error":"` +
				tt.message + `"}`

			if strings.TrimSpace(
				recorder.Body.String(),
			) != expected {
				t.Fatal("incorrect or unsanitized error response")
			}
		})
	}
}

func TestMonitoringHTTPRequestContext(
	t *testing.T,
) {
	paths := []string{
		monitoringChecksPath,
		monitoringChecksPath +
			"/" + testMonitoringResponseCheckID,
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			repository := &monitoringHTTPTestReader{
				status: status,
			}

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			type requestContextKey struct{}

			parent := context.WithValue(
				context.Background(),
				requestContextKey{},
				"monitoring-request",
			)

			request := httptest.NewRequest(
				http.MethodGet,
				"https://127.0.0.1:8443"+path,
				nil,
			).WithContext(parent)

			addMonitoringHTTPTestCookie(request)

			recorder := httptest.NewRecorder()

			startedAt := time.Now()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != http.StatusOK {
				t.Fatal("monitoring request failed")
			}

			if !repository.deadlineFound {
				t.Fatal("missing repository operation deadline")
			}

			if repository.deadline.After(
				time.Now().Add(
					monitoringRequestTimeout,
				),
			) ||
				!repository.deadline.After(startedAt) {
				t.Fatal("incorrect monitoring operation deadline")
			}

			if repository.requestContext.Value(
				requestContextKey{},
			) != "monitoring-request" {
				t.Fatal("request context was not propagated")
			}

			if !errors.Is(
				repository.requestContext.Err(),
				context.Canceled,
			) {
				t.Fatal("repository context was not released")
			}
		})
	}
}

func TestMonitoringHTTPOptionalRepository(
	t *testing.T,
) {
	handler :=
		NewAuthenticatedManagementHandlerWithEnrollment(
			"0.1.0-test",
			alwaysReady,
			testManagementDeviceReader(),
			nil,
			nil,
			nil,
			testMonitoringHTTPSessionStore(),
			nil,
		)

	for _, authenticated := range []bool{
		false,
		true,
	} {
		request := httptest.NewRequest(
			http.MethodGet,
			"https://127.0.0.1:8443"+
				monitoringChecksPath,
			nil,
		)

		expected := http.StatusUnauthorized

		if authenticated {
			addMonitoringHTTPTestCookie(request)

			expected = http.StatusNotFound
		}

		recorder := httptest.NewRecorder()

		handler.ServeHTTP(
			recorder,
			request,
		)

		if recorder.Code != expected {
			t.Fatalf(
				"expected HTTP %d, got %d",
				expected,
				recorder.Code,
			)
		}
	}
}

func (r *monitoringHTTPTestReader) ListResults(
	ctx context.Context,
	id string,
	query monitoring.HistoryQuery,
) (monitoring.HistoryPage, error) {
	r.historyCalls++

	r.requestedID = id
	r.requestedQuery = query

	r.captureContext(ctx)

	return r.history, r.historyErr
}
