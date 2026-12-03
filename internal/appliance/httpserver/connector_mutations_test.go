package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type connectorMutationTestRepository struct {
	state connectors.ConnectorCredentialState
	err   error

	calls     int
	operation string

	id       string
	revision int64
	config   connectors.ConnectorConfig
	enabled  bool

	expected      session.Session
	tokenReceived bool

	requestContext context.Context
	hasDeadline    bool
}

var _ ConnectorConfigWriter = (*connectorMutationTestRepository)(nil)

func (r *connectorMutationTestRepository) capture(
	ctx context.Context,
	token string,
	expected session.Session,
	operation string,
) {
	r.calls++
	r.operation = operation
	r.expected = expected
	r.tokenReceived = token != ""

	r.requestContext = ctx
	_, r.hasDeadline = ctx.Deadline()
}

func (r *connectorMutationTestRepository) CreateConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	cfg connectors.ConnectorConfig,
) (connectors.ConnectorCredentialState, error) {
	r.capture(ctx, token, expected, "create")

	r.config = cfg

	return r.state, r.err
}

func (r *connectorMutationTestRepository) UpdateConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
	cfg connectors.ConnectorConfig,
) (connectors.ConnectorCredentialState, error) {
	r.capture(ctx, token, expected, "update")

	r.id = id
	r.revision = revision
	r.config = cfg

	return r.state, r.err
}

func (r *connectorMutationTestRepository) SetConnectorEnabled(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
	enabled bool,
) (connectors.ConnectorCredentialState, error) {
	operation := "disable"

	if enabled {
		operation = "enable"
	}

	r.capture(ctx, token, expected, operation)

	r.id = id
	r.revision = revision
	r.enabled = enabled

	return r.state, r.err
}

func (r *connectorMutationTestRepository) DeleteConnector(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
) error {
	r.capture(ctx, token, expected, "delete")

	r.id = id
	r.revision = revision

	return r.err
}
func newConnectorMutationTestHandler(
	repository ConnectorConfigWriter,
	validator SessionValidator,
) http.Handler {
	mux := http.NewServeMux()

	registerConnectorConfigRoutes(
		mux,
		repository,
	)

	return requireAuthenticatedSession(
		validator,
		mux,
	)
}

