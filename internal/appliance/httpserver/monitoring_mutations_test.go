package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type monitoringMutationTestRepository struct {
	monitoringHTTPTestReader

	createCalls int
	updateCalls int

	mutationStatus monitoring.CheckStatus
	mutationErr    error

	config monitoring.CheckConfig
	id     string

	revision int64
	expected session.Session

	tokenReceived bool
}

func (r *monitoringMutationTestRepository) CreateCheck(
	ctx context.Context,
	token string,
	expected session.Session,
	cfg monitoring.CheckConfig,
) (monitoring.CheckStatus, error) {
	r.createCalls++

	r.config = cfg
	r.expected = expected
	r.tokenReceived = token != ""

	r.captureContext(ctx)

	return r.mutationStatus, r.mutationErr
}

func (r *monitoringMutationTestRepository) UpdateCheck(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
	cfg monitoring.CheckConfig,
) (monitoring.CheckStatus, error) {
	r.updateCalls++

	r.id = id
	r.revision = revision
	r.config = cfg
	r.expected = expected
	r.tokenReceived = token != ""

	r.captureContext(ctx)

	return r.mutationStatus, r.mutationErr
}

var _ MonitoringReader = (*monitoringMutationTestRepository)(nil)

var _ MonitoringConfigWriter = (*monitoringMutationTestRepository)(nil)

func testMonitoringMutationStatus(
	t *testing.T,
	update bool,
) monitoring.CheckStatus {
	t.Helper()

	payload := testMonitoringCreatePayload

	if update {
		payload = testMonitoringUpdatePayload(`"3"`)
	}

	request, err := parseMonitoringConfigRequest(
		[]byte(payload),
		update,
	)
	if err != nil {
		t.Fatal(err)
	}

	status := testMonitoringResponseStatus()

	status.Check.Config = request.config
	status.LatestResult = nil

	if update {
		status.Check.Revision = 4
		status.Check.Config.Enabled = true
		status.State = monitoring.StateUnknown
	} else {
		status.Check.Revision = 1
		status.Check.UpdatedAt = status.Check.CreatedAt
		status.State = monitoring.StateDisabled
	}

	return status
}

func newMonitoringMutationTestRequest(
	method string,
	path string,
	payload string,
) *http.Request {
	const origin = "https://127.0.0.1:8443"

	request := httptest.NewRequest(
		method,
		origin+path,
		strings.NewReader(payload),
	)

	request.Header.Set(
		"Content-Type",
		"application/json",
	)

	request.Header.Set(
		"Origin",
		origin,
	)

	request.Header.Set(
		authCSRFHeaderName,
		authCSRFHeaderValue,
	)

	addMonitoringHTTPTestCookie(request)

	return request
}

