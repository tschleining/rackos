package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/discovery"
	"github.com/tschleining/rackos/internal/appliance/session"
)

const discoveryTestJobID = "00000000-0000-4000-8000-000000000001"

type discoveryTestService struct {
	starts  int
	cancels int
	network string
}

func discoveryTestJob() discovery.Job {
	return discovery.Job{
		ID:      discoveryTestJobID,
		Network: "192.168.1.0/24",
		State:   discovery.JobRunning,

		StartedAt: time.Date(
			2026, 12, 3,
			12, 0, 0, 0,
			time.UTC,
		),
	}
}

func (s *discoveryTestService) List(
	context.Context,
) ([]discovery.Job, error) {
	return []discovery.Job{
		discoveryTestJob(),
	}, nil
}

func (s *discoveryTestService) Get(
	_ context.Context,
	id string,
) (discovery.JobDetail, error) {
	if id != discoveryTestJobID {
		return discovery.JobDetail{},
			discovery.ErrJobNotFound
	}

	return discovery.JobDetail{
		Job: discoveryTestJob(),
	}, nil
}

func (s *discoveryTestService) Start(
	_ context.Context,
	token string,
	expected session.Session,
	network string,
) (discovery.Job, error) {
	s.starts++
	s.network = network

	if token == "" ||
		expected.ID == "" {
		return discovery.Job{},
			session.ErrInvalidSession
	}

	if network != "192.168.1.0/24" {
		return discovery.Job{},
			discovery.ErrNetworkDenied
	}

	return discoveryTestJob(), nil
}

func (s *discoveryTestService) Cancel(
	_ context.Context,
	token string,
	expected session.Session,
	id string,
) error {
	s.cancels++

	if token == "" ||
		expected.ID == "" {
		return session.ErrInvalidSession
	}

	if id != discoveryTestJobID {
		return discovery.ErrJobNotRunning
	}

	return nil
}

func TestDiscoveryManagementAPI(t *testing.T) {
	detailPath := discoveryJobsPath +
		"/" + discoveryTestJobID

	tests := []struct {
		name     string
		method   string
		path     string
		body     string
		noCookie bool
		noCSRF   bool
		status   int
		starts   int
		cancels  int
	}{
		{
			name:   "list",
			method: http.MethodGet,
			path:   discoveryJobsPath,
			status: http.StatusOK,
		},
		{
			name:   "detail",
			method: http.MethodGet,
			path:   detailPath,
			status: http.StatusOK,
		},
		{
			name:     "anonymous list",
			method:   http.MethodGet,
			path:     discoveryJobsPath,
			noCookie: true,
			status:   http.StatusUnauthorized,
		},
		{
			name:     "anonymous start",
			method:   http.MethodPost,
			path:     discoveryJobsPath,
			body:     `{"network":"192.168.1.0/24"}`,
			noCookie: true,
			status:   http.StatusUnauthorized,
		},
		{
			name:   "missing CSRF",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":"192.168.1.0/24"}`,
			noCSRF: true,
			status: http.StatusForbidden,
		},
		{
			name:   "start accepted",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":"192.168.1.0/24"}`,
			status: http.StatusAccepted,
			starts: 1,
		},
		{
			name:   "unauthorized network",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":"192.168.2.0/24"}`,
			status: http.StatusForbidden,
			starts: 1,
		},
		{
			name:   "unexpected field",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":"192.168.1.0/24","extra":true}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "duplicate field",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":"192.168.1.0/24","network":"192.168.2.0/24"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "null network",
			method: http.MethodPost,
			path:   discoveryJobsPath,
			body:   `{"network":null}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "unexpected query",
			method: http.MethodGet,
			path:   discoveryJobsPath + "?extra=1",
			status: http.StatusBadRequest,
		},
		{
			name:   "noncanonical path",
			method: http.MethodPost,
			path:   discoveryJobsPath + "/",
			body:   `{"network":"192.168.1.0/24"}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "invalid ID",
			method: http.MethodGet,
			path:   discoveryJobsPath + "/invalid",
			status: http.StatusBadRequest,
		},
		{
			name:    "cancel accepted",
			method:  http.MethodPost,
			path:    detailPath + "/cancel",
			body:    `{}`,
			status:  http.StatusAccepted,
			cancels: 1,
		},
		{
			name:   "cancel with unexpected body",
			method: http.MethodPost,
			path:   detailPath + "/cancel",
			body:   `{"force":true}`,
			status: http.StatusBadRequest,
		},
		{
			name:   "unsupported method",
			method: http.MethodDelete,
			path:   detailPath,
			status: http.StatusMethodNotAllowed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &discoveryTestService{}

			handler :=
				NewAuthenticatedManagementHandlerWithConnectors(
					"0.1.0-test",
					alwaysReady,
					nil,
					nil,
					nil,
					nil,
					testMonitoringHTTPSessionStore(),
					nil,
					nil,
					nil,
					nil,
					service,
				)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.body,
			)

			if tt.noCookie {
				request.Header.Del("Cookie")
			}

			if tt.noCSRF {
				request.Header.Del(
					authCSRFHeaderName,
				)
			}

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(
				recorder,
				request,
			)

			if recorder.Code != tt.status {
				t.Fatalf(
					"expected %d, got %d: %s",
					tt.status,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if service.starts != tt.starts ||
				service.cancels != tt.cancels {
				t.Fatal(
					"unexpected mutation calls",
				)
			}

			if recorder.Header().Get(
				"Cache-Control",
			) != "no-store" {
				t.Fatal("missing cache protection")
			}

			if tt.starts == 1 &&
				tt.status == http.StatusAccepted {
				if recorder.Header().Get(
					"Location",
				) != detailPath {
					t.Fatal(
						"missing job location",
					)
				}
			}
		})
	}
}