func newConnectorMutationTestRequest(
	method string,
	path string,
	payload string,
) *http.Request {
	const origin = "https://127.0.0.1:8443"

	request := httptest.NewRequest(
		method,
		origin+path,
		strings.NewReader(payload),
	)

	request.Header.Set(
		"Content-Type",
		"application/json",
	)

	request.Header.Set(
		"Origin",
		origin,
	)

	request.Header.Set(
		authCSRFHeaderName,
		authCSRFHeaderValue,
	)

	addMonitoringHTTPTestCookie(request)

	return request
}
func TestConnectorMutationSuccess(t *testing.T) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	tests := []struct {
		operation string
		method    string
		path      string
		payload   string
		code      int
		revision  int64
		enabled   bool
	}{
		{
			operation: "create",
			method:    http.MethodPost,
			path:      connectorsPath,
			payload:   testConnectorConfigRequestJSON,
			code:      http.StatusCreated,
		},
		{
			operation: "update",
			method:    http.MethodPut,
			path:      detail,

			payload: testConnectorUpdateRequestJSON(
				`"3"`,
			),

			code:     http.StatusOK,
			revision: 3,
			enabled:  true,
		},
		{
			operation: "enable",
			method:    http.MethodPost,
			path:      detail + "/enable",
			payload:   `{"expected_revision":"3"}`,
			code:      http.StatusOK,
			revision:  3,
			enabled:   true,
		},
		{
			operation: "disable",
			method:    http.MethodPost,
			path:      detail + "/disable",
			payload:   `{"expected_revision":"3"}`,
			code:      http.StatusOK,
			revision:  3,
		},
		{
			operation: "delete",
			method:    http.MethodDelete,

			path: detail +
				"?expected_revision=3",

			code:     http.StatusNoContent,
			revision: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.operation, func(t *testing.T) {
			state := testConnectorResponseState()

			if tt.operation != "create" {
				state.Connector.Revision = 4
				state.Connector.Config.Enabled =
					tt.enabled

				state.Provisioned = true
				state.Generation = 1
			}

			repository :=
				&connectorMutationTestRepository{
					state: state,
				}

			store := testMonitoringHTTPSessionStore()

			handler := newConnectorMutationTestHandler(
				repository,
				store,
			)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			if recorder.Code != tt.code {
				t.Fatalf(
					"expected %d, got %d: %s",
					tt.code,
					recorder.Code,
					recorder.Body.String(),
				)
			}

			if repository.calls != 1 ||
				repository.operation != tt.operation ||
				repository.expected != store.current ||
				!repository.tokenReceived {
				t.Fatal("incorrect authorized mutation invocation")
			}

			if repository.revision != tt.revision {
				t.Fatal("incorrect expected revision")
			}

			if tt.operation != "create" &&
				repository.id != testConnectorResponseID {
				t.Fatal("incorrect mutation identity")
			}

			if tt.operation == "create" ||
				tt.operation == "update" {
				expectedConfig := state.Connector.Config
				expectedConfig.Enabled = false

				if repository.config != expectedConfig {
					t.Fatal("incorrect submitted configuration")
				}
			}

			if tt.operation == "enable" ||
				tt.operation == "disable" {
				if repository.enabled != tt.enabled {
					t.Fatal("incorrect enabled-state mutation")
				}
			}

			if !repository.hasDeadline ||
				!errors.Is(
					repository.requestContext.Err(),
					context.Canceled,
				) {
				t.Fatal("incorrect mutation context lifecycle")
			}

			if recorder.Header().Get("Cache-Control") !=
				"no-store" ||
				recorder.Header().Get("Set-Cookie") != "" {
				t.Fatal("mutation changed session or cache policy")
			}

			location := recorder.Header().Get(
				"Location",
			)

			if tt.operation == "create" {
				if location != detail {
					t.Fatal("incorrect creation Location")
				}
			} else if location != "" {
				t.Fatal("unexpected mutation Location")
			}

			if tt.operation == "delete" {
				if recorder.Body.Len() != 0 {
					t.Fatal("deletion returned a response body")
				}

				return
			}

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			var response connectorConfigResponse

			if err := json.Unmarshal(
				recorder.Body.Bytes(),
				&response,
			); err != nil {
				t.Fatal(err)
			}

			expectedResponse, err :=
				toConnectorConfigResponse(state)

			if err != nil {
				t.Fatal(err)
			}

			if response != expectedResponse {
				t.Fatal("incorrect committed connector response")
			}
		})
	}
}
func TestConnectorMutationNoOp(t *testing.T) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	tests := []struct {
		method  string
		path    string
		payload string
		enabled bool
	}{
		{
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),
			false,
		},
		{
			http.MethodPost,
			detail + "/disable",
			`{"expected_revision":"3"}`,
			false,
		},
		{
			http.MethodPost,
			detail + "/enable",
			`{"expected_revision":"3"}`,
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			state := testConnectorResponseState()

			state.Connector.Revision = 3
			state.Connector.Config.Enabled = tt.enabled
			state.Provisioned = true
			state.Generation = 1

			repository :=
				&connectorMutationTestRepository{
					state: state,
				}

			handler := newConnectorMutationTestHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				http.StatusOK,
			)

			object := decodeConnectorReadObject(
				t,
				recorder,
			)

			if string(object["revision"]) != `"3"` ||
				repository.calls != 1 {
				t.Fatal("authorized no-op was not preserved")
			}
		})
	}
}
func TestConnectorMutationAccessPolicy(t *testing.T) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	operations := []struct {
		method  string
		path    string
		payload string
	}{
		{
			http.MethodPost,
			connectorsPath,
			testConnectorConfigRequestJSON,
		},
		{
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),
		},
		{
			http.MethodPost,
			detail + "/enable",
			`{"expected_revision":"3"}`,
		},
		{
			http.MethodPost,
			detail + "/disable",
			`{"expected_revision":"3"}`,
		},
		{
			http.MethodDelete,
			detail + "?expected_revision=3",
			"",
		},
	}

	tests := []struct {
		name   string
		change func(*http.Request)
		code   int
	}{
		{
			"anonymous",
			func(r *http.Request) {
				r.Header.Del("Cookie")
			},
			http.StatusUnauthorized,
		},
		{
			"missing origin",
			func(r *http.Request) {
				r.Header.Del("Origin")
			},
			http.StatusForbidden,
		},
		{
			"foreign origin",
			func(r *http.Request) {
				r.Header.Set(
					"Origin",
					"https://example.com",
				)
			},
			http.StatusForbidden,
		},
		{
			"missing CSRF",
			func(r *http.Request) {
				r.Header.Del(authCSRFHeaderName)
			},
			http.StatusForbidden,
		},
		{
			"duplicate CSRF",
			func(r *http.Request) {
				r.Header.Add(
					authCSRFHeaderName,
					authCSRFHeaderValue,
				)
			},
			http.StatusForbidden,
		},
		{
			"invalid CSRF",
			func(r *http.Request) {
				r.Header.Set(
					authCSRFHeaderName,
					"invalid",
				)
			},
			http.StatusForbidden,
		},
		{
			"cross-site request",
			func(r *http.Request) {
				r.Header.Set(
					"Sec-Fetch-Site",
					"cross-site",
				)
			},
			http.StatusForbidden,
		},
	}

	for _, operation := range operations {
		t.Run(
			operation.method+" "+operation.path,
			func(t *testing.T) {
				for _, tt := range tests {
					t.Run(tt.name, func(t *testing.T) {
						repository :=
							&connectorMutationTestRepository{}

						handler :=
							newConnectorMutationTestHandler(
								repository,
								testMonitoringHTTPSessionStore(),
							)

						request :=
							newConnectorMutationTestRequest(
								operation.method,
								operation.path,
								operation.payload,
							)

						tt.change(request)

						recorder := httptest.NewRecorder()

						handler.ServeHTTP(
							recorder,
							request,
						)

						requireConnectorReadStatus(
							t,
							recorder,
							tt.code,
						)

						if repository.calls != 0 {
							t.Fatal("unauthorized mutation reached repository")
						}
					})
				}
			},
		)
	}
}
func TestConnectorMutationRejectsInvalidRequests(
	t *testing.T,
) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	tests := []struct {
		name    string
		method  string
		path    string
		payload string
		code    int
	}{
		{
			"malformed creation",
			http.MethodPost,
			connectorsPath,
			`{`,
			http.StatusBadRequest,
		},
		{
			"oversized creation",
			http.MethodPost,
			connectorsPath,
			strings.Repeat(
				" ",
				maxConnectorConfigRequestBytes+1,
			),
			http.StatusRequestEntityTooLarge,
		},
		{
			"missing update revision",
			http.MethodPut,
			detail,
			testConnectorConfigRequestJSON,
			http.StatusBadRequest,
		},
		{
			"invalid identity",
			http.MethodPut,
			connectorsPath + "/invalid",
			testConnectorUpdateRequestJSON(`"3"`),
			http.StatusBadRequest,
		},
		{
			"escaped identity",
			http.MethodPut,
			connectorsPath + "/" +
				strings.Replace(
					testConnectorResponseID,
					"-",
					"%2D",
					1,
				),
			testConnectorUpdateRequestJSON(`"3"`),
			http.StatusBadRequest,
		},
		{
			"missing enable revision",
			http.MethodPost,
			detail + "/enable",
			`{}`,
			http.StatusBadRequest,
		},
		{
			"invalid disable revision",
			http.MethodPost,
			detail + "/disable",
			`{"expected_revision":3}`,
			http.StatusBadRequest,
		},
		{
			"missing deletion revision",
			http.MethodDelete,
			detail,
			"",
			http.StatusBadRequest,
		},
		{
			"unexpected deletion body",
			http.MethodDelete,
			detail + "?expected_revision=3",
			`{}`,
			http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository :=
				&connectorMutationTestRepository{}

			handler := newConnectorMutationTestHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			if repository.calls != 0 {
				t.Fatal("invalid mutation reached repository")
			}
		})
	}
}
func TestConnectorMutationRepositoryErrors(
	t *testing.T,
) {
	tests := []struct {
		err     error
		code    int
		message string
	}{
		{
			session.ErrInvalidSession,
			http.StatusUnauthorized,
			"authentication required",
		},
		{
			connectors.ErrInvalidConnectorID,
			http.StatusBadRequest,
			"invalid connector ID",
		},
		{
			connectors.ErrInvalidConnectorMutation,
			http.StatusBadRequest,
			"invalid connector request",
		},
		{
			connectors.ErrConnectorNotFound,
			http.StatusNotFound,
			"connector not found",
		},
		{
			connectors.ErrConnectorRevisionConflict,
			http.StatusConflict,
			"connector revision conflict",
		},
		{
			connectors.ErrConnectorRevisionExhausted,
			http.StatusConflict,
			"connector revision exhausted",
		},
		{
			connectors.ErrConnectorLimit,
			http.StatusConflict,
			"connector capacity reached",
		},
		{
			connectors.ErrConnectorCredentialRequired,
			http.StatusConflict,
			"connector credentials required",
		},
		{
			connectors.ErrCredentialReplacementRequired,
			http.StatusConflict,
			"connector credential replacement required",
		},
		{
			connectors.ErrConnectorAuditFailure,
			http.StatusInternalServerError,
			"connector mutation failed",
		},
		{
			context.DeadlineExceeded,
			http.StatusInternalServerError,
			"connector mutation failed",
		},
		{
			errors.New(
				"synthetic private repository diagnostic",
			),
			http.StatusInternalServerError,
			"connector mutation failed",
		},
	}

	detail := connectorsPath +
		"/" + testConnectorResponseID

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			repository :=
				&connectorMutationTestRepository{
					err: tt.err,
				}

			handler := newConnectorMutationTestHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newConnectorMutationTestRequest(
				http.MethodPut,
				detail,
				testConnectorUpdateRequestJSON(`"3"`),
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			if repository.calls != 1 {
				t.Fatal("incorrect repository invocation count")
			}

			if !strings.Contains(
				recorder.Body.String(),
				tt.message,
			) {
				t.Fatal("incorrect public mutation error")
			}

			if strings.Contains(
				recorder.Body.String(),
				"synthetic private repository diagnostic",
			) {
				t.Fatal("internal repository diagnostic exposed")
			}

			if recorder.Header().Get("Location") != "" {
				t.Fatal("failed mutation returned Location")
			}
		})
	}
}
func TestConnectorMutationRejectsInvalidResponse(
	t *testing.T,
) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	tests := []struct {
		name    string
		method  string
		path    string
		payload string

		change func(
			*connectors.ConnectorCredentialState,
		)
	}{
		{
			"incorrect creation revision",
			http.MethodPost,
			connectorsPath,
			testConnectorConfigRequestJSON,

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 2
			},
		},
		{
			"creation provisioned credentials",
			http.MethodPost,
			connectorsPath,
			testConnectorConfigRequestJSON,

			func(s *connectors.ConnectorCredentialState) {
				s.Provisioned = true
				s.Generation = 1
			},
		},
		{
			"unrelated update identity",
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 4

				s.Connector.ID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"obsolete update revision",
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 2
			},
		},
		{
			"unexpected revision jump",
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 5
			},
		},
		{
			"unexpected configuration",
			http.MethodPut,
			detail,
			testConnectorUpdateRequestJSON(`"3"`),

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 4
				s.Connector.Config.Port = 443
			},
		},
		{
			"enable returned disabled configuration",
			http.MethodPost,
			detail + "/enable",
			`{"expected_revision":"3"}`,

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 4
				s.Provisioned = true
				s.Generation = 1
			},
		},
		{
			"enable returned unprovisioned configuration",
			http.MethodPost,
			detail + "/enable",
			`{"expected_revision":"3"}`,

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 4
				s.Connector.Config.Enabled = true
			},
		},
		{
			"disable returned enabled configuration",
			http.MethodPost,
			detail + "/disable",
			`{"expected_revision":"3"}`,

			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 4
				s.Connector.Config.Enabled = true
				s.Provisioned = true
				s.Generation = 1
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testConnectorResponseState()

			tt.change(&state)

			repository :=
				&connectorMutationTestRepository{
					state: state,
				}

			handler := newConnectorMutationTestHandler(
				repository,
				testMonitoringHTTPSessionStore(),
			)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				http.StatusInternalServerError,
			)

			if repository.calls != 1 {
				t.Fatal("unexpected repository invocation count")
			}

			if recorder.Header().Get("Location") != "" {
				t.Fatal("invalid response returned Location")
			}

			object := decodeConnectorReadObject(
				t,
				recorder,
			)

			for _, field := range []string{
				"id",
				"revision",
				"credentials_provisioned",
			} {
				if _, exists := object[field]; exists {
					t.Fatal("invalid mutation returned partial state")
				}
			}
		})
	}
}

