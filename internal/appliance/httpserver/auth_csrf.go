package httpserver

import "net/http"

const (
	authCSRFHeaderName  = "X-RackOS-CSRF"
	authCSRFHeaderValue = "1"
)

// requireAuthMutationCSRF preserves the POST-only
// security contract of authentication mutations.
func requireAuthMutationCSRF(
	next http.Handler,
) http.Handler {
	return requireMutationCSRF(
		http.MethodPost,
		next,
	)
}

// requireMutationCSRF protects a management mutation
// using its explicitly permitted HTTP method.
//
// This supplements administrator authentication
// and local management security.
func requireMutationCSRF(
	method string,
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.Header().Set(
			"Cache-Control",
			"no-store",
		)

		if r.Method != method {
			w.Header().Set(
				"Allow",
				method,
			)

			writeDeviceError(
				w,
				http.StatusMethodNotAllowed,
				"method not allowed",
			)
			return
		}

		// Trust the actual TLS connection, never
		// forwarded protocol headers.
		if r.TLS == nil {
			writeAuthCSRFFailure(w)
			return
		}

		// Administrative mutations require exactly
		// one explicit Origin header.
		origins := r.Header.Values("Origin")

		if len(origins) != 1 ||
			origins[0] == "" {
			writeAuthCSRFFailure(w)
			return
		}

		// Validate canonical management authority,
		// Origin and Fetch Metadata.
		if !isLocalManagementRequest(r) {
			writeAuthCSRFFailure(w)
			return
		}

		// Require exactly one canonical CSRF header.
		values := r.Header.Values(
			authCSRFHeaderName,
		)

		if len(values) != 1 ||
			values[0] != authCSRFHeaderValue {
			writeAuthCSRFFailure(w)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// Return a generic security rejection without
// reflecting untrusted request header values.
func writeAuthCSRFFailure(
	w http.ResponseWriter,
) {
	writeDeviceError(
		w,
		http.StatusForbidden,
		"authentication request forbidden",
	)
}
