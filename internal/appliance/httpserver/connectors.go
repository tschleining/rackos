package httpserver

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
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

// ConnectorWriter combines the authorized
// connector configuration and credential operations.
type ConnectorWriter interface {
	ConnectorConfigWriter
	ConnectorCredentialWriter
}

var _ ConnectorWriter = (*connectors.AdministrativeRepository)(nil)

// registerConnectorRoutes registers the complete
// connector management API.
//
// A missing writer leaves the connector API
// available in read-only mode.
//
// Registration must occur inside the authenticated
// management router.
func registerConnectorRoutes(
	mux *http.ServeMux,
	reader ConnectorReader,
	writer ConnectorWriter,
) {
	registerConnectorReadRoutes(mux, reader)

	collectionAllow := "GET, HEAD"
	detailAllow := "GET, HEAD"

	if writer != nil {
		registerConnectorConfigRoutes(mux, writer)
		registerConnectorCredentialRoutes(mux, writer)

		collectionAllow += ", POST"
		detailAllow += ", PUT, DELETE"

		mux.HandleFunc(
			connectorsPath+"/{id}/enable",
			connectorMethodNotAllowed("POST"),
		)

		mux.HandleFunc(
			connectorsPath+"/{id}/disable",
			connectorMethodNotAllowed("POST"),
		)

		mux.HandleFunc(
			connectorsPath+"/{id}/credentials",
			connectorMethodNotAllowed("PUT, DELETE"),
		)
	}

	mux.HandleFunc(
		connectorsPath,
		connectorMethodNotAllowed(collectionAllow),
	)

	mux.HandleFunc(
		connectorsPath+"/{id}",
		connectorMethodNotAllowed(detailAllow),
	)

	mux.HandleFunc(
		connectorsPath+"/{id}/history",
		connectorMethodNotAllowed("GET, HEAD"),
	)

	// Unknown connector endpoints must not fall
	// through to unrelated management handlers.
	mux.HandleFunc(
		connectorsPath+"/",
		func(w http.ResponseWriter, r *http.Request) {
			writeDeviceError(
				w,
				http.StatusNotFound,
				"connector endpoint not found",
			)
		},
	)
}

func connectorMethodNotAllowed(
	allow string,
) http.HandlerFunc {
	return func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.Header().Set("Allow", allow)

		writeDeviceError(
			w,
			http.StatusMethodNotAllowed,
			"method not allowed",
		)
	}
}

// targetsConnectorNamespace recognizes direct
// connector paths and paths that would normalize
// into the connector namespace.
//
// Normalization is used only for classification.
// The incoming request is never rewritten.
func targetsConnectorNamespace(value string) bool {
	isConnector := func(candidate string) bool {
		return candidate == connectorsPath ||
			strings.HasPrefix(
				candidate,
				connectorsPath+"/",
			)
	}

	return isConnector(value) ||
		isConnector(path.Clean(value))
}

// rejectNoncanonicalConnectorPaths must execute
// after administrator authentication and before
// ServeMux performs path normalization.
func rejectNoncanonicalConnectorPaths(
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if targetsConnectorNamespace(r.URL.Path) {
			if r.URL.EscapedPath() != r.URL.Path ||
				path.Clean(r.URL.Path) != r.URL.Path {

				switch r.Method {
				case http.MethodGet, http.MethodHead:
					writeInvalidConnectorQuery(w)

				default:
					writeConnectorMutationError(
						w,
						errInvalidConnectorRequest,
					)
				}

				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
