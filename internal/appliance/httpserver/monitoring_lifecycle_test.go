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

type monitoringLifecycleTestRepository struct {
	monitoringMutationTestRepository

	enableCalls int
	deleteCalls int

	enabled bool
}

func (r *monitoringLifecycleTestRepository) SetCheckEnabled(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
	enabled bool,
) (monitoring.CheckStatus, error) {
	r.enableCalls++

	r.id = id
	r.revision = revision
	r.enabled = enabled
	r.expected = expected
	r.tokenReceived = token != ""

	r.captureContext(ctx)

	return r.mutationStatus, r.mutationErr
}

func (r *monitoringLifecycleTestRepository) DeleteCheck(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
) error {
	r.deleteCalls++

	r.id = id
	r.revision = revision
	r.expected = expected
	r.tokenReceived = token != ""

	r.captureContext(ctx)

	return r.mutationErr
}

var _ MonitoringReader = (*monitoringLifecycleTestRepository)(nil)

var _ MonitoringLifecycleWriter = (*monitoringLifecycleTestRepository)(nil)

const testMonitoringLifecyclePayload = `{"expected_revision":"3"}`

func testMonitoringLifecycleDetailPath() string {
	return monitoringChecksPath +
		"/" + testMonitoringResponseCheckID
}

func TestMonitoringHTTPLifecycleSuccess(t *testing.T) {
	for _, action := range []string{
		"enable",
		"disable",
		"delete",
	} {
		t.Run(action, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			status.Check.Revision = 4
			status.LatestResult = nil

			status.Check.Config.Enabled =
				action == "enable"

			status.State = monitoring.StateDisabled

			if action == "enable" {
				status.State = monitoring.StateUnknown
			}

			repository :=
				&monitoringLifecycleTestRepository{}

			repository.mutationStatus = status

			store := testMonitoringHTTPSessionStore()

			handler := testMonitoringHTTPHandler(
				repository,
				store,
			)

			method := http.MethodPost

			path := testMonitoringLifecycleDetailPath() +
				"/" + action

			payload := testMonitoringLifecyclePayload
			expectedCode := http.StatusOK

			if action == "delete" {
				method = http.MethodDelete

				path = testMonitoringLifecycleDetailPath() +
					"?expected_revision=3"

				payload = ""
				expectedCode = http.StatusNoContent
			}

			request := newMonitoringMutationTestRequest(
				method,
				path,
				payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != expectedCode {
				t.Fatalf(
					"expected %d, got %d: %s",
					expectedCode,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if repository.id != testMonitoringResponseCheckID ||
				repository.revision != 3 ||
				repository.expected != store.current ||
				!repository.tokenReceived {
				t.Fatal("incorrect authorized lifecycle invocation")
			}

			if !repository.deadlineFound ||
				!errors.Is(
					repository.requestContext.Err(),
					context.Canceled,
				) {
				t.Fatal("incorrect repository context")
			}

			if repository.createCalls != 0 ||
				repository.updateCalls != 0 ||
				repository.listCalls != 0 ||
				repository.getCalls != 0 ||
				repository.historyCalls != 0 {
				t.Fatal("unexpected repository operation")
			}

			if recorder.Header().Get("Cache-Control") != "no-store" ||
				recorder.Header().Get("Set-Cookie") != "" ||
				recorder.Header().Get("Location") != "" {
				t.Fatal("incorrect lifecycle response headers")
			}

			if action == "delete" {
				if repository.deleteCalls != 1 ||
					repository.enableCalls != 0 ||
					recorder.Body.Len() != 0 {
					t.Fatal("incorrect deletion response")
				}

				return
			}

			if repository.enableCalls != 1 ||
				repository.deleteCalls != 0 ||
				repository.enabled != (action == "enable") {
				t.Fatal("incorrect enabled-state operation")
			}

			var response monitoringStatusResponse

			if err := json.Unmarshal(
				recorder.Body.Bytes(),
				&response,
			); err != nil {
				t.Fatal(err)
			}

			if response.ID != status.Check.ID ||
				response.Revision != "4" ||
				response.Enabled != status.Check.Config.Enabled ||
				response.State != string(status.State) ||
				response.LatestResult != nil {
				t.Fatal("incorrect lifecycle status response")
			}
		})
	}
}

func TestMonitoringHTTPLifecycleAccessPolicy(
	t *testing.T,
) {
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
			"missing Origin",
			func(r *http.Request) {
				r.Header.Del("Origin")
			},
			http.StatusForbidden,
		},
		{
			"foreign Origin",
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
				r.Header.Set(authCSRFHeaderName, "01")
			},
			http.StatusForbidden,
		},
		{
			"cross-site",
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
	}

	for _, action := range []string{
		"enable",
		"disable",
		"delete",
	} {
		t.Run(action, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					repository :=
						&monitoringLifecycleTestRepository{}

					handler := testMonitoringHTTPHandler(
						repository,
						testMonitoringHTTPSessionStore(),
					)

					method := http.MethodPost

					path := testMonitoringLifecycleDetailPath() +
						"/" + action

					payload := testMonitoringLifecyclePayload

					if action == "delete" {
						method = http.MethodDelete

						path = testMonitoringLifecycleDetailPath() +
							"?expected_revision=3"

						payload = ""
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

					if repository.enableCalls != 0 ||
						repository.deleteCalls != 0 {
						t.Fatal("rejected request reached repository")
					}
				})
			}
		})
	}
}

