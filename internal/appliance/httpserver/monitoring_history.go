package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

// history retrieves a bounded page of persisted
// execution results across all revisions of an
// existing monitoring check.
//
// The repository owns check existence validation
// and history retrieval within one transaction.
//
// This handler does not execute monitoring checks
// or modify persisted monitoring state.
func (h *monitoringHandler) history(
	w http.ResponseWriter,
	r *http.Request,
) {
	id := r.PathValue("id")

	expectedPath := monitoringChecksPath +
		"/" + id + "/history"

	if r.URL.EscapedPath() != expectedPath ||
		(r.URL.ForceQuery && r.URL.RawQuery == "") {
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

	query, err := parseMonitoringHistoryQuery(
		id,
		r.URL.RawQuery,
	)

	if err != nil {
		writeInvalidMonitoringQuery(w)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		monitoringRequestTimeout,
	)
	defer cancel()

	page, err := h.repository.ListResults(
		ctx,
		id,
		query,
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

	case errors.Is(err, monitoring.ErrInvalidHistoryQuery):
		writeInvalidMonitoringQuery(w)
		return

	case err != nil:
		writeMonitoringQueryFailure(w)
		return
	}

	response, err := toMonitoringHistoryResponse(
		id,
		query,
		page,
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