type connectorCredentialMutationTestRepository struct {
	connectorMutationTestRepository

	expectedPlaintext []byte
	expectedTrust     connectors.CertificateTrustConfig

	plaintextMatched bool
	trustMatched     bool

	plaintextBuffer []byte
	bundleBuffer    []byte
}

var _ ConnectorCredentialWriter = (*connectorCredentialMutationTestRepository)(nil)

func (r *connectorCredentialMutationTestRepository) ReplaceCredentials(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
	cfg connectors.ConnectorConfig,
	trust connectors.CertificateTrustConfig,
	plaintext []byte,
) (connectors.ConnectorCredentialState, error) {
	r.capture(
		ctx,
		token,
		expected,
		"replace_credentials",
	)

	r.id = id
	r.revision = revision
	r.config = cfg

	r.plaintextMatched = bytes.Equal(
		plaintext,
		r.expectedPlaintext,
	)

	r.trustMatched =
		trust.Mode == r.expectedTrust.Mode &&
			bytes.Equal(
				trust.CABundle,
				r.expectedTrust.CABundle,
			)

	// Retain aliases to the request-owned buffers
	// so tests can verify that handler cleanup
	// clears their underlying memory.
	r.plaintextBuffer = plaintext
	r.bundleBuffer = trust.CABundle

	return r.state, r.err
}

