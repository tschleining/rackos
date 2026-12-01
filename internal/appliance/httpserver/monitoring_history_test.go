package httpserver

import (
	"context"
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

func testMonitoringHistoryPath() string {
	return monitoringChecksPath +
		"/" + testMonitoringResponseCheckID +
		"/history"
}

func TestMonitoringHTTPHistoryAccessPolicy(
	t *testing.T,
) {
	tests := []struct {
		name     string
		method   string
		scheme   string
		noCookie bool
		origin   string
		host     string
		fetch    string
		authErr  error

		expected int
		calls    int
		allow    string
	}{
		{
			name:     "authenticated GET",
			expected: http.StatusOK,
			calls:    1,
		},
		{
			name:     "authenticated HEAD",
			method:   http.MethodHead,
			expected: http.StatusOK,
			calls:    1,
		},
		{
			name:     "anonymous GET",
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "anonymous HEAD",
			method:   http.MethodHead,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "anonymous POST",
			method:   http.MethodPost,
			noCookie: true,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "invalid session",
			authErr:  session.ErrInvalidSession,
			expected: http.StatusUnauthorized,
		},
		{
			name:     "authentication unavailable",
			authErr:  errors.New("private-auth-error"),
			expected: http.StatusServiceUnavailable,
		},
		{
			name:     "plaintext request",
			scheme:   "http",
			expected: http.StatusForbidden,
		},
		{
			name:     "foreign origin",
			origin:   "https://example.com",
			expected: http.StatusForbidden,
		},
		{
			name:     "foreign host",
			host:     "example.com",
			expected: http.StatusForbidden,
		},
		{
			name:     "cross-site request",
			fetch:    "cross-site",
			expected: http.StatusForbidden,
		},
		{
			name:     "POST unsupported",
			method:   http.MethodPost,
			expected: http.StatusMethodNotAllowed,
			allow:    "GET, HEAD",
		},
		{
			name:     "PUT unsupported",
			method:   http.MethodPut,
			expected: http.StatusMethodNotAllowed,
			allow:    "GET, HEAD",
		},
		{
			name:     "DELETE unsupported",
			method:   http.MethodDelete,
			expected: http.StatusMethodNotAllowed,
			allow:    "GET, HEAD",
		},
		{
			name:     "OPTIONS unsupported",
			method:   http.MethodOptions,
			expected: http.StatusMethodNotAllowed,
			allow:    "GET, HEAD",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &monitoringHTTPTestReader{}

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
					testMonitoringHistoryPath(),
				nil,
			)

			if !tt.noCookie {
				addMonitoringHTTPTestCookie(request)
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

			if repository.historyCalls != tt.calls ||
				repository.listCalls != 0 ||
				repository.getCalls != 0 {
				t.Fatal("unexpected repository access")
			}

			if recorder.Header().Get("Allow") != tt.allow {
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
				t.Fatal("history request modified cookie")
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
				t.Fatal("authentication error was exposed")
			}
		})
	}
}

func TestMonitoringHTTPHistoryResponses(
	t *testing.T,
) {
	results := testMonitoringHistoryResults()

	repository := &monitoringHTTPTestReader{
		history: monitoring.HistoryPage{
			Results:    results,
			NextCursor: results[1].Sequence,
		},
	}

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	request := func(
		query string,
	) monitoringHistoryResponse {
		t.Helper()

		req := httptest.NewRequest(
			http.MethodGet,
			"https://127.0.0.1:8443"+
				testMonitoringHistoryPath()+query,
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

		var response monitoringHistoryResponse

		if err := json.Unmarshal(
			recorder.Body.Bytes(),
			&response,
		); err != nil {
			t.Fatal(err)
		}

		if response.Results == nil {
			t.Fatal("history results were null")
		}

		return response
	}

	first := request("?limit=2")

	if len(first.Results) != 2 ||
		first.NextCursor == nil {
		t.Fatal("incorrect first history page")
	}

	if first.Results[0].Sequence != "42" ||
		first.Results[1].Sequence != "41" {
		t.Fatal("incorrect result ordering")
	}

	if repository.requestedID !=
		testMonitoringResponseCheckID {
		t.Fatal("incorrect history resource identity")
	}

	if repository.requestedQuery != (monitoring.HistoryQuery{
		Limit: 2,
	}) {
		t.Fatal("incorrect initial repository query")
	}

	older := results[1]
	older.ID = "00000000-0000-4000-8000-000000000003"
	older.Sequence = 40

	repository.history = monitoring.HistoryPage{
		Results: []monitoring.Result{
			older,
		},
	}

	next := request(
		"?limit=1&cursor=" + *first.NextCursor,
	)

	if len(next.Results) != 1 ||
		next.Results[0].Sequence != "40" ||
		next.NextCursor != nil {
		t.Fatal("incorrect continuation page")
	}

	if repository.requestedQuery != (monitoring.HistoryQuery{
		Limit:          1,
		BeforeSequence: 41,
	}) {
		t.Fatal("incorrect continuation query")
	}

	repository.history = monitoring.HistoryPage{}

	empty := request("")

	if len(empty.Results) != 0 ||
		empty.NextCursor != nil {
		t.Fatal("incorrect empty history")
	}

	if repository.requestedQuery.Limit !=
		monitoring.DefaultHistoryLimit {
		t.Fatal("incorrect default history limit")
	}

	if repository.historyCalls != 3 ||
		repository.listCalls != 0 ||
		repository.getCalls != 0 {
		t.Fatal("history performed unnecessary repository queries")
	}
}

func TestMonitoringHTTPHistoryInvalidQueries(
	t *testing.T,
) {
	otherCursor, err := encodeMonitoringCursor(
		testMonitoringResponseOtherID,
		42,
	)
	if err != nil {
		t.Fatal(err)
	}

	path := testMonitoringHistoryPath()

	tests := []struct {
		path    string
		message string
	}{
		{
			path + "?",
			"invalid monitoring query",
		},
		{
			path + "?limit=0",
			"invalid monitoring query",
		},
		{
			path + "?limit=101",
			"invalid monitoring query",
		},
		{
			path + "?limit=1&limit=2",
			"invalid monitoring query",
		},
		{
			path + "?limit=%ZZ",
			"invalid monitoring query",
		},
		{
			path + "?cursor=",
			"invalid monitoring query",
		},
		{
			path + "?cursor=invalid",
			"invalid monitoring query",
		},
		{
			path + "?cursor=" + otherCursor,
			"invalid monitoring query",
		},
		{
			path + "?offset=10",
			"invalid monitoring query",
		},
		{
			path + "?from=2026-01-01T00:00:00Z",
			"invalid monitoring query",
		},
		{
			monitoringChecksPath + "/invalid/history",
			"invalid monitoring check ID",
		},
		{
			monitoringChecksPath +
				"/AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA/history",
			"invalid monitoring check ID",
		},
		{
			monitoringChecksPath +
				"/%65" + testMonitoringResponseCheckID[1:] +
				"/history",
			"invalid monitoring query",
		},
		{
			monitoringChecksPath +
				"/" + testMonitoringResponseCheckID +
				"/%68istory",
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
				"https://127.0.0.1:8443"+tt.path,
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
					"expected HTTP 400, got %d: %s",
					recorder.Code,
					recorder.Body.String(),
				)
			}

			expected := `{"error":"` +
				tt.message + `"}`

			if strings.TrimSpace(
				recorder.Body.String(),
			) != expected {
				t.Fatal("incorrect validation response")
			}

			if repository.historyCalls != 0 ||
				repository.listCalls != 0 ||
				repository.getCalls != 0 {
				t.Fatal("invalid request reached repository")
			}
		})
	}
}

