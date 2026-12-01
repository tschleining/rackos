package httpserver

import (
	"net/http"
	"path"
	"strings"
)

const monitoringNamespacePath = "/api/v1/monitoring"

// targetsMonitoringNamespace recognizes both direct
// monitoring paths and paths that would normalize
// into the monitoring namespace.
//
// Normalization is used only for classification.
// The original request path is never rewritten.
func targetsMonitoringNamespace(value string) bool {
	isMonitoring := func(candidate string) bool {
		return candidate == monitoringNamespacePath ||
			strings.HasPrefix(
				candidate,
				monitoringNamespacePath+"/",
			)
	}

	return isMonitoring(value) ||
		isMonitoring(path.Clean(value))
}

// rejectNoncanonicalMonitoringPaths must execute
// after administrator authentication and before
// ServeMux performs path normalization.
//
// Monitoring requests must use literal canonical
// paths without escaped aliases, repeated separators,
// trailing separators or dot segments.
func rejectNoncanonicalMonitoringPaths(
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if targetsMonitoringNamespace(r.URL.Path) {
			if r.URL.EscapedPath() != r.URL.Path ||
				path.Clean(r.URL.Path) != r.URL.Path {
				switch r.Method {
				case http.MethodGet, http.MethodHead:
					writeInvalidMonitoringQuery(w)

				default:
					writeMonitoringMutationError(
						w,
						errInvalidMonitoringRequest,
					)
				}

				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
