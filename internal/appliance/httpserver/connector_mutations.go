package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// ConnectorConfigWriter defines the authorized
// administrative configuration and lifecycle
// operations exposed by connector management.
//
// Credential mutations are deliberately excluded.
type ConnectorConfigWriter interface {
	CreateConnector(
		context.Context,
		string,
		session.Session,
		connectors.ConnectorConfig,
	) (connectors.ConnectorCredentialState, error)

	UpdateConnector(
		context.Context,
		string,
		session.Session,
		string,
		int64,
		connectors.ConnectorConfig,
	) (connectors.ConnectorCredentialState, error)

	SetConnectorEnabled(
		context.Context,
		string,
		session.Session,
		string,
		int64,
		bool,
	) (connectors.ConnectorCredentialState, error)

	DeleteConnector(
		context.Context,
		string,
		session.Session,
		string,
		int64,
	) error
}

var _ ConnectorConfigWriter = (*connectors.AdministrativeRepository)(nil)

type connectorMutationHandler struct {
	repository ConnectorConfigWriter
}

// registerConnectorConfigRoutes must only be
// called within the authenticated management router.
//
// Each administrative mutation independently
// requires the existing CSRF protection middleware.
func registerConnectorConfigRoutes(
	mux *http.ServeMux,
	repository ConnectorConfigWriter,
) {
	handler := &connectorMutationHandler{
		repository: repository,
	}

	mux.Handle(
		"POST "+connectorsPath,
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.create),
		),
	)

	mux.Handle(
		"PUT "+connectorsPath+"/{id}",
		requireMutationCSRF(
			http.MethodPut,
			http.HandlerFunc(handler.update),
		),
	)

	mux.Handle(
		"POST "+connectorsPath+"/{id}/enable",
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.enable),
		),
	)

	mux.Handle(
		"POST "+connectorsPath+"/{id}/disable",
		requireMutationCSRF(
			http.MethodPost,
			http.HandlerFunc(handler.disable),
		),
	)

	mux.Handle(
		"DELETE "+connectorsPath+"/{id}",
		requireMutationCSRF(
			http.MethodDelete,
			http.HandlerFunc(handler.delete),
		),
	)
}