func (r *connectorCredentialMutationTestRepository) RemoveCredentials(
	ctx context.Context,
	token string,
	expected session.Session,
	id string,
	revision int64,
) (connectors.ConnectorCredentialState, error) {
	r.capture(
		ctx,
		token,
		expected,
		"remove_credentials",
	)

	r.id = id
	r.revision = revision

	return r.state, r.err
}

func newConnectorCredentialMutationTestHandler(
	repository ConnectorCredentialWriter,
	validator SessionValidator,
) http.Handler {
	mux := http.NewServeMux()

	registerConnectorCredentialRoutes(
		mux,
		repository,
	)

	return requireAuthenticatedSession(
		validator,
		mux,
	)
}
func testConnectorCredentialMutationPath() string {
	return connectorsPath +
		"/" + testConnectorResponseID +
		"/credentials"
}

func testConnectorCredentialMutationState() connectors.ConnectorCredentialState {
	state := testConnectorResponseState()

	state.Connector.Revision = 4
	state.Connector.Config.Enabled = false

	state.Provisioned = true
	state.Generation = 1

	return state
}

func requireConnectorCredentialBuffersCleared(
	t *testing.T,
	repository *connectorCredentialMutationTestRepository,
) {
	t.Helper()

	if len(repository.plaintextBuffer) == 0 {
		t.Fatal("repository did not receive credential buffer")
	}

	for _, buffer := range [][]byte{
		repository.plaintextBuffer,
		repository.bundleBuffer,
	} {
		for _, value := range buffer {
			if value != 0 {
				t.Fatal("handler retained uncleared credential data")
			}
		}
	}
}

