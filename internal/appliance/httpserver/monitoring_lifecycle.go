package httpserver

import (
	"context"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// MonitoringLifecycleWriter defines the authorized
// lifecycle operations exposed by management.
type MonitoringLifecycleWriter interface {
	SetCheckEnabled(
		context.Context,
		string,
		session.Session,
		string,
		int64,
		bool,
	) (monitoring.CheckStatus, error)

	DeleteCheck(
		context.Context,
		string,
		session.Session,
		string,
		int64,
	) error
}

var _ MonitoringLifecycleWriter = (*monitoring.AdministrativeRepository)(nil)

type monitoringLifecycleHandler struct {
	repository MonitoringLifecycleWriter
}

// registerMonitoringLifecycleRoutes must only be
// called inside the authenticated management router.
func registerMonitoringLifecycleRoutes(
	mux *http.ServeMux,
	repository MonitoringLifecycleWriter,
) {
	handler := &monitoringLifecycleHandler{
		repository: repository,
	}

	mux.Handle(
		"POST "+monitoringChecksPath+"/{id}/enable",
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.enable),
		),
	)

	mux.Handle(
		"POST "+monitoringChecksPath+"/{id}/disable",
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.disable),
		),
	)

	mux.Handle(
		"DELETE "+monitoringChecksPath+"/{id}",
		requireMutationCSRF(
			http.MethodDelete,
			http.HandlerFunc(handler.delete),
		),
	)
}

func (h *monitoringLifecycleHandler) enable(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.setEnabled(w, r, true)
}

func (h *monitoringLifecycleHandler) disable(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.setEnabled(w, r, false)
}

// monitoringLifecycleCredentials retrieves the
// authenticated session and canonical resource
// identity required by lifecycle mutations.
//
// Session authorization is independently revalidated
// by the administrative repository.
func monitoringLifecycleCredentials(
	r *http.Request,
	suffix string,
) (session.Session, string, string, error) {
	current, ok := authenticatedSession(
		r.Context(),
	)

	if !ok {
		return session.Session{},
			"",
			"",
			session.ErrInvalidSession
	}

	id := r.PathValue("id")

	if !monitoring.ValidCheckID(id) {
		return session.Session{},
			"",
			"",
			monitoring.ErrInvalidCheckID
	}

	expectedPath := monitoringChecksPath +
		"/" + id + suffix

	if r.URL.EscapedPath() != expectedPath {
		return session.Session{},
			"",
			"",
			errInvalidMonitoringRequest
	}

	token, err := readSessionCookie(r)

	if err != nil {
		return session.Session{},
			"",
			"",
			session.ErrInvalidSession
	}

	return current, token, id, nil
}

func (h *monitoringLifecycleHandler) setEnabled(
	w http.ResponseWriter,
	r *http.Request,
	enabled bool,
) {
	suffix := "/disable"

	if enabled {
		suffix = "/enable"
	}

	current, token, id, err :=
		monitoringLifecycleCredentials(
			r,
			suffix,
		)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	revision, err :=
		decodeMonitoringRevisionRequest(
			w,
			r,
		)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	status, err := h.repository.SetCheckEnabled(
		ctx,
		token,
		current,
		id,
		revision,
		enabled,
	)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	// Validate the relationship between the
	// authorized request and committed response.
	if status.Check.ID != id ||
		status.Check.Config.Enabled != enabled ||
		status.Check.Revision < revision ||
		status.Check.Revision-revision > 1 {
		writeMonitoringMutationError(
			w,
			errInvalidMonitoringResponse,
		)
		return
	}

	// A changed enabled state consumes a revision.
	// Previous executions cannot establish health
	// for that newly committed revision.
	if status.Check.Revision != revision &&
		status.LatestResult != nil {
		writeMonitoringMutationError(
			w,
			errInvalidMonitoringResponse,
		)
		return
	}

	response, err := toMonitoringStatusResponse(
		status,
	)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func (h *monitoringLifecycleHandler) delete(
	w http.ResponseWriter,
	r *http.Request,
) {
	current, token, id, err :=
		monitoringLifecycleCredentials(
			r,
			"",
		)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	revision, err :=
		decodeMonitoringDeleteRequest(r)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	err = h.repository.DeleteCheck(
		ctx,
		token,
		current,
		id,
		revision,
	)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	// Configuration deletion, cascading result
	// deletion and audit recording have committed.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	w.WriteHeader(http.StatusNoContent)
}
