package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const (
	monitoringRequestTimeout = 5 * time.Second

	monitoringChecksPath = "/api/v1/monitoring/checks"
)

// MonitoringReader defines the read-only repository
// operations required by the monitoring management API.
//
// Administrative mutation operations are deliberately
// excluded from this interface.
type MonitoringReader interface {
	ListStatuses(
		context.Context,
	) ([]monitoring.CheckStatus, error)

	GetStatus(
		context.Context,
		string,
	) (monitoring.CheckStatus, error)

	ListResults(
		context.Context,
		string,
		monitoring.HistoryQuery,
	) (monitoring.HistoryPage, error)
}

var _ MonitoringReader = (*monitoring.Repository)(nil)

type monitoringHandler struct {
	repository MonitoringReader
}

// registerMonitoringRoutes registers read-only native
// monitoring endpoints.
//
// This function must only be called inside the
// authenticated management router.
func registerMonitoringRoutes(
	mux *http.ServeMux,
	repository MonitoringReader,
) {
	handler := &monitoringHandler{
		repository: repository,
	}

	mux.HandleFunc(
		"GET "+monitoringChecksPath,
		handler.list,
	)

	mux.HandleFunc(
		"GET "+monitoringChecksPath+"/{id}",
		handler.get,
	)

	mux.HandleFunc(
		"GET "+monitoringChecksPath+"/{id}/history",
		handler.history,
	)

	collectionAllow := "GET, HEAD"
	detailAllow := "GET, HEAD"

	methodNotAllowed := func(
		allow string,
	) http.HandlerFunc {
		return func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			w.Header().Set(
				"Allow",
				allow,
			)

			writeDeviceError(
				w,
				http.StatusMethodNotAllowed,
				"method not allowed",
			)
		}
	}

	if writer, ok := repository.(MonitoringConfigWriter); ok {
		registerMonitoringConfigRoutes(
			mux,
			writer,
		)

		collectionAllow += ", POST"
		detailAllow += ", PUT"
	}

	if writer, ok := repository.(MonitoringLifecycleWriter); ok {
		registerMonitoringLifecycleRoutes(
			mux,
			writer,
		)

		detailAllow += ", DELETE"

		mux.HandleFunc(
			monitoringChecksPath+"/{id}/enable",
			methodNotAllowed("POST"),
		)

		mux.HandleFunc(
			monitoringChecksPath+"/{id}/disable",
			methodNotAllowed("POST"),
		)
	}

	mux.HandleFunc(
		monitoringChecksPath,
		methodNotAllowed(collectionAllow),
	)

	mux.HandleFunc(
		monitoringChecksPath+"/{id}",
		methodNotAllowed(detailAllow),
	)

	mux.HandleFunc(
		monitoringChecksPath+"/{id}/history",
		methodNotAllowed("GET, HEAD"),
	)
}

func (h *monitoringHandler) list(
	w http.ResponseWriter,
	r *http.Request,
) {
	if r.URL.RawQuery != "" ||
		r.URL.ForceQuery ||
		r.URL.EscapedPath() != monitoringChecksPath {
		writeInvalidMonitoringQuery(w)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	statuses, err := h.repository.ListStatuses(ctx)

	if err != nil || ctx.Err() != nil {
		writeMonitoringQueryFailure(w)
		return
	}

	response, err := toMonitoringListResponse(
		statuses,
	)

	if err != nil {
		writeMonitoringQueryFailure(w)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func (h *monitoringHandler) get(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	if r.URL.RawQuery != "" ||
		r.URL.ForceQuery ||
		r.URL.EscapedPath() !=
			monitoringChecksPath+"/"+id {
		writeInvalidMonitoringQuery(w)
		return
	}

	if !monitoring.ValidCheckID(id) {
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid monitoring check ID",
		)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	status, err := h.repository.GetStatus(
		ctx,
		id,
	)

	if ctx.Err() != nil {
		writeMonitoringQueryFailure(w)
		return
	}

	switch {
	case errors.Is(err, monitoring.ErrCheckNotFound):
		writeDeviceError(
			w,
			http.StatusNotFound,
			"monitoring check not found",
		)
		return

	case errors.Is(err, monitoring.ErrInvalidCheckID):
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid monitoring check ID",
		)
		return

	case err != nil:
		writeMonitoringQueryFailure(w)
		return
	}

	// A repository response must correspond to
	// the requested monitoring identity.
	if status.Check.ID != id {
		writeMonitoringQueryFailure(w)
		return
	}

	response, err := toMonitoringStatusResponse(
		status,
	)

	if err != nil {
		writeMonitoringQueryFailure(w)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func writeInvalidMonitoringQuery(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusBadRequest,
		"invalid monitoring query",
	)
}

func writeMonitoringQueryFailure(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusInternalServerError,
		"monitoring query failed",
	)
}
