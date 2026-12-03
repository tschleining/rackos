package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

const (
	connectorRequestTimeout = 5 * time.Second

	connectorsPath = "/api/v1/connectors"
)

// ConnectorReader defines the persistent read
// operations required by connector management.
//
// Credential access, collection execution, and
// administrative mutations are deliberately excluded.
type ConnectorReader interface {
	List(
		context.Context,
	) ([]connectors.ConnectorCredentialState, error)

	Observation(
		context.Context,
		string,
	) (connectors.ConnectorObservation, error)

	CollectionHistory(
		context.Context,
		string,
	) ([]connectors.CollectionSummary, error)
}

var _ ConnectorReader = (*connectors.Repository)(nil)

type connectorHandler struct {
	repository ConnectorReader
}

// registerConnectorReadRoutes registers read-only
// connector management endpoints.
//
// Production registration must occur exclusively
// within the authenticated management router.
func registerConnectorReadRoutes(
	mux *http.ServeMux,
	repository ConnectorReader,
) {
	handler := &connectorHandler{
		repository: repository,
	}

	mux.HandleFunc(
		"GET "+connectorsPath,
		handler.list,
	)

	mux.HandleFunc(
		"GET "+connectorsPath+"/{id}",
		handler.get,
	)

	mux.HandleFunc(
		"GET "+connectorsPath+"/{id}/history",
		handler.history,
	)
}

// validConnectorReadPath rejects unexpected query
// parameters and noncanonical escaped paths.
func validConnectorReadPath(
	r *http.Request,
	expectedPath string,
) bool {
	return r.URL.RawQuery == "" &&
		!r.URL.ForceQuery &&
		r.URL.EscapedPath() == expectedPath
}

func (h *connectorHandler) list(
	w http.ResponseWriter,
	r *http.Request,
) {
	if !validConnectorReadPath(r, connectorsPath) {
		writeInvalidConnectorQuery(w)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	states, err := h.repository.List(ctx)

	if err != nil || ctx.Err() != nil {
		writeConnectorQueryFailure(w)
		return
	}

	response, err := toConnectorListResponse(
		states,
	)
	if err != nil || ctx.Err() != nil {
		writeConnectorQueryFailure(w)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func (h *connectorHandler) get(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	if !validConnectorReadPath(
		r,
		connectorsPath+"/"+id,
	) {
		writeInvalidConnectorQuery(w)
		return
	}

	if !connectors.ValidConnectorID(id) {
		writeInvalidConnectorID(w)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	observation, err := h.repository.Observation(
		ctx,
		id,
	)

	if !connectorReadSucceeded(w, ctx, err) {
		return
	}

	// A repository observation must belong
	// to the requested connector identity.
	if observation.State.Connector.ID != id {
		writeConnectorQueryFailure(w)
		return
	}

	response, err := toConnectorObservationResponse(
		observation,
	)
	if err != nil || ctx.Err() != nil {
		writeConnectorQueryFailure(w)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func (h *connectorHandler) history(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	if !validConnectorReadPath(
		r,
		connectorsPath+"/"+id+"/history",
	) {
		writeInvalidConnectorQuery(w)
		return
	}

	if !connectors.ValidConnectorID(id) {
		writeInvalidConnectorID(w)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	summaries, err := h.repository.CollectionHistory(
		ctx,
		id,
	)

	if !connectorReadSucceeded(w, ctx, err) {
		return
	}

	response, err := toConnectorHistoryResponse(
		id,
		summaries,
	)
	if err != nil || ctx.Err() != nil {
		writeConnectorQueryFailure(w)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

// connectorReadSucceeded maps repository failures
// into bounded public management API errors.
//
// Cancellation takes precedence over repository
// error classification.
func connectorReadSucceeded(
	w http.ResponseWriter,
	ctx context.Context,
	err error,
) bool {
	switch {
	case ctx.Err() != nil:
		writeConnectorQueryFailure(w)

	case errors.Is(
		err,
		connectors.ErrConnectorNotFound,
	):
		writeDeviceError(
			w,
			http.StatusNotFound,
			"connector not found",
		)

	case errors.Is(
		err,
		connectors.ErrInvalidConnectorID,
	):
		writeInvalidConnectorID(w)

	case err != nil:
		writeConnectorQueryFailure(w)

	default:
		return true
	}

	return false
}

func writeInvalidConnectorQuery(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusBadRequest,
		"invalid connector query",
	)
}

func writeInvalidConnectorID(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusBadRequest,
		"invalid connector ID",
	)
}

func writeConnectorQueryFailure(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusInternalServerError,
		"connector query failed",
	)
}
