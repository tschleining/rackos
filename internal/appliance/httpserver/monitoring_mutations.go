package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// MonitoringConfigWriter defines the authorized
// administrative configuration operations required
// by the monitoring management API.
type MonitoringConfigWriter interface {
	CreateCheck(
		context.Context,
		string,
		session.Session,
		monitoring.CheckConfig,
	) (monitoring.CheckStatus, error)

	UpdateCheck(
		context.Context,
		string,
		session.Session,
		string,
		int64,
		monitoring.CheckConfig,
	) (monitoring.CheckStatus, error)
}

var _ MonitoringConfigWriter = (*monitoring.AdministrativeRepository)(nil)

var _ MonitoringReader = (*monitoring.AdministrativeRepository)(nil)

type monitoringMutationHandler struct {
	repository MonitoringConfigWriter
}

// registerMonitoringConfigRoutes must only be called
// inside the authenticated management router.
func registerMonitoringConfigRoutes(
	mux *http.ServeMux,
	repository MonitoringConfigWriter,
) {
	handler := &monitoringMutationHandler{
		repository: repository,
	}

	mux.Handle(
		"POST "+monitoringChecksPath,
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.create),
		),
	)

	mux.Handle(
		"PUT "+monitoringChecksPath+"/{id}",
		requireMutationCSRF(
			http.MethodPut,
			http.HandlerFunc(handler.update),
		),
	)
}

func (h *monitoringMutationHandler) create(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.mutate(w, r, false)
}

func (h *monitoringMutationHandler) update(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.mutate(w, r, true)
}

// mutate processes a complete administrative creation
// or configuration replacement request.
//
// Persistent session authorization and audit recording
// are owned by the administrative repository.
func (h *monitoringMutationHandler) mutate(
	w http.ResponseWriter,
	r *http.Request,
	update bool,
) {
	current, ok := authenticatedSession(
		r.Context(),
	)

	if !ok {
		writeMonitoringMutationError(
			w,
			session.ErrInvalidSession,
		)
		return
	}

	id := ""
	expectedPath := monitoringChecksPath

	if update {
		id = r.PathValue("id")

		if !monitoring.ValidCheckID(id) {
			writeMonitoringMutationError(
				w,
				monitoring.ErrInvalidCheckID,
			)
			return
		}

		expectedPath += "/" + id
	}

	// Encoded aliases must not authorize
	// administrative configuration changes.
	if r.URL.EscapedPath() != expectedPath {
		writeMonitoringMutationError(
			w,
			errInvalidMonitoringRequest,
		)
		return
	}

	request, err := decodeMonitoringConfigRequest(
		w,
		r,
		update,
	)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	// The session token remains outside request
	// context and is never included in responses.
	token, err := readSessionCookie(r)

	if err != nil {
		writeMonitoringMutationError(
			w,
			session.ErrInvalidSession,
		)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	var status monitoring.CheckStatus

	if update {
		status, err = h.repository.UpdateCheck(
			ctx,
			token,
			current,
			id,
			request.expectedRevision,
			request.config,
		)
	} else {
		status, err = h.repository.CreateCheck(
			ctx,
			token,
			current,
			request.config,
		)
	}

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	// The administrative repository returns success
	// only after the authorized transaction commits.
	//
	// Validate the response relationship before
	// exposing the resulting configuration.
	if update {
		if status.Check.ID != id ||
			status.Check.Revision <
				request.expectedRevision ||
			status.Check.Revision-
				request.expectedRevision > 1 {
			writeMonitoringMutationError(
				w,
				errInvalidMonitoringResponse,
			)
			return
		}

		expectedConfig := request.config

		// Enabled state is preserved by the
		// transaction-scoped repository operation.
		expectedConfig.Enabled =
			status.Check.Config.Enabled

		if status.Check.Config != expectedConfig {
			writeMonitoringMutationError(
				w,
				errInvalidMonitoringResponse,
			)
			return
		}
	} else {
		if status.Check.Revision != 1 ||
			status.Check.Config != request.config ||
			status.Check.Config.Enabled ||
			status.State != monitoring.StateDisabled ||
			status.LatestResult != nil {
			writeMonitoringMutationError(
				w,
				errInvalidMonitoringResponse,
			)
			return
		}
	}

	response, err := toMonitoringStatusResponse(
		status,
	)

	if err != nil {
		writeMonitoringMutationError(w, err)
		return
	}

	code := http.StatusOK

	if !update {
		code = http.StatusCreated

		w.Header().Set(
			"Location",
			monitoringChecksPath+
				"/"+status.Check.ID,
		)
	}

	writeDeviceJSON(
		w,
		code,
		response,
	)
}

// writeMonitoringMutationError maps bounded internal
// error classifications to sanitized HTTP responses.
//
// Never reflect repository diagnostics, submitted
// configuration values or authentication credentials.
func writeMonitoringMutationError(
	w http.ResponseWriter,
	err error,
) {
	switch {
	case errors.Is(err, session.ErrInvalidSession):
		writeDeviceError(
			w,
			http.StatusUnauthorized,
			"authentication required",
		)

	case errors.Is(err, errMonitoringRequestTooLarge):
		writeDeviceError(
			w,
			http.StatusRequestEntityTooLarge,
			"monitoring request too large",
		)

	case errors.Is(err, errUnsupportedMonitoringMediaType):
		writeDeviceError(
			w,
			http.StatusUnsupportedMediaType,
			"unsupported monitoring media type",
		)

	case errors.Is(err, monitoring.ErrInvalidCheckID):
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid monitoring check ID",
		)

	case errors.Is(err, errInvalidMonitoringRequest),
		errors.Is(err, monitoring.ErrInvalidCheckConfig),
		errors.Is(err, monitoring.ErrInvalidRevision):
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid monitoring request",
		)

	case errors.Is(err, monitoring.ErrCheckNotFound):
		writeDeviceError(
			w,
			http.StatusNotFound,
			"monitoring check not found",
		)

	case errors.Is(err, monitoring.ErrRevisionConflict):
		writeDeviceError(
			w,
			http.StatusConflict,
			"monitoring check revision conflict",
		)

	case errors.Is(err, monitoring.ErrRevisionExhausted):
		writeDeviceError(
			w,
			http.StatusConflict,
			"monitoring check revision exhausted",
		)

	case errors.Is(err, monitoring.ErrCheckLimit):
		writeDeviceError(
			w,
			http.StatusConflict,
			"monitoring check capacity reached",
		)

	default:
		writeDeviceError(
			w,
			http.StatusInternalServerError,
			"monitoring mutation failed",
		)
	}
}