func TestMonitoringHTTPLifecycleInvalidRequests(
	t *testing.T,
) {
	detail := testMonitoringLifecycleDetailPath()

	tests := []struct {
		name     string
		method   string
		path     string
		payload  string
		expected int
	}{
		{
			"missing revision",
			http.MethodPost,
			detail + "/enable",
			`{}`,
			http.StatusBadRequest,
		},
		{
			"numeric revision",
			http.MethodPost,
			detail + "/disable",
			`{"expected_revision":3}`,
			http.StatusBadRequest,
		},
		{
			"unexpected query",
			http.MethodPost,
			detail + "/enable?force=true",
			testMonitoringLifecyclePayload,
			http.StatusBadRequest,
		},
		{
			"oversized body",
			http.MethodPost,
			detail + "/disable",
			strings.Repeat(" ", maxMonitoringRequestBytes+1),
			http.StatusRequestEntityTooLarge,
		},
		{
			"invalid identity",
			http.MethodPost,
			monitoringChecksPath + "/invalid/enable",
			testMonitoringLifecyclePayload,
			http.StatusBadRequest,
		},
		{
			"encoded action",
			http.MethodPost,
			detail + "/%65nable",
			testMonitoringLifecyclePayload,
			http.StatusBadRequest,
		},
		{
			"missing deletion revision",
			http.MethodDelete,
			detail,
			"",
			http.StatusBadRequest,
		},
		{
			"duplicate deletion revision",
			http.MethodDelete,
			detail + "?expected_revision=3&expected_revision=4",
			"",
			http.StatusBadRequest,
		},
		{
			"unexpected deletion body",
			http.MethodDelete,
			detail + "?expected_revision=3",
			`{}`,
			http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository :=
				&monitoringLifecycleTestRepository{}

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

			if repository.enableCalls != 0 ||
				repository.deleteCalls != 0 {
				t.Fatal("invalid request reached repository")
			}
		})
	}
}

func TestMonitoringHTTPLifecycleErrors(
	t *testing.T,
) {
	tests := []struct {
		err      error
		expected int
	}{
		{
			session.ErrInvalidSession,
			http.StatusUnauthorized,
		},
		{
			monitoring.ErrCheckNotFound,
			http.StatusNotFound,
		},
		{
			monitoring.ErrRevisionConflict,
			http.StatusConflict,
		},
		{
			monitoring.ErrRevisionExhausted,
			http.StatusConflict,
		},
		{
			monitoring.ErrInvalidRevision,
			http.StatusBadRequest,
		},
		{
			context.DeadlineExceeded,
			http.StatusInternalServerError,
		},
		{
			errors.New("private-lifecycle-diagnostic"),
			http.StatusInternalServerError,
		},
	}

	for _, method := range []string{
		http.MethodPost,
		http.MethodDelete,
	} {
		for _, tt := range tests {
			t.Run(method+"/"+tt.err.Error(), func(t *testing.T) {
				repository :=
					&monitoringLifecycleTestRepository{}

				repository.mutationErr = tt.err

				handler := testMonitoringHTTPHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

				path := testMonitoringLifecycleDetailPath() +
					"/enable"

				payload := testMonitoringLifecyclePayload

				if method == http.MethodDelete {
					path = testMonitoringLifecycleDetailPath() +
						"?expected_revision=3"

					payload = ""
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

				if recorder.Code != tt.expected {
					t.Fatalf(
						"expected %d, got %d: %s",
						tt.expected,
						recorder.Code,
						recorder.Body.String(),
					)
				}

				if repository.enableCalls+
					repository.deleteCalls != 1 {
					t.Fatal("incorrect lifecycle invocation count")
				}

				if strings.Contains(
					recorder.Body.String(),
					"private-lifecycle-diagnostic",
				) {
					t.Fatal("internal diagnostic was exposed")
				}
			})
		}
	}
}

func TestMonitoringHTTPLifecycleCapabilities(
	t *testing.T,
) {
	detail := testMonitoringLifecycleDetailPath()

	tests := []struct {
		path  string
		allow string
	}{
		{
			monitoringChecksPath,
			"GET, HEAD, POST",
		},
		{
			detail,
			"GET, HEAD, PUT, DELETE",
		},
		{
			detail + "/enable",
			"POST",
		},
		{
			detail + "/disable",
			"POST",
		},
		{
			detail + "/history",
			"GET, HEAD",
		},
	}

	repository := &monitoringLifecycleTestRepository{}

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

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
			t.Fatalf(
				"incorrect capabilities for %s",
				tt.path,
			)
		}
	}

	if repository.enableCalls != 0 ||
		repository.deleteCalls != 0 {
		t.Fatal("unsupported method reached repository")
	}
}

func TestMonitoringHTTPLifecycleInvalidResponse(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	// The repository returns an enabled check
	// in response to a disable operation.
	status.Check.Config.Enabled = true

	repository := &monitoringLifecycleTestRepository{}

	repository.mutationStatus = status

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	request := newMonitoringMutationTestRequest(
		http.MethodPost,
		testMonitoringLifecycleDetailPath()+"/disable",
		testMonitoringLifecyclePayload,
	)

	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatal("invalid lifecycle response was accepted")
	}
}