func TestMonitoringHTTPHistoryErrors(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*monitoringHTTPTestReader)

		expected int
		message  string
	}{
		{
			name: "missing check",
			change: func(r *monitoringHTTPTestReader) {
				r.historyErr =
					monitoring.ErrCheckNotFound
			},
			expected: http.StatusNotFound,
			message:  "monitoring check not found",
		},
		{
			name: "invalid identity",
			change: func(r *monitoringHTTPTestReader) {
				r.historyErr =
					monitoring.ErrInvalidCheckID
			},
			expected: http.StatusBadRequest,
			message:  "invalid monitoring check ID",
		},
		{
			name: "invalid repository query",
			change: func(r *monitoringHTTPTestReader) {
				r.historyErr =
					monitoring.ErrInvalidHistoryQuery
			},
			expected: http.StatusBadRequest,
			message:  "invalid monitoring query",
		},
		{
			name: "repository failure",
			change: func(r *monitoringHTTPTestReader) {
				r.historyErr = errors.New(
					"private-history-database-error",
				)
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "context deadline failure",
			change: func(r *monitoringHTTPTestReader) {
				r.historyErr = context.DeadlineExceeded
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "unrelated check result",
			change: func(r *monitoringHTTPTestReader) {
				r.history.Results[0].CheckID =
					testMonitoringResponseOtherID
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "invalid continuation",
			change: func(r *monitoringHTTPTestReader) {
				r.history.NextCursor = 100
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
		{
			name: "invalid result ordering",
			change: func(r *monitoringHTTPTestReader) {
				results := r.history.Results

				results[0], results[1] =
					results[1], results[0]
			},
			expected: http.StatusInternalServerError,
			message:  "monitoring query failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &monitoringHTTPTestReader{
				history: monitoring.HistoryPage{
					Results: testMonitoringHistoryResults(),
				},
			}

			tt.change(repository)

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := httptest.NewRequest(
				http.MethodGet,
				"https://127.0.0.1:8443"+
					testMonitoringHistoryPath()+"?limit=2",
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
					"expected HTTP %d, got %d: %s",
					tt.expected,
					recorder.Code,
					recorder.Body.String(),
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

func TestMonitoringHTTPHistoryRequestContext(
	t *testing.T,
) {
	repository := &monitoringHTTPTestReader{}

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	type contextKey struct{}

	parent := context.WithValue(
		context.Background(),
		contextKey{},
		"history-request",
	)

	request := httptest.NewRequest(
		http.MethodGet,
		"https://127.0.0.1:8443"+
			testMonitoringHistoryPath(),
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
		t.Fatal("history request failed")
	}

	if !repository.deadlineFound ||
		!repository.deadline.After(startedAt) ||
		repository.deadline.After(
			time.Now().Add(monitoringRequestTimeout),
		) {
		t.Fatal("incorrect history request deadline")
	}

	if repository.requestContext.Value(
		contextKey{},
	) != "history-request" {
		t.Fatal("request context was not propagated")
	}

	if !errors.Is(
		repository.requestContext.Err(),
		context.Canceled,
	) {
		t.Fatal("history request context was not released")
	}
}