func requireConnectorCredentialMutationResponse(
	t *testing.T,
	recorder *httptest.ResponseRecorder,
	state connectors.ConnectorCredentialState,
) {
	t.Helper()

	requireConnectorReadStatus(
		t,
		recorder,
		http.StatusOK,
	)

	expected, err := toConnectorConfigResponse(state)
	if err != nil {
		t.Fatal(err)
	}

	actualObject := decodeConnectorReadObject(
		t,
		recorder,
	)

	expectedObject := connectorResponseObject(
		t,
		expected,
	)

	if len(actualObject) != len(expectedObject) {
		t.Fatal("unexpected credential response field count")
	}

	for name, value := range expectedObject {
		if !bytes.Equal(actualObject[name], value) {
			t.Fatalf(
				"incorrect credential response field %q",
				name,
			)
		}
	}

	if recorder.Header().Get("Cache-Control") != "no-store" ||
		recorder.Header().Get("Set-Cookie") != "" ||
		recorder.Header().Get("Location") != "" {
		t.Fatal("incorrect credential mutation response headers")
	}
}
func TestConnectorCredentialMutationReplacement(t *testing.T) {
	for _, customTrust := range []bool{
		false,
		true,
	} {
		name := "system trust"

		if customTrust {
			name = "custom trust"
		}

		t.Run(name, func(t *testing.T) {
			payload := testConnectorCredentialRequestJSON()

			if customTrust {
				payload = testConnectorCustomTrustRequestJSON(
					t,
					testConnectorRequestCABundle(t),
				)
			}

			expectedRequest, err :=
				parseConnectorCredentialRequest(
					[]byte(payload),
				)

			if err != nil {
				t.Fatal(err)
			}

			defer expectedRequest.clearSensitiveData()

			state := testConnectorCredentialMutationState()

			state.Connector.Config =
				expectedRequest.config

			if customTrust {
				state.Generation = 2
			}

			repository :=
				&connectorCredentialMutationTestRepository{
					expectedPlaintext: expectedRequest.plaintext,

					expectedTrust: expectedRequest.trust,
				}

			repository.state = state

			store := testMonitoringHTTPSessionStore()

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					store,
				)

			request := newConnectorMutationTestRequest(
				http.MethodPut,
				testConnectorCredentialMutationPath(),
				payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorCredentialMutationResponse(
				t,
				recorder,
				state,
			)

			if repository.calls != 1 ||
				repository.operation != "replace_credentials" ||
				repository.id != testConnectorResponseID ||
				repository.revision != 3 ||
				repository.expected != store.current ||
				!repository.tokenReceived {
				t.Fatal("incorrect authorized credential invocation")
			}

			if repository.config !=
				expectedRequest.config ||
				repository.config.Enabled {
				t.Fatal("incorrect credential replacement configuration")
			}

			if !repository.plaintextMatched ||
				!repository.trustMatched {
				t.Fatal("incorrect credential or trust material")
			}

			if customTrust &&
				len(repository.bundleBuffer) == 0 {
				t.Fatal("custom trust bundle was not forwarded")
			}

			if !repository.hasDeadline ||
				!errors.Is(
					repository.requestContext.Err(),
					context.Canceled,
				) {
				t.Fatal("incorrect credential request context lifecycle")
			}

			requireConnectorCredentialBuffersCleared(
				t,
				repository,
			)

			body := recorder.Body.String()

			for _, sensitive := range []string{
				testConnectorRequestTokenID,
				testConnectorRequestTokenSecret,
				"BEGIN CERTIFICATE",
				"token_secret",
				"ca_bundle",
				"envelope",
				"fingerprint",
			} {
				if strings.Contains(body, sensitive) {
					t.Fatal("credential response exposed protected material")
				}
			}
		})
	}
}
func TestConnectorCredentialMutationRemoval(t *testing.T) {
	tests := []struct {
		name     string
		revision int64
	}{
		{
			"changed removal",
			4,
		},
		{
			"authorized no-op",
			3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testConnectorResponseState()

			state.Connector.Revision = tt.revision
			state.Generation = 2

			state.Provisioned = false
			state.Connector.Config.Enabled = false

			repository :=
				&connectorCredentialMutationTestRepository{}

			repository.state = state

			store := testMonitoringHTTPSessionStore()

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					store,
				)

			request := newConnectorMutationTestRequest(
				http.MethodDelete,
				testConnectorCredentialMutationPath()+
					"?expected_revision=3",
				"",
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorCredentialMutationResponse(
				t,
				recorder,
				state,
			)

			if repository.calls != 1 ||
				repository.operation != "remove_credentials" ||
				repository.id != testConnectorResponseID ||
				repository.revision != 3 ||
				repository.expected != store.current ||
				!repository.tokenReceived {
				t.Fatal("incorrect authorized credential removal")
			}

			if repository.plaintextBuffer != nil ||
				repository.bundleBuffer != nil {
				t.Fatal("removal unexpectedly accepted credential data")
			}

			if !repository.hasDeadline ||
				!errors.Is(
					repository.requestContext.Err(),
					context.Canceled,
				) {
				t.Fatal("incorrect removal context lifecycle")
			}
		})
	}
}
func TestConnectorCredentialMutationAccessPolicy(
	t *testing.T,
) {
	path := testConnectorCredentialMutationPath()

	operations := []struct {
		method  string
		path    string
		payload string
	}{
		{
			http.MethodPut,
			path,
			testConnectorCredentialRequestJSON(),
		},
		{
			http.MethodDelete,
			path + "?expected_revision=3",
			"",
		},
	}

	tests := []struct {
		name   string
		change func(*http.Request)
		code   int
	}{
		{
			"anonymous",
			func(r *http.Request) {
				r.Header.Del("Cookie")
			},
			http.StatusUnauthorized,
		},
		{
			"duplicate session cookie",
			func(r *http.Request) {
				addMonitoringHTTPTestCookie(r)
			},
			http.StatusUnauthorized,
		},
		{
			"missing origin",
			func(r *http.Request) {
				r.Header.Del("Origin")
			},
			http.StatusForbidden,
		},
		{
			"foreign origin",
			func(r *http.Request) {
				r.Header.Set(
					"Origin",
					"https://example.com",
				)
			},
			http.StatusForbidden,
		},
		{
			"missing CSRF",
			func(r *http.Request) {
				r.Header.Del(authCSRFHeaderName)
			},
			http.StatusForbidden,
		},
		{
			"duplicate CSRF",
			func(r *http.Request) {
				r.Header.Add(
					authCSRFHeaderName,
					authCSRFHeaderValue,
				)
			},
			http.StatusForbidden,
		},
		{
			"incorrect CSRF",
			func(r *http.Request) {
				r.Header.Set(
					authCSRFHeaderName,
					"invalid",
				)
			},
			http.StatusForbidden,
		},
		{
			"cross-site request",
			func(r *http.Request) {
				r.Header.Set(
					"Sec-Fetch-Site",
					"cross-site",
				)
			},
			http.StatusForbidden,
		},
	}

	for _, operation := range operations {
		t.Run(operation.method, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					repository :=
						&connectorCredentialMutationTestRepository{}

					handler :=
						newConnectorCredentialMutationTestHandler(
							repository,
							testMonitoringHTTPSessionStore(),
						)

					request :=
						newConnectorMutationTestRequest(
							operation.method,
							operation.path,
							operation.payload,
						)

					tt.change(request)

					recorder := httptest.NewRecorder()

					handler.ServeHTTP(
						recorder,
						request,
					)

					requireConnectorReadStatus(
						t,
						recorder,
						tt.code,
					)

					if repository.calls != 0 {
						t.Fatal("unauthorized credential mutation reached repository")
					}

					if repository.plaintextBuffer != nil {
						t.Fatal("unauthorized request reached credential preparation")
					}
				})
			}
		})
	}
}
func TestConnectorCredentialMutationRejectsInvalidRequests(
	t *testing.T,
) {
	path := testConnectorCredentialMutationPath()

	valid := testConnectorCredentialRequestJSON()

	tests := []struct {
		name    string
		method  string
		path    string
		payload string
		code    int
	}{
		{
			"malformed credential request",
			http.MethodPut,
			path,
			`{`,
			http.StatusBadRequest,
		},
		{
			"invalid token secret",
			http.MethodPut,
			path,

			strings.Replace(
				valid,
				testConnectorRequestTokenSecret,
				"invalid",
				1,
			),

			http.StatusBadRequest,
		},
		{
			"unsupported trust mode",
			http.MethodPut,
			path,

			strings.Replace(
				valid,
				`"trust_mode":"system"`,
				`"trust_mode":"insecure"`,
				1,
			),

			http.StatusBadRequest,
		},
		{
			"missing expected revision",
			http.MethodPut,
			path,
			testConnectorConfigRequestJSON,
			http.StatusBadRequest,
		},
		{
			"oversized credential request",
			http.MethodPut,
			path,

			strings.Repeat(
				" ",
				maxConnectorCredentialRequestBytes+1,
			),

			http.StatusRequestEntityTooLarge,
		},
		{
			"unexpected credential query",
			http.MethodPut,
			path + "?force=true",
			valid,
			http.StatusBadRequest,
		},
		{
			"invalid connector identity",
			http.MethodPut,
			connectorsPath + "/invalid/credentials",
			valid,
			http.StatusBadRequest,
		},
		{
			"escaped connector identity",
			http.MethodPut,

			connectorsPath + "/" +
				strings.Replace(
					testConnectorResponseID,
					"-",
					"%2D",
					1,
				) + "/credentials",

			valid,
			http.StatusBadRequest,
		},
		{
			"missing removal revision",
			http.MethodDelete,
			path,
			"",
			http.StatusBadRequest,
		},
		{
			"unexpected removal body",
			http.MethodDelete,
			path + "?expected_revision=3",
			`{}`,
			http.StatusBadRequest,
		},
		{
			"noncanonical removal revision",
			http.MethodDelete,
			path + "?expected_revision=%33",
			"",
			http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository :=
				&connectorCredentialMutationTestRepository{}

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

			request := newConnectorMutationTestRequest(
				tt.method,
				tt.path,
				tt.payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			if repository.calls != 0 {
				t.Fatal("invalid credential request reached repository")
			}

			if strings.Contains(
				recorder.Body.String(),
				testConnectorRequestTokenSecret,
			) {
				t.Fatal("invalid request reflected credential material")
			}
		})
	}
}
func TestConnectorCredentialMutationReplacementFailures(
	t *testing.T,
) {
	tests := []struct {
		name    string
		err     error
		code    int
		message string
	}{
		{
			"invalid session",
			session.ErrInvalidSession,
			http.StatusUnauthorized,
			"authentication required",
		},
		{
			"missing connector",
			connectors.ErrConnectorNotFound,
			http.StatusNotFound,
			"connector not found",
		},
		{
			"revision conflict",
			connectors.ErrConnectorRevisionConflict,
			http.StatusConflict,
			"connector revision conflict",
		},
		{
			"revision exhausted",
			connectors.ErrConnectorRevisionExhausted,
			http.StatusConflict,
			"connector revision exhausted",
		},
		{
			"audit failure",
			connectors.ErrConnectorAuditFailure,
			http.StatusInternalServerError,
			"connector mutation failed",
		},
		{
			"request canceled",
			context.Canceled,
			http.StatusInternalServerError,
			"connector mutation failed",
		},
		{
			"request timeout",
			context.DeadlineExceeded,
			http.StatusInternalServerError,
			"connector mutation failed",
		},
		{
			"private diagnostic",

			errors.New(
				"synthetic private credential storage diagnostic",
			),

			http.StatusInternalServerError,
			"connector mutation failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := testConnectorCustomTrustRequestJSON(
				t,
				testConnectorRequestCABundle(t),
			)

			repository :=
				&connectorCredentialMutationTestRepository{}

			repository.err = tt.err

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

			request := newConnectorMutationTestRequest(
				http.MethodPut,
				testConnectorCredentialMutationPath(),
				payload,
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			if repository.calls != 1 {
				t.Fatal("unexpected credential repository invocation count")
			}

			if len(repository.bundleBuffer) == 0 {
				t.Fatal("custom trust buffer was not forwarded")
			}

			requireConnectorCredentialBuffersCleared(
				t,
				repository,
			)

			body := recorder.Body.String()

			if !strings.Contains(body, tt.message) {
				t.Fatal("incorrect public credential mutation error")
			}

			for _, sensitive := range []string{
				"synthetic private credential storage diagnostic",
				testConnectorRequestTokenID,
				testConnectorRequestTokenSecret,
				"BEGIN CERTIFICATE",
			} {
				if strings.Contains(body, sensitive) {
					t.Fatal("credential error exposed protected material")
				}
			}
		})
	}
}
func TestConnectorCredentialMutationRemovalFailures(
	t *testing.T,
) {
	tests := []struct {
		err  error
		code int
	}{
		{
			session.ErrInvalidSession,
			http.StatusUnauthorized,
		},
		{
			connectors.ErrConnectorNotFound,
			http.StatusNotFound,
		},
		{
			connectors.ErrConnectorRevisionConflict,
			http.StatusConflict,
		},
		{
			connectors.ErrConnectorRevisionExhausted,
			http.StatusConflict,
		},
		{
			connectors.ErrConnectorAuditFailure,
			http.StatusInternalServerError,
		},
		{
			errors.New("private removal diagnostic"),
			http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			repository :=
				&connectorCredentialMutationTestRepository{}

			repository.err = tt.err

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

			request := newConnectorMutationTestRequest(
				http.MethodDelete,
				testConnectorCredentialMutationPath()+
					"?expected_revision=3",
				"",
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				tt.code,
			)

			if repository.calls != 1 {
				t.Fatal("unexpected removal invocation count")
			}

			if strings.Contains(
				recorder.Body.String(),
				"private removal diagnostic",
			) {
				t.Fatal("internal removal diagnostic exposed")
			}

			object := decodeConnectorReadObject(
				t,
				recorder,
			)

			if _, exists := object["revision"]; exists {
				t.Fatal("failed removal returned committed state")
			}
		})
	}
}
func TestConnectorCredentialMutationRejectsInvalidReplacement(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.ConnectorCredentialState)
	}{
		{
			"unrelated identity",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.ID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"unchanged revision",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 3
			},
		},
		{
			"obsolete revision",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 2
			},
		},
		{
			"unexpected revision jump",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 5
			},
		},
		{
			"unprovisioned credentials",
			func(s *connectors.ConnectorCredentialState) {
				s.Provisioned = false
			},
		},
		{
			"invalid generation",
			func(s *connectors.ConnectorCredentialState) {
				s.Generation = 0
			},
		},
		{
			"unexpected enablement",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Config.Enabled = true
			},
		},
		{
			"unexpected endpoint",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Config.Port = 443
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testConnectorCredentialMutationState()

			tt.change(&state)

			repository :=
				&connectorCredentialMutationTestRepository{}

			repository.state = state

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

			request := newConnectorMutationTestRequest(
				http.MethodPut,
				testConnectorCredentialMutationPath(),
				testConnectorCredentialRequestJSON(),
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				http.StatusInternalServerError,
			)

			if repository.calls != 1 {
				t.Fatal("unexpected replacement invocation count")
			}

			requireConnectorCredentialBuffersCleared(
				t,
				repository,
			)

			object := decodeConnectorReadObject(
				t,
				recorder,
			)

			if _, exists := object["id"]; exists {
				t.Fatal("invalid replacement returned partial state")
			}
		})
	}
}
func TestConnectorCredentialMutationRejectsInvalidRemoval(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.ConnectorCredentialState)
	}{
		{
			"credentials remain provisioned",
			func(s *connectors.ConnectorCredentialState) {
				s.Provisioned = true
			},
		},
		{
			"connector remains enabled",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Config.Enabled = true
				s.Provisioned = true
			},
		},
		{
			"unrelated identity",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.ID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"unexpected revision jump",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 5
			},
		},
		{
			"obsolete revision",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 2
			},
		},
		{
			"invalid credential generation",
			func(s *connectors.ConnectorCredentialState) {
				s.Generation = -1
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testConnectorResponseState()

			state.Connector.Revision = 4
			state.Generation = 2

			tt.change(&state)

			repository :=
				&connectorCredentialMutationTestRepository{}

			repository.state = state

			handler :=
				newConnectorCredentialMutationTestHandler(
					repository,
					testMonitoringHTTPSessionStore(),
				)

			request := newConnectorMutationTestRequest(
				http.MethodDelete,
				testConnectorCredentialMutationPath()+
					"?expected_revision=3",
				"",
			)

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			requireConnectorReadStatus(
				t,
				recorder,
				http.StatusInternalServerError,
			)

			if repository.calls != 1 {
				t.Fatal("unexpected removal invocation count")
			}

			object := decodeConnectorReadObject(
				t,
				recorder,
			)

			if _, exists := object["id"]; exists {
				t.Fatal("invalid removal returned partial state")
			}
		})
	}
}