func TestMonitoringHTTPMutationSuccess(t *testing.T) {
	for _, update := range []bool{false, true} {
		name := "create"

		if update {
			name = "update"
		}

		t.Run(name, func(t *testing.T) {
			status := testMonitoringMutationStatus(
				t,
				update,
			)

			repository := &monitoringMutationTestRepository{
				mutationStatus: status,
			}

			store := testMonitoringHTTPSessionStore()

			handler := testMonitoringHTTPHandler(
				repository,
				store,
			)

			method := http.MethodPost
			path := monitoringChecksPath
			payload := testMonitoringCreatePayload
			expectedCode := http.StatusCreated

			if update {
				method = http.MethodPut

				path += "/" +
					testMonitoringResponseCheckID

				payload = testMonitoringUpdatePayload(`"3"`)

				expectedCode = http.StatusOK
			}

			request := newMonitoringMutationTestRequest(
				method,
				path,
				payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != expectedCode {
				t.Fatalf(
					"expected %d, got %d: %s",
					expectedCode,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if update {
				if repository.updateCalls != 1 ||
					repository.createCalls != 0 ||
					repository.revision != 3 ||
					repository.id != testMonitoringResponseCheckID {
					t.Fatal("incorrect authorized update invocation")
				}

				if recorder.Header().Get("Location") != "" {
					t.Fatal("update unexpectedly returned Location")
				}
			} else {
				if repository.createCalls != 1 ||
					repository.updateCalls != 0 {
					t.Fatal("incorrect authorized creation invocation")
				}

				if recorder.Header().Get("Location") !=
					monitoringChecksPath+"/"+status.Check.ID {
					t.Fatal("incorrect creation Location")
				}
			}

			if repository.expected != store.current ||
				!repository.tokenReceived {
				t.Fatal("persistent authorization credentials missing")
			}

			if repository.config.Enabled {
				t.Fatal("HTTP configuration implicitly enabled check")
			}

			if repository.listCalls != 0 ||
				repository.getCalls != 0 ||
				repository.historyCalls != 0 {
				t.Fatal("mutation performed redundant repository reads")
			}

			if !repository.deadlineFound {
				t.Fatal("mutation repository deadline missing")
			}

			if !errors.Is(
				repository.requestContext.Err(),
				context.Canceled,
			) {
				t.Fatal("mutation context was not released")
			}

			if recorder.Header().Get("Cache-Control") != "no-store" ||
				recorder.Header().Get("Set-Cookie") != "" {
				t.Fatal("mutation response changed session or cache policy")
			}

			var response monitoringStatusResponse

			if err := json.Unmarshal(
				recorder.Body.Bytes(),
				&response,
			); err != nil {
				t.Fatal(err)
			}

			if response.ID != status.Check.ID ||
				response.Enabled != status.Check.Config.Enabled ||
				response.State != string(status.State) ||
				response.LatestResult != nil {
				t.Fatal("incorrect committed monitoring response")
			}

			expectedRevision := "1"

			if update {
				expectedRevision = "4"
			}

			if response.Revision != expectedRevision {
				t.Fatal("incorrect returned revision")
			}
		})
	}
}

func TestMonitoringHTTPMutationAccessPolicy(t *testing.T) {
	tests := []struct {
		name     string
		change   func(*http.Request)
		expected int
	}{
		{
			"anonymous",
			func(r *http.Request) {
				r.Header.Del("Cookie")
			},
			http.StatusUnauthorized,
		},
		{
			"missing origin",
			func(r *http.Request) {
				r.Header.Del("Origin")
			},
			http.StatusForbidden,
		},
		{
			"foreign origin",
			func(r *http.Request) {
				r.Header.Set("Origin", "https://example.com")
			},
			http.StatusForbidden,
		},
		{
			"missing CSRF",
			func(r *http.Request) {
				r.Header.Del(authCSRFHeaderName)
			},
			http.StatusForbidden,
		},
		{
			"duplicate CSRF",
			func(r *http.Request) {
				r.Header.Add(authCSRFHeaderName, "1")
			},
			http.StatusForbidden,
		},
		{
			"incorrect CSRF",
			func(r *http.Request) {
				r.Header.Set(authCSRFHeaderName, "true")
			},
			http.StatusForbidden,
		},
		{
			"cross-site request",
			func(r *http.Request) {
				r.Header.Set("Sec-Fetch-Site", "cross-site")
			},
			http.StatusForbidden,
		},
		{
			"plaintext",
			func(r *http.Request) {
				r.TLS = nil
				r.Header.Set("Origin", "http://127.0.0.1:8443")
			},
			http.StatusForbidden,
		},
		{
			"unsupported content type",
			func(r *http.Request) {
				r.Header.Set("Content-Type", "text/plain")
			},
			http.StatusUnsupportedMediaType,
		},
		{
			"compressed body",
			func(r *http.Request) {
				r.Header.Set("Content-Encoding", "gzip")
			},
			http.StatusUnsupportedMediaType,
		},
		{
			"unexpected query",
			func(r *http.Request) {
				r.URL.RawQuery = "enabled=true"
			},
			http.StatusBadRequest,
		},
	}

	for _, method := range []string{
		http.MethodPost,
		http.MethodPut,
	} {
		t.Run(method, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					repository :=
						&monitoringMutationTestRepository{}

					handler := testMonitoringHTTPHandler(
						repository,
						testMonitoringHTTPSessionStore(),
					)

					path := monitoringChecksPath
					payload := testMonitoringCreatePayload

					if method == http.MethodPut {
						path += "/" +
							testMonitoringResponseCheckID

						payload = testMonitoringUpdatePayload(`"3"`)
					}

					request := newMonitoringMutationTestRequest(
						method,
						path,
						payload,
					)

					tt.change(request)

					recorder := httptest.NewRecorder()

					handler.ServeHTTP(
						recorder,
						request,
					)

					if recorder.Code != tt.expected {
						t.Fatalf(
							"expected %d, got %d: %s",
							tt.expected,
							recorder.Code,
							recorder.Body.String(),
						)
					}

					if repository.createCalls != 0 ||
						repository.updateCalls != 0 {
						t.Fatal("rejected mutation reached repository")
					}
				})
			}
		})
	}
}

