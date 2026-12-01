package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMonitoringHTTPSecurityCanonicalPaths(
	t *testing.T,
) {
	detail := monitoringChecksPath +
		"/" + testMonitoringResponseCheckID

	tests := []struct {
		name    string
		method  string
		path    string
		payload string
	}{
		{
			"repeated collection separator",
			http.MethodPost,
			"/api/v1/monitoring//checks",
			testMonitoringCreatePayload,
		},
		{
			"collection dot segment",
			http.MethodPost,
			"/api/v1/monitoring/./checks",
			testMonitoringCreatePayload,
		},
		{
			"collection parent segment",
			http.MethodPost,
			"/api/v1/monitoring/checks/../checks",
			testMonitoringCreatePayload,
		},
		{
			"encoded collection",
			http.MethodPost,
			"/api/v1/monitoring/%63hecks",
			testMonitoringCreatePayload,
		},
		{
			"encoded namespace",
			http.MethodPost,
			"/api/v1/%6donitoring/checks",
			testMonitoringCreatePayload,
		},
		{
			"collection trailing slash",
			http.MethodPost,
			monitoringChecksPath + "/",
			testMonitoringCreatePayload,
		},
		{
			"leading repeated separator",
			http.MethodPost,
			"/" + monitoringChecksPath,
			testMonitoringCreatePayload,
		},
		{
			"outside namespace normalization",
			http.MethodPost,
			"/other/.." + monitoringChecksPath,
			testMonitoringCreatePayload,
		},
		{
			"encoded dot segment",
			http.MethodPost,
			"/api/v1/monitoring/%2e/checks",
			testMonitoringCreatePayload,
		},
		{
			"encoded separator",
			http.MethodPost,
			"/api/v1/monitoring%2fchecks",
			testMonitoringCreatePayload,
		},
		{
			"replacement trailing slash",
			http.MethodPut,
			detail + "/",
			testMonitoringUpdatePayload(`"3"`),
		},
		{
			"replacement repeated separator",
			http.MethodPut,
			monitoringChecksPath + "//" +
				testMonitoringResponseCheckID,
			testMonitoringUpdatePayload(`"3"`),
		},
		{
			"encoded check identity",
			http.MethodPut,
			monitoringChecksPath + "/%65" +
				testMonitoringResponseCheckID[1:],
			testMonitoringUpdatePayload(`"3"`),
		},
		{
			"encoded enable action",
			http.MethodPost,
			detail + "/%65nable",
			testMonitoringLifecyclePayload,
		},
		{
			"enable dot segment",
			http.MethodPost,
			detail + "/./enable",
			testMonitoringLifecyclePayload,
		},
		{
			"disable trailing slash",
			http.MethodPost,
			detail + "/disable/",
			testMonitoringLifecyclePayload,
		},
		{
			"deletion trailing slash",
			http.MethodDelete,
			detail + "/?expected_revision=3",
			"",
		},
		{
			"deletion parent segment",
			http.MethodDelete,
			monitoringChecksPath + "/other/../" +
				testMonitoringResponseCheckID +
				"?expected_revision=3",
			"",
		},
		{
			"list trailing slash",
			http.MethodGet,
			monitoringChecksPath + "/",
			"",
		},
		{
			"history encoded action",
			http.MethodGet,
			detail + "/%68istory",
			"",
		},
		{
			"history repeated separator",
			http.MethodHead,
			detail + "//history",
			"",
		},
	}

	for _, mountedConsole := range []bool{
		false,
		true,
	} {
		name := "management only"

		if mountedConsole {
			name = "embedded console"
		}

		t.Run(name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					repository :=
						&monitoringLifecycleTestRepository{}

					handler := testMonitoringHTTPHandler(
						repository,
						testMonitoringHTTPSessionStore(),
					)

					consoleCalls := 0

					if mountedConsole {
						handler = mountWebConsole(
							handler,
							http.HandlerFunc(func(
								w http.ResponseWriter,
								r *http.Request,
							) {
								consoleCalls++

								w.WriteHeader(
									http.StatusNoContent,
								)
							}),
						)
					}

					for _, authenticated := range []bool{
						false,
						true,
					} {
						request :=
							newMonitoringMutationTestRequest(
								tt.method,
								tt.path,
								tt.payload,
							)

						expected :=
							http.StatusBadRequest

						if !authenticated {
							request.Header.Del(
								"Cookie",
							)

							expected =
								http.StatusUnauthorized
						}

						recorder :=
							httptest.NewRecorder()

						handler.ServeHTTP(
							recorder,
							request,
						)

						if recorder.Code != expected {
							t.Fatalf(
								"authenticated=%v: expected %d, got %d: %s",
								authenticated,
								expected,
								recorder.Code,
								recorder.Body.String(),
							)
						}

						if recorder.Header().Get(
							"Location",
						) != "" {
							t.Fatal("noncanonical path returned redirect")
						}

						if recorder.Header().Get(
							"Cache-Control",
						) != "no-store" {
							t.Fatal("missing cache protection")
						}

						if recorder.Header().Get(
							"Set-Cookie",
						) != "" {
							t.Fatal("rejected path modified session cookie")
						}

						if recorder.Header().Get(
							"Access-Control-Allow-Origin",
						) != "" {
							t.Fatal("unexpected cross-origin authorization")
						}
					}

					if consoleCalls != 0 {
						t.Fatal("monitoring alias reached console")
					}

					if repository.createCalls != 0 ||
						repository.updateCalls != 0 ||
						repository.enableCalls != 0 ||
						repository.deleteCalls != 0 ||
						repository.listCalls != 0 ||
						repository.getCalls != 0 ||
						repository.historyCalls != 0 {
						t.Fatal("noncanonical path reached repository")
					}
				})
			}
		})
	}
}

