package httpserver

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/tschleining/rackos/internal/appliance/discovery"
	"github.com/tschleining/rackos/internal/appliance/session"
)

const (
	discoveryJobsPath = "/api/v1/discovery/jobs"

	discoveryRequestTimeout  = 5 * time.Second
	maxDiscoveryRequestBytes = 1024
)

type DiscoveryService interface {
	List(context.Context) ([]discovery.Job, error)

	Get(
		context.Context,
		string,
	) (discovery.JobDetail, error)

	Start(
		context.Context,
		string,
		session.Session,
		string,
	) (discovery.Job, error)

	Cancel(
		context.Context,
		string,
		session.Session,
		string,
	) error
}

var _ DiscoveryService = (*discovery.AdministrativeService)(nil)

type discoveryHandler struct {
	service DiscoveryService
}

type discoveryJobResponse struct {
	ID            string                  `json:"id"`
	Network       string                  `json:"network"`
	State         discovery.JobState      `json:"state"`
	StartedAt     time.Time               `json:"started_at"`
	CompletedAt   *time.Time              `json:"completed_at"`
	FailureReason discovery.FailureReason `json:"failure_reason"`
}

type discoveryPortResponse struct {
	Port  uint16               `json:"port"`
	State discovery.ProbeState `json:"state"`
}

type discoveryHostResponse struct {
	Address  string                  `json:"address"`
	Observed bool                    `json:"observed"`
	Ports    []discoveryPortResponse `json:"ports"`
}

type discoveryResultResponse struct {
	Network     string                  `json:"network"`
	StartedAt   time.Time               `json:"started_at"`
	CompletedAt time.Time               `json:"completed_at"`
	Hosts       []discoveryHostResponse `json:"hosts"`
}

type discoveryDetailResponse struct {
	discoveryJobResponse

	Result *discoveryResultResponse `json:"result"`
}

func toDiscoveryJob(
	job discovery.Job,
) discoveryJobResponse {
	return discoveryJobResponse{
		ID:            job.ID,
		Network:       job.Network,
		State:         job.State,
		StartedAt:     job.StartedAt,
		CompletedAt:   job.CompletedAt,
		FailureReason: job.FailureReason,
	}
}

func toDiscoveryDetail(
	detail discovery.JobDetail,
) discoveryDetailResponse {
	response := discoveryDetailResponse{
		discoveryJobResponse: toDiscoveryJob(
			detail.Job,
		),
	}

	if detail.Result == nil {
		return response
	}

	result := detail.Result

	snapshot := &discoveryResultResponse{
		Network: result.Network.String(),

		StartedAt: result.StartedAt.UTC().
			Truncate(time.Millisecond),

		CompletedAt: result.CompletedAt.UTC().
			Truncate(time.Millisecond),

		Hosts: make(
			[]discoveryHostResponse,
			0,
			len(result.Hosts),
		),
	}

	for _, host := range result.Hosts {
		item := discoveryHostResponse{
			Address:  host.Address.String(),
			Observed: host.Observed,

			Ports: make(
				[]discoveryPortResponse,
				0,
				len(host.Ports),
			),
		}

		for _, port := range host.Ports {
			item.Ports = append(
				item.Ports,
				discoveryPortResponse{
					Port:  port.Port,
					State: port.State,
				},
			)
		}

		snapshot.Hosts = append(
			snapshot.Hosts,
			item,
		)
	}

	response.Result = snapshot

	return response
}

func registerDiscoveryRoutes(
	mux *http.ServeMux,
	service DiscoveryService,
) {
	handler := &discoveryHandler{
		service: service,
	}

	mux.HandleFunc(
		"GET "+discoveryJobsPath,
		handler.list,
	)

	mux.HandleFunc(
		"GET "+discoveryJobsPath+"/{id}",
		handler.get,
	)

	mux.Handle(
		"POST "+discoveryJobsPath,
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.start),
		),
	)

	mux.Handle(
		"POST "+discoveryJobsPath+"/{id}/cancel",
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.cancel),
		),
	)

	mux.HandleFunc(
		discoveryJobsPath,
		connectorMethodNotAllowed("GET, HEAD, POST"),
	)

	mux.HandleFunc(
		discoveryJobsPath+"/{id}",
		connectorMethodNotAllowed("GET, HEAD"),
	)

	mux.HandleFunc(
		discoveryJobsPath+"/{id}/cancel",
		connectorMethodNotAllowed("POST"),
	)

	mux.HandleFunc(
		discoveryJobsPath+"/",
		func(w http.ResponseWriter, r *http.Request) {
			writeDeviceError(
				w,
				http.StatusNotFound,
				"discovery endpoint not found",
			)
		},
	)
}

func validDiscoveryPath(
	r *http.Request,
	expected string,
) bool {
	return r.URL.EscapedPath() == expected &&
		r.URL.RawQuery == "" &&
		!r.URL.ForceQuery
}

func targetsDiscoveryNamespace(value string) bool {
	const prefix = "/api/v1/discovery"

	matches := func(candidate string) bool {
		return candidate == prefix ||
			strings.HasPrefix(
				candidate,
				prefix+"/",
			)
	}

	return matches(value) ||
		matches(path.Clean(value))
}

