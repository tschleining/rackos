package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/session"
)

// EnrollmentDecisionWriter defines the authenticated
// mutation required by enrollment management.
type EnrollmentDecisionWriter interface {
	DecideEnrollment(
		context.Context,
		string,
		session.Session,
		string,
		enrollment.PendingState,
	) (enrollment.EnrollmentView, error)
}

var _ EnrollmentDecisionWriter = (*enrollment.AdministrativeRepository)(nil)

var _ EnrollmentReader = (*enrollment.AdministrativeRepository)(nil)

// registerEnrollmentDecisionRoutes must only be
// called inside the authenticated management router.
func registerEnrollmentDecisionRoutes(
	mux *http.ServeMux,
	repository EnrollmentDecisionWriter,
) {
	for _, route := range []struct {
		action   string
		decision enrollment.PendingState
	}{
		{"approve", enrollment.StateApproved},
		{"reject", enrollment.StateRejected},
	} {
		path := "/api/v1/enrollments/{id}/" +
			route.action

		handler := http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				handleEnrollmentDecision(
					w,
					r,
					repository,
					route.action,
					route.decision,
				)
			},
		)

		mux.Handle(
			"POST "+path,
			requireAuthMutationCSRF(handler),
		)

		mux.HandleFunc(
			path,
			func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Allow", "POST")

				writeDeviceError(
					w,
					http.StatusMethodNotAllowed,
					"method not allowed",
				)
			},
		)
	}
}

func handleEnrollmentDecision(
	w http.ResponseWriter,
	r *http.Request,
	repository EnrollmentDecisionWriter,
	action string,
	decision enrollment.PendingState,
) {
	current, ok := authenticatedSession(
		r.Context(),
	)

	if !ok {
		writeDeviceError(
			w,
			http.StatusUnauthorized,
			"authentication required",
		)
		return
	}

	requestID := r.PathValue("id")

	// Mutations require their canonical path.
	// Encoded path aliases must not authorize
	// administrative state changes.
	expectedPath := "/api/v1/enrollments/" +
		requestID + "/" + action

	if r.URL.EscapedPath() != expectedPath {
		writeEnrollmentDecisionError(
			w,
			enrollment.ErrInvalidEnrollmentQuery,
		)
		return
	}

	if err := validateEmptyAuthMutation(r); err != nil {
		writeEnrollmentDecisionError(
			w,
			enrollment.ErrInvalidEnrollmentQuery,
		)
		return
	}

	// Credentials remain outside request context
	// and are never included in mutation responses.
	token, err := readSessionCookie(r)

	if err != nil {
		writeDeviceError(
			w,
			http.StatusUnauthorized,
			"authentication required",
		)
		return
	}

	ctx, cancel := context.WithTimeout(
		r.Context(),
		enrollmentRequestTimeout,
	)
	defer cancel()

	record, err := repository.DecideEnrollment(
		ctx,
		token,
		current,
		requestID,
		decision,
	)

	if err != nil {
		writeEnrollmentDecisionError(w, err)
		return
	}

	// The decision and its audit event have
	// committed successfully.
	writeDeviceJSON(
		w,
		http.StatusOK,
		record,
	)
}

func writeEnrollmentDecisionError(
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

	case errors.Is(
		err,
		enrollment.ErrInvalidEnrollmentQuery,
	), errors.Is(
		err,
		enrollment.ErrInvalidDecision,
	):
		writeDeviceError(
			w,
			http.StatusBadRequest,
			"invalid enrollment decision request",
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

	case errors.Is(
		err,
		enrollment.ErrDecisionUnavailable,
	):
		writeDeviceError(
			w,
			http.StatusConflict,
			"enrollment request is no longer eligible for a decision",
		)

	default:
		writeDeviceError(
			w,
			http.StatusInternalServerError,
			"enrollment decision failed",
		)
	}
}