func TestMonitoringHTTPSecurityCanonicalControl(
	t *testing.T,
) {
	repository :=
		&monitoringLifecycleTestRepository{}

	repository.mutationStatus =
		testMonitoringMutationStatus(t, false)

	handler := testMonitoringHTTPHandler(
		repository,
		testMonitoringHTTPSessionStore(),
	)

	consoleCalls := 0

	handler = mountWebConsole(
		handler,
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			consoleCalls++

			w.WriteHeader(
				http.StatusNoContent,
			)
		}),
	)

	// A canonical authenticated mutation remains
	// available through the mounted management API.
	request := newMonitoringMutationTestRequest(
		http.MethodPost,
		monitoringChecksPath,
		testMonitoringCreatePayload,
	)

	recorder := httptest.NewRecorder()

	handler.ServeHTTP(
		recorder,
		request,
	)

	if recorder.Code != http.StatusCreated {
		t.Fatalf(
			"canonical mutation rejected: %d: %s",
			recorder.Code,
			recorder.Body.String(),
		)
	}

	if repository.createCalls != 1 ||
		consoleCalls != 0 {
		t.Fatal("canonical mutation dispatched incorrectly")
	}

	// Unrelated canonical frontend navigation
	// must continue reaching the web console.
	request = httptest.NewRequest(
		http.MethodGet,
		"https://127.0.0.1:8443/dashboard",
		nil,
	)

	recorder = httptest.NewRecorder()

	handler.ServeHTTP(
		recorder,
		request,
	)

	if recorder.Code != http.StatusNoContent ||
		consoleCalls != 1 {
		t.Fatal("ordinary console navigation was affected")
	}

	// Unknown canonical monitoring routes remain
	// ordinary HTTP routing errors.
	request = newMonitoringMutationTestRequest(
		http.MethodGet,
		"/api/v1/monitoring/unknown",
		"",
	)

	recorder = httptest.NewRecorder()

	handler.ServeHTTP(
		recorder,
		request,
	)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf(
			"unexpected unknown-route response: %d",
			recorder.Code,
		)
	}

	if consoleCalls != 1 {
		t.Fatal("unknown monitoring route reached console")
	}
}

func TestMonitoringSecurityNamespaceClassification(
	t *testing.T,
) {
	tests := []struct {
		path     string
		expected bool
	}{
		{"/api/v1/monitoring", true},
		{"/api/v1/monitoring/checks", true},
		{"/api/v1/monitoring//checks", true},
		{"//api/v1/monitoring/checks", true},
		{"/other/../api/v1/monitoring/checks", true},
		{"/api/v1/monitoring/../devices", true},
		{"/api/v1/monitoring-other", false},
		{"/api/v1/monitoring2/checks", false},
		{"/api/v1/devices", false},
		{"/api/v1/auth/login", false},
		{"/dashboard", false},
		{"/healthz", false},
		{"/", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if targetsMonitoringNamespace(
				tt.path,
			) != tt.expected {
				t.Fatal("incorrect monitoring namespace classification")
			}
		})
	}
}