// connectorMutationCredentials retrieves the
// authenticated administrator session, original
// session token and canonical connector identity.
//
// Persistent authorization is independently
// revalidated by the administrative repository.
func connectorMutationCredentials(
	r *http.Request,
	creation bool,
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

	id := ""
	expectedPath := connectorsPath

	if !creation {
		id = r.PathValue("id")

		if !connectors.ValidConnectorID(id) {
			return session.Session{},
				"",
				"",
				connectors.ErrInvalidConnectorID
		}

		expectedPath += "/" + id + suffix
	}

	if r.URL.EscapedPath() != expectedPath {
		return session.Session{},
			"",
			"",
			errInvalidConnectorRequest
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
func (h *connectorMutationHandler) create(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.mutateConfiguration(w, r, false)
}

func (h *connectorMutationHandler) update(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.mutateConfiguration(w, r, true)
}

func (h *connectorMutationHandler) mutateConfiguration(
	w http.ResponseWriter,
	r *http.Request,
	update bool,
) {
	current, token, id, err :=
		connectorMutationCredentials(
			r,
			!update,
			"",
		)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	request, err := decodeConnectorConfigRequest(
		w,
		r,
		update,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	var state connectors.ConnectorCredentialState

	if update {
		state, err = h.repository.UpdateConnector(
			ctx,
			token,
			current,
			id,
			request.expectedRevision,
			request.config,
		)
	} else {
		state, err = h.repository.CreateConnector(
			ctx,
			token,
			current,
			request.config,
		)
	}

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	if update {
		if !validConnectorMutationRevision(
			state,
			id,
			request.expectedRevision,
		) {
			writeConnectorMutationError(
				w,
				errInvalidConnectorResponse,
			)
			return
		}

		expectedConfig := request.config

		// Ordinary updates preserve the enabled
		// state owned by the repository.
		expectedConfig.Enabled =
			state.Connector.Config.Enabled

		if state.Connector.Config != expectedConfig {
			writeConnectorMutationError(
				w,
				errInvalidConnectorResponse,
			)
			return
		}
	} else {
		if state.Connector.Revision != 1 ||
			state.Connector.Config != request.config ||
			state.Connector.Config.Enabled ||
			state.Provisioned ||
			state.Generation != 0 {
			writeConnectorMutationError(
				w,
				errInvalidConnectorResponse,
			)
			return
		}
	}

	response, err := toConnectorConfigResponse(
		state,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	code := http.StatusOK

	if !update {
		code = http.StatusCreated

		w.Header().Set(
			"Location",
			connectorsPath+"/"+response.ID,
		)
	}

	writeDeviceJSON(
		w,
		code,
		response,
	)
}

// validConnectorMutationRevision permits only
// the requested revision or its immediate successor.
//
// Subtraction is performed only after validating
// the lower bound to avoid integer overflow.
func validConnectorMutationRevision(
	state connectors.ConnectorCredentialState,
	id string,
	expectedRevision int64,
) bool {
	revision := state.Connector.Revision

	return expectedRevision > 0 &&
		state.Connector.ID == id &&
		revision >= expectedRevision &&
		revision-expectedRevision <= 1
}
func (h *connectorMutationHandler) enable(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.setEnabled(w, r, true)
}

func (h *connectorMutationHandler) disable(
	w http.ResponseWriter,
	r *http.Request,
) {
	h.setEnabled(w, r, false)
}

func (h *connectorMutationHandler) setEnabled(
	w http.ResponseWriter,
	r *http.Request,
	enabled bool,
) {
	suffix := "/disable"

	if enabled {
		suffix = "/enable"
	}

	current, token, id, err :=
		connectorMutationCredentials(
			r,
			false,
			suffix,
		)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	revision, err := decodeConnectorRevisionRequest(
		w,
		r,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	state, err := h.repository.SetConnectorEnabled(
		ctx,
		token,
		current,
		id,
		revision,
		enabled,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	if !validConnectorMutationRevision(
		state,
		id,
		revision,
	) || state.Connector.Config.Enabled != enabled {
		writeConnectorMutationError(
			w,
			errInvalidConnectorResponse,
		)
		return
	}

	response, err := toConnectorConfigResponse(
		state,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}
func (h *connectorMutationHandler) delete(
	w http.ResponseWriter,
	r *http.Request,
) {
	current, token, id, err :=
		connectorMutationCredentials(
			r,
			false,
			"",
		)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	revision, err :=
		decodeConnectorDeleteRequest(r)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	err = h.repository.DeleteConnector(
		ctx,
		token,
		current,
		id,
		revision,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	// Connector deletion, cascading record
	// deletion and audit recording have committed.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	w.WriteHeader(http.StatusNoContent)
}

// writeConnectorMutationError translates bounded
// internal error classifications into public
// management API responses.
//
// Repository diagnostics and submitted values must
// never be reflected in HTTP error messages.
func writeConnectorMutationError(
	w http.ResponseWriter,
	err error,
) {
	var code int
	var message string

	switch {
	case errors.Is(err, session.ErrInvalidSession):
		code = http.StatusUnauthorized
		message = "authentication required"

	case errors.Is(err, errConnectorRequestTooLarge):
		code = http.StatusRequestEntityTooLarge
		message = "connector request too large"

	case errors.Is(err, errUnsupportedConnectorMediaType):
		code = http.StatusUnsupportedMediaType
		message = "unsupported connector media type"

	case errors.Is(err, connectors.ErrInvalidConnectorID):
		code = http.StatusBadRequest
		message = "invalid connector ID"

	case errors.Is(err, errInvalidConnectorRequest),
		errors.Is(err, connectors.ErrInvalidConnectorMutation):
		code = http.StatusBadRequest
		message = "invalid connector request"

	case errors.Is(err, connectors.ErrConnectorNotFound):
		code = http.StatusNotFound
		message = "connector not found"

	case errors.Is(err, connectors.ErrConnectorRevisionConflict):
		code = http.StatusConflict
		message = "connector revision conflict"

	case errors.Is(err, connectors.ErrConnectorRevisionExhausted):
		code = http.StatusConflict
		message = "connector revision exhausted"

	case errors.Is(err, connectors.ErrConnectorLimit):
		code = http.StatusConflict
		message = "connector capacity reached"

	case errors.Is(err, connectors.ErrConnectorCredentialRequired):
		code = http.StatusConflict
		message = "connector credentials required"

	case errors.Is(err, connectors.ErrCredentialReplacementRequired):
		code = http.StatusConflict
		message = "connector credential replacement required"

	default:
		code = http.StatusInternalServerError
		message = "connector mutation failed"
	}

	writeDeviceError(
		w,
		code,
		message,
	)
}

// ConnectorCredentialWriter defines the authorized
// credential lifecycle operations exposed through
// the connector management API.
type ConnectorCredentialWriter interface {
	ReplaceCredentials(
		context.Context,
		string,
		session.Session,
		string,
		int64,
		connectors.ConnectorConfig,
		connectors.CertificateTrustConfig,
		[]byte,
	) (connectors.ConnectorCredentialState, error)

	RemoveCredentials(
		context.Context,
		string,
		session.Session,
		string,
		int64,
	) (connectors.ConnectorCredentialState, error)
}

var _ ConnectorCredentialWriter = (*connectors.AdministrativeRepository)(nil)

type connectorCredentialMutationHandler struct {
	repository ConnectorCredentialWriter
}

// registerConnectorCredentialRoutes must only be
// called within the authenticated management router.
//
// Credential provisioning, replacement and removal
// require the existing mutation CSRF protection.
func registerConnectorCredentialRoutes(
	mux *http.ServeMux,
	repository ConnectorCredentialWriter,
) {
	handler := &connectorCredentialMutationHandler{
		repository: repository,
	}

	path := connectorsPath + "/{id}/credentials"

	mux.Handle(
		"PUT "+path,
		requireMutationCSRF(
			http.MethodPut,
			http.HandlerFunc(handler.replace),
		),
	)

	mux.Handle(
		"DELETE "+path,
		requireMutationCSRF(
			http.MethodDelete,
			http.HandlerFunc(handler.remove),
		),
	)
}

// replace provisions or replaces connector
// credentials using the authorized administrative
// repository.
//
// Plaintext credential buffers remain owned by the
// request and are cleared when the handler returns.
func (h *connectorCredentialMutationHandler) replace(
	w http.ResponseWriter,
	r *http.Request,
) {
	current, token, id, err :=
		connectorMutationCredentials(
			r,
			false,
			"/credentials",
		)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	request, err := decodeConnectorCredentialRequest(
		w,
		r,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	defer request.clearSensitiveData()

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	state, err := h.repository.ReplaceCredentials(
		ctx,
		token,
		current,
		id,
		request.expectedRevision,
		request.config,
		request.trust,
		request.plaintext,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	// Credential replacement is never a no-op.
	// A successful operation consumes exactly
	// one configuration revision.
	if !validConnectorMutationRevision(
		state,
		id,
		request.expectedRevision,
	) ||
		state.Connector.Revision ==
			request.expectedRevision ||
		!state.Provisioned ||
		state.Generation < 1 ||
		state.Connector.Config.Enabled ||
		state.Connector.Config != request.config {
		writeConnectorMutationError(
			w,
			errInvalidConnectorResponse,
		)
		return
	}

	response, err := toConnectorConfigResponse(
		state,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

// remove removes protected connector credentials
// without deleting the connector configuration.
//
// Removing already absent credentials may be an
// authorized no-op.
func (h *connectorCredentialMutationHandler) remove(
	w http.ResponseWriter,
	r *http.Request,
) {
	current, token, id, err :=
		connectorMutationCredentials(
			r,
			false,
			"/credentials",
		)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	revision, err :=
		decodeConnectorDeleteRequest(r)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		connectorRequestTimeout,
	)
	defer cancel()

	state, err := h.repository.RemoveCredentials(
		ctx,
		token,
		current,
		id,
		revision,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	if !validConnectorMutationRevision(
		state,
		id,
		revision,
	) ||
		state.Provisioned ||
		state.Connector.Config.Enabled {
		writeConnectorMutationError(
			w,
			errInvalidConnectorResponse,
		)
		return
	}

	response, err := toConnectorConfigResponse(
		state,
	)

	if err != nil {
		writeConnectorMutationError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}
