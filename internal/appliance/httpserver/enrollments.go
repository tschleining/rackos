package httpserver

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tschleining/rackos/internal/appliance/enrollment"
)

const enrollmentRequestTimeout = 5 * time.Second

// EnrollmentReader defines the read-only repository
// operations required by the enrollment management API.
type EnrollmentReader interface {
	ListEnrollments(
		context.Context,
		enrollment.EnrollmentQuery,
	) (enrollment.EnrollmentPage, error)

	GetEnrollment(
		context.Context,
		string,
	) (enrollment.EnrollmentView, error)
}

var _ EnrollmentReader = (*enrollment.PendingRepository)(nil)

type enrollmentListResponse struct {
	Enrollments []enrollment.EnrollmentView `json:"enrollments"`
	NextCursor  *string                     `json:"next_cursor"`
}

type enrollmentHandler struct {
	repository EnrollmentReader
}

// registerEnrollmentRoutes must only be called for
// an authenticated management router.
func registerEnrollmentRoutes(
	mux *http.ServeMux,
	repository EnrollmentReader,
) {
	handler := &enrollmentHandler{
		repository: repository,
	}

	mux.HandleFunc(
		"GET /api/v1/enrollments",
		handler.list,
	)

	mux.HandleFunc(
		"GET /api/v1/enrollments/{id}",
		handler.get,
	)

	methodNotAllowed := func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.Header().Set("Allow", "GET, HEAD")

		writeDeviceError(
			w,
			http.StatusMethodNotAllowed,
			"method not allowed",
		)
	}

	mux.HandleFunc(
		"/api/v1/enrollments",
		methodNotAllowed,
	)

	mux.HandleFunc(
		"/api/v1/enrollments/{id}",
		methodNotAllowed,
	)

	// Read-only repository implementations remain
	// supported but cannot expose mutation endpoints.
	if writer, ok := repository.(EnrollmentDecisionWriter); ok {
		registerEnrollmentDecisionRoutes(
			mux,
			writer,
		)
	}
}

func (h *enrollmentHandler) list(
	w http.ResponseWriter,
	r *http.Request,
) {
	query, err := parseEnrollmentQuery(
		r.URL.RawQuery,
	)

	if err != nil {
		writeEnrollmentError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		enrollmentRequestTimeout,
	)
	defer cancel()

	page, err := h.repository.ListEnrollments(
		ctx,
		query,
	)

	if err != nil {
		writeEnrollmentError(w, err)
		return
	}

	response := enrollmentListResponse{
		Enrollments: page.Items,
	}

	if response.Enrollments == nil {
		response.Enrollments =
			make([]enrollment.EnrollmentView, 0)
	}

	if page.NextCursor != nil {
		cursor := encodeEnrollmentCursor(
			*page.NextCursor,
		)

		response.NextCursor = &cursor
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		response,
	)
}

func (h *enrollmentHandler) get(
	w http.ResponseWriter,
	r *http.Request,
) {
	if r.URL.RawQuery != "" ||
		r.URL.ForceQuery {
		writeEnrollmentError(
			w,
			enrollment.ErrInvalidEnrollmentQuery,
		)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		enrollmentRequestTimeout,
	)
	defer cancel()

	record, err := h.repository.GetEnrollment(
		ctx,
		r.PathValue("id"),
	)

	if err != nil {
		writeEnrollmentError(w, err)
		return
	}

	writeDeviceJSON(
		w,
		http.StatusOK,
		record,
	)
}

func parseEnrollmentQuery(
	rawQuery string,
) (enrollment.EnrollmentQuery, error) {
	values, err := url.ParseQuery(rawQuery)

	if err != nil {
		return enrollment.EnrollmentQuery{},
			enrollment.ErrInvalidEnrollmentQuery
	}

	var result enrollment.EnrollmentQuery

	for key, entries := range values {
		if len(entries) != 1 ||
			entries[0] == "" {
			return enrollment.EnrollmentQuery{},
				enrollment.ErrInvalidEnrollmentQuery
		}

		value := entries[0]

		switch key {
		case "state":
			switch enrollment.PendingState(value) {
			case enrollment.StatePending,
				enrollment.StateApproved,
				enrollment.StateRejected,
				enrollment.StateExpired,
				enrollment.StateCompleted:

				result.State =
					enrollment.PendingState(value)

			default:
				return enrollment.EnrollmentQuery{},
					enrollment.ErrInvalidEnrollmentQuery
			}

		case "limit":
			limit, err := strconv.Atoi(value)

			if err != nil ||
				limit < 1 ||
				limit > enrollment.MaxEnrollmentPageSize ||
				strconv.Itoa(limit) != value {
				return enrollment.EnrollmentQuery{},
					enrollment.ErrInvalidEnrollmentQuery
			}

			result.Limit = limit

		case "cursor":
			cursor, err := decodeEnrollmentCursor(
				value,
			)

			if err != nil {
				return enrollment.EnrollmentQuery{}, err
			}

			result.After = &cursor

		default:
			return enrollment.EnrollmentQuery{},
				enrollment.ErrInvalidEnrollmentQuery
		}
	}

	return result, nil
}

// The cursor contains only a creation timestamp and
// nonsecret request identity.
//
// Clients must treat the representation as opaque.
func encodeEnrollmentCursor(
	cursor enrollment.EnrollmentCursor,
) string {
	return strconv.FormatInt(
		cursor.CreatedAtMillis,
		10,
	) + "." + cursor.ID
}

func decodeEnrollmentCursor(
	value string,
) (enrollment.EnrollmentCursor, error) {
	// At most 19 decimal timestamp digits,
	// one separator, and 32 hexadecimal digits.
	if len(value) > 52 {
		return enrollment.EnrollmentCursor{},
			enrollment.ErrInvalidEnrollmentQuery
	}

	timestamp, id, found := strings.Cut(
		value, ".",
	)

	if !found || len(id) != 32 {
		return enrollment.EnrollmentCursor{},
			enrollment.ErrInvalidEnrollmentQuery
	}

	millis, err := strconv.ParseInt(
		timestamp, 10, 64,
	)

	if err != nil ||
		millis <= 0 ||
		strconv.FormatInt(millis, 10) != timestamp {
		return enrollment.EnrollmentCursor{},
			enrollment.ErrInvalidEnrollmentQuery
	}

	decoded, err := hex.DecodeString(id)

	if err != nil ||
		len(decoded) != 16 ||
		hex.EncodeToString(decoded) != id {
		return enrollment.EnrollmentCursor{},
			enrollment.ErrInvalidEnrollmentQuery
	}

	return enrollment.EnrollmentCursor{
		CreatedAtMillis: millis,
		ID:              id,
	}, nil
}

func writeEnrollmentError(
	w http.ResponseWriter,
	err error,
) {
	switch {
	case errors.Is(
		err,
		enrollment.ErrInvalidEnrollmentQuery,
	):
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid enrollment query",
		)

	case errors.Is(
		err,
		enrollment.ErrEnrollmentNotFound,
	):
		writeDeviceError(
			w,
			http.StatusNotFound,
			"enrollment request not found",
		)

	default:
		writeDeviceError(
			w,
			http.StatusInternalServerError,
			"enrollment query failed",
		)
	}
}