func rejectNoncanonicalDiscoveryPaths(
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			noncanonical := r.URL.EscapedPath() != r.URL.Path ||
				path.Clean(r.URL.Path) != r.URL.Path

			if targetsDiscoveryNamespace(r.URL.Path) && noncanonical {
				writeDiscoveryError(
					w,
					discovery.ErrInvalidJob,
				)
				return
			}

			next.ServeHTTP(w, r)
		},
	)
}

func writeDiscoveryError(
	w http.ResponseWriter,
	err error,
) {
	status := http.StatusInternalServerError
	message := "discovery operation failed"

	switch {
	case errors.Is(err, session.ErrInvalidSession):
		status = http.StatusUnauthorized
		message = "authentication required"

	case errors.Is(err, discovery.ErrInvalidNetwork),
		errors.Is(err, discovery.ErrInvalidJob),
		errors.Is(err, errInvalidMonitoringRequest):
		status = http.StatusBadRequest
		message = "invalid discovery request"

	case errors.Is(err, errMonitoringRequestTooLarge):
		status = http.StatusRequestEntityTooLarge
		message = "discovery request too large"

	case errors.Is(err, errUnsupportedMonitoringMediaType):
		status = http.StatusUnsupportedMediaType
		message = "unsupported media type"

	case errors.Is(err, discovery.ErrNetworkDenied):
		status = http.StatusForbidden
		message = "discovery network not authorized"

	case errors.Is(err, discovery.ErrJobNotFound):
		status = http.StatusNotFound
		message = "discovery job not found"

	case errors.Is(err, discovery.ErrDiscoveryBusy),
		errors.Is(err, discovery.ErrJobNotRunning):
		status = http.StatusConflict
		message = "discovery job conflict"

	case errors.Is(err, discovery.ErrServiceUnavailable):
		status = http.StatusServiceUnavailable
		message = "discovery service unavailable"
	}

	writeDeviceError(
		w,
		status,
		message,
	)
}

func (h *discoveryHandler) list(
	w http.ResponseWriter,
	r *http.Request,
) {
	if !validDiscoveryPath(r, discoveryJobsPath) {
		writeDiscoveryError(w, discovery.ErrInvalidJob)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		discoveryRequestTimeout,
	)
	defer cancel()

	jobs, err := h.service.List(ctx)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	response := make(
		[]discoveryJobResponse,
		0,
		len(jobs),
	)

	for _, job := range jobs {
		response = append(
			response,
			toDiscoveryJob(job),
		)
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		struct {
			Jobs  []discoveryJobResponse `json:"jobs"`
			Total int                    `json:"total"`
		}{
			Jobs:  response,
			Total: len(response),
		},
	)
}

func (h *discoveryHandler) get(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	if !discovery.IsJobID(id) ||
		!validDiscoveryPath(
			r,
			discoveryJobsPath+"/"+id,
		) {
		writeDiscoveryError(w, discovery.ErrInvalidJob)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		discoveryRequestTimeout,
	)
	defer cancel()

	detail, err := h.service.Get(ctx, id)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	if detail.ID != id {
		writeDiscoveryError(
			w,
			discovery.ErrRepositoryFailure,
		)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		toDiscoveryDetail(detail),
	)
}

func discoveryCredentials(
	r *http.Request,
) (session.Session, string, error) {
	current, ok := authenticatedSession(
		r.Context(),
	)

	if !ok {
		return session.Session{},
			"",
			session.ErrInvalidSession
	}

	token, err := readSessionCookie(r)

	if err != nil {
		return session.Session{},
			"",
			session.ErrInvalidSession
	}

	return current, token, nil
}

func (h *discoveryHandler) start(
	w http.ResponseWriter,
	r *http.Request,
) {
	if !validDiscoveryPath(r, discoveryJobsPath) {
		writeDiscoveryError(w, discovery.ErrInvalidJob)
		return
	}

	current, token, err := discoveryCredentials(r)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	payload, err := readBoundedMutationBody(
		w,
		r,
		maxDiscoveryRequestBytes,
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	fields, err := parseBoundedMutationObject(
		payload,
		[]string{"network"},
		maxDiscoveryRequestBytes,
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	network, err := decodeMonitoringString(
		fields["network"],
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		discoveryRequestTimeout,
	)
	defer cancel()

	job, err := h.service.Start(
		ctx,
		token,
		current,
		network,
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	w.Header().Set(
		"Location",
		discoveryJobsPath+"/"+job.ID,
	)

	writeDeviceJSON(
		w,
		http.StatusAccepted,
		toDiscoveryJob(job),
	)
}

func (h *discoveryHandler) cancel(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	if !discovery.IsJobID(id) ||
		!validDiscoveryPath(
			r,
			discoveryJobsPath+"/"+id+"/cancel",
		) {
		writeDiscoveryError(w, discovery.ErrInvalidJob)
		return
	}

	current, token, err := discoveryCredentials(r)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	payload, err := readBoundedMutationBody(
		w,
		r,
		maxDiscoveryRequestBytes,
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	// Cancellation requires an empty JSON object.
	if _, err := parseBoundedMutationObject(
		payload,
		nil,
		maxDiscoveryRequestBytes,
	); err != nil {
		writeDiscoveryError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		discoveryRequestTimeout,
	)
	defer cancel()

	err = h.service.Cancel(
		ctx,
		token,
		current,
		id,
	)

	if err != nil {
		writeDiscoveryError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusAccepted,
		map[string]string{
			"status": "cancellation_requested",
		},
	)
}