func TestMonitoringHTTPMutationInvalidBody(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		path     string
		payload  string
		expected int
	}{
		{
			"malformed JSON",
			http.MethodPost,
			monitoringChecksPath,
			"{",
			http.StatusBadRequest,
		},
		{
			"oversized request",
			http.MethodPost,
			monitoringChecksPath,
			strings.Repeat(" ", maxMonitoringRequestBytes+1),
			http.StatusRequestEntityTooLarge,
		},
		{
			"missing update revision",
			http.MethodPut,
			monitoringChecksPath + "/" + testMonitoringResponseCheckID,
			testMonitoringCreatePayload,
			http.StatusBadRequest,
		},
		{
			"invalid check identity",
			http.MethodPut,
			monitoringChecksPath + "/invalid",
			testMonitoringUpdatePayload(`"3"`),
			http.StatusBadRequest,
		},
		{
			"encoded collection alias",
			http.MethodPost,
			"/api/v1/monitoring/%63hecks",
			testMonitoringCreatePayload,
			http.StatusBadRequest,
		},
		{
			"encoded check identity",
			http.MethodPut,
			monitoringChecksPath + "/%65" +
				testMonitoringResponseCheckID[1:],
			testMonitoringUpdatePayload(`"3"`),
			http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &monitoringMutationTestRepository{}

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newMonitoringMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != tt.expected {
				t.Fatalf(
					"expected %d, got %d: %s",
					tt.expected,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if repository.createCalls != 0 ||
				repository.updateCalls != 0 {
				t.Fatal("invalid request reached mutation repository")
			}
		})
	}
}

func TestMonitoringHTTPMutationErrors(t *testing.T) {
	tests := []struct {
		err      error
		expected int
	}{
		{session.ErrInvalidSession, http.StatusUnauthorized},
		{monitoring.ErrInvalidCheckID, http.StatusBadRequest},
		{monitoring.ErrInvalidCheckConfig, http.StatusBadRequest},
		{monitoring.ErrInvalidRevision, http.StatusBadRequest},
		{monitoring.ErrCheckNotFound, http.StatusNotFound},
		{monitoring.ErrRevisionConflict, http.StatusConflict},
		{monitoring.ErrRevisionExhausted, http.StatusConflict},
		{monitoring.ErrCheckLimit, http.StatusConflict},
		{context.DeadlineExceeded, http.StatusInternalServerError},
		{errors.New("private-database-diagnostic"), http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			repository := &monitoringMutationTestRepository{
				mutationErr: tt.err,
			}

			handler := testMonitoringHTTPHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newMonitoringMutationTestRequest(
				http.MethodPut,
				monitoringChecksPath+"/"+testMonitoringResponseCheckID,
				testMonitoringUpdatePayload(`"3"`),
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != tt.expected {
				t.Fatalf(
					"expected %d, got %d",
					tt.expected,
					recorder.Code,
				)
			}

			if repository.updateCalls != 1 {
				t.Fatal("unexpected repository invocation count")
			}

			if strings.Contains(
				recorder.Body.String(),
				"private-database-diagnostic",
			) {
				t.Fatal("internal diagnostics were exposed")
			}

			if recorder.Header().Get("Location") != "" ||
				recorder.Header().Get("Set-Cookie") != "" {
				t.Fatal("failed mutation returned success metadata")
			}
		})
	}
}

func TestMonitoringHTTPMutationCapabilities(t *testing.T) {
	for _, writable := range []bool{false, true} {
		var repository MonitoringReader = &monitoringHTTPTestReader{}

		collectionAllow := "GET, HEAD"
		detailAllow := "GET, HEAD"

		if writable {
			repository = &monitoringMutationTestRepository{}

			collectionAllow = "GET, HEAD, POST"
			detailAllow = "GET, HEAD, PUT"
		}

		handler := testMonitoringHTTPHandler(
			repository,
			testMonitoringHTTPSessionStore(),
		)

		tests := []struct {
			path  string
			allow string
		}{
			{
				monitoringChecksPath,
				collectionAllow,
			},
			{
				monitoringChecksPath + "/" + testMonitoringResponseCheckID,
				detailAllow,
			},
			{
				testMonitoringHistoryPath(),
				"GET, HEAD",
			},
		}

		for _, tt := range tests {
			request := newMonitoringMutationTestRequest(
				http.MethodPatch,
				tt.path,
				"",
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusMethodNotAllowed ||
				recorder.Header().Get("Allow") != tt.allow {
				t.Fatal("incorrect monitoring method capabilities")
			}
		}
	}
}

func TestMonitoringHTTPMutationInvalidResponse(t *testing.T) {
	status := testMonitoringMutationStatus(t, false)

	// A faulty repository must not return a
	// successful implicitly enabled creation.
	status.Check.Config.Enabled = true
	status.State = monitoring.StateUnknown

	repository := &monitoringMutationTestRepository{
		mutationStatus: status,
	}

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	request := newMonitoringMutationTestRequest(
		http.MethodPost,
		monitoringChecksPath,
		testMonitoringCreatePayload,
	)

	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatal("invalid repository response was accepted")
	}

	if recorder.Header().Get("Location") != "" {
		t.Fatal("invalid response returned creation Location")
	}
}
