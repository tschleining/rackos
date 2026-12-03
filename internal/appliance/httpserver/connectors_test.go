package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

type connectorReaderStub struct {
	states      []connectors.ConnectorCredentialState
	observation connectors.ConnectorObservation
	history     []connectors.CollectionSummary

	err error

	listCalls        int
	observationCalls int
	historyCalls     int

	requestedID string

	requestContext context.Context
	hasDeadline    bool
	deadline       time.Time
}

var _ ConnectorReader = (*connectorReaderStub)(nil)

func (s *connectorReaderStub) captureContext(
	ctx context.Context,
) {
	s.requestContext = ctx
	s.deadline, s.hasDeadline = ctx.Deadline()
}

func (s *connectorReaderStub) List(
	ctx context.Context,
) ([]connectors.ConnectorCredentialState, error) {
	s.listCalls++
	s.captureContext(ctx)

	return s.states, s.err
}

func (s *connectorReaderStub) Observation(
	ctx context.Context,
	id string,
) (connectors.ConnectorObservation, error) {
	s.observationCalls++
	s.requestedID = id

	s.captureContext(ctx)

	return s.observation, s.err
}

func (s *connectorReaderStub) CollectionHistory(
	ctx context.Context,
	id string,
) ([]connectors.CollectionSummary, error) {
	s.historyCalls++
	s.requestedID = id

	s.captureContext(ctx)

	return s.history, s.err
}

func (s *connectorReaderStub) totalCalls() int {
	return s.listCalls +
		s.observationCalls +
		s.historyCalls
}

func newConnectorReadMux(
	reader ConnectorReader,
) *http.ServeMux {
	mux := http.NewServeMux()

	registerConnectorReadRoutes(
		mux,
		reader,
	)

	return mux
}

func executeConnectorReadRequest(
	reader ConnectorReader,
	target string,
) *httptest.ResponseRecorder {
	request := httptest.NewRequest(
		http.MethodGet,
		target,
		nil,
	)

	response := httptest.NewRecorder()

	newConnectorReadMux(reader).ServeHTTP(
		response,
		request,
	)

	return response
}

func requireConnectorReadStatus(
	t *testing.T,
	response *httptest.ResponseRecorder,
	expected int,
) {
	t.Helper()

	if response.Code != expected {
		t.Fatalf(
			"expected HTTP status %d, got %d",
			expected,
			response.Code,
		)
	}

	if !strings.HasPrefix(
		response.Header().Get("Content-Type"),
		"application/json",
	) {
		t.Fatal("connector response was not JSON")
	}
}

func decodeConnectorReadObject(
	t *testing.T,
	response *httptest.ResponseRecorder,
) map[string]json.RawMessage {
	t.Helper()

	var object map[string]json.RawMessage

	if err := json.Unmarshal(
		response.Body.Bytes(),
		&object,
	); err != nil {
		t.Fatal(err)
	}

	if object == nil {
		t.Fatal("expected connector response object")
	}

	return object
}
func TestConnectorReadList(t *testing.T) {
	state := testConnectorResponseState()

	reader := &connectorReaderStub{
		states: []connectors.ConnectorCredentialState{
			state,
		},
	}

	response := executeConnectorReadRequest(
		reader,
		connectorsPath,
	)

	requireConnectorReadStatus(
		t,
		response,
		http.StatusOK,
	)

	object := decodeConnectorReadObject(t, response)

	if string(object["total"]) != "1" {
		t.Fatal("incorrect connector inventory count")
	}

	var records []connectorConfigResponse

	if err := json.Unmarshal(
		object["connectors"],
		&records,
	); err != nil {
		t.Fatal(err)
	}

	if len(records) != 1 ||
		records[0].ID != state.Connector.ID ||
		records[0].Revision != "1" {
		t.Fatal("incorrect connector inventory response")
	}

	if reader.listCalls != 1 ||
		reader.totalCalls() != 1 {
		t.Fatal("list performed unexpected repository operations")
	}
}

func TestConnectorReadObservation(t *testing.T) {
	observation := testConnectorResponseObservation()

	reader := &connectorReaderStub{
		observation: observation,
	}

	response := executeConnectorReadRequest(
		reader,
		connectorsPath+"/"+testConnectorResponseID,
	)

	requireConnectorReadStatus(
		t,
		response,
		http.StatusOK,
	)

	object := decodeConnectorReadObject(t, response)

	if string(object["id"]) !=
		`"`+testConnectorResponseID+`"` ||
		string(object["availability"]) != `"available"` ||
		string(object["freshness"]) != `"fresh"` {
		t.Fatal("incorrect connector observation response")
	}

	var snapshot connectorSnapshotResponse

	if err := json.Unmarshal(
		object["snapshot"],
		&snapshot,
	); err != nil {
		t.Fatal(err)
	}

	if snapshot.Collection.Sequence != "42" ||
		len(snapshot.Resources) != 1 ||
		snapshot.Resources[0].ExternalID != "pve01" {
		t.Fatal("incorrect connector resource snapshot")
	}

	if reader.observationCalls != 1 ||
		reader.totalCalls() != 1 ||
		reader.requestedID != testConnectorResponseID {
		t.Fatal("observation performed unexpected repository operations")
	}
}

func TestConnectorReadHistory(t *testing.T) {
	latest := testConnectorCollectionSummary()

	previous := latest
	previous.Sequence--

	reader := &connectorReaderStub{
		history: []connectors.CollectionSummary{
			latest,
			previous,
		},
	}

	response := executeConnectorReadRequest(
		reader,
		connectorsPath+"/"+testConnectorResponseID+
			"/history",
	)

	requireConnectorReadStatus(
		t,
		response,
		http.StatusOK,
	)

	object := decodeConnectorReadObject(t, response)

	var results []connectorCollectionResponse

	if err := json.Unmarshal(
		object["results"],
		&results,
	); err != nil {
		t.Fatal(err)
	}

	if len(results) != 2 ||
		results[0].Sequence != "42" ||
		results[1].Sequence != "41" {
		t.Fatal("incorrect connector collection history")
	}

	if reader.historyCalls != 1 ||
		reader.totalCalls() != 1 ||
		reader.requestedID != testConnectorResponseID {
		t.Fatal("history performed unexpected repository operations")
	}
}
func TestConnectorReadEmptyCollections(t *testing.T) {
	tests := []struct {
		name   string
		target string
		field  string
	}{
		{
			name:   "empty inventory",
			target: connectorsPath,
			field:  "connectors",
		},
		{
			name: "empty history",

			target: connectorsPath +
				"/" + testConnectorResponseID +
				"/history",

			field: "results",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &connectorReaderStub{}

			response := executeConnectorReadRequest(
				reader,
				tt.target,
			)

			requireConnectorReadStatus(
				t,
				response,
				http.StatusOK,
			)

			object := decodeConnectorReadObject(
				t,
				response,
			)

			if string(object[tt.field]) != "[]" {
				t.Fatal("empty collection was not a JSON array")
			}

			if reader.totalCalls() != 1 {
				t.Fatal("unexpected repository operation count")
			}
		})
	}
}
func TestConnectorReadRejectsInvalidRequests(
	t *testing.T,
) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	history := detail + "/history"

	tests := []struct {
		name   string
		target string
	}{
		{
			"inventory query parameter",
			connectorsPath + "?limit=1",
		},
		{
			"empty inventory query",
			connectorsPath + "?",
		},
		{
			"detail query parameter",
			detail + "?refresh=true",
		},
		{
			"empty detail query",
			detail + "?",
		},
		{
			"history query parameter",
			history + "?cursor=1",
		},
		{
			"empty history query",
			history + "?",
		},
		{
			"malformed connector identity",
			connectorsPath + "/invalid",
		},
		{
			"malformed history identity",
			connectorsPath + "/invalid/history",
		},
		{
			"uppercase identity",
			connectorsPath +
				"/AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
		},
		{
			"incorrect UUID version",
			connectorsPath +
				"/00000000-0000-1000-8000-000000000001",
		},
		{
			"escaped detail identity",
			connectorsPath +
				"/" + strings.Replace(
				testConnectorResponseID,
				"-",
				"%2D",
				1,
			),
		},
		{
			"escaped history identity",
			connectorsPath +
				"/" + strings.Replace(
				testConnectorResponseID,
				"-",
				"%2D",
				1,
			) + "/history",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &connectorReaderStub{}

			response := executeConnectorReadRequest(
				reader,
				tt.target,
			)

			requireConnectorReadStatus(
				t,
				response,
				http.StatusBadRequest,
			)

			if reader.totalCalls() != 0 {
				t.Fatal("invalid request reached repository")
			}
		})
	}
}
func TestConnectorReadRepositoryErrors(
	t *testing.T,
) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	history := detail + "/history"

	internalErr := errors.New(
		"synthetic sensitive repository diagnostic",
	)

	tests := []struct {
		name    string
		target  string
		err     error
		status  int
		message string
	}{
		{
			"missing connector",
			detail,
			connectors.ErrConnectorNotFound,
			http.StatusNotFound,
			"connector not found",
		},
		{
			"missing connector history",
			history,
			connectors.ErrConnectorNotFound,
			http.StatusNotFound,
			"connector not found",
		},
		{
			"invalid repository identity",
			detail,
			connectors.ErrInvalidConnectorID,
			http.StatusBadRequest,
			"invalid connector ID",
		},
		{
			"invalid history identity",
			history,
			connectors.ErrInvalidConnectorID,
			http.StatusBadRequest,
			"invalid connector ID",
		},
		{
			"inventory repository failure",
			connectorsPath,
			internalErr,
			http.StatusInternalServerError,
			"connector query failed",
		},
		{
			"observation repository failure",
			detail,
			internalErr,
			http.StatusInternalServerError,
			"connector query failed",
		},
		{
			"history repository failure",
			history,
			internalErr,
			http.StatusInternalServerError,
			"connector query failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &connectorReaderStub{
				err: tt.err,
			}

			response := executeConnectorReadRequest(
				reader,
				tt.target,
			)

			requireConnectorReadStatus(
				t,
				response,
				tt.status,
			)

			if !strings.Contains(
				response.Body.String(),
				tt.message,
			) {
				t.Fatal("incorrect public connector error")
			}

			if strings.Contains(
				response.Body.String(),
				internalErr.Error(),
			) {
				t.Fatal("internal repository diagnostic exposed")
			}

			if reader.totalCalls() != 1 {
				t.Fatal("unexpected repository operation count")
			}
		})
	}
}
func TestConnectorReadRejectsInvalidRepositoryData(
	t *testing.T,
) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	valid := testConnectorResponseState()

	invalid := valid
	invalid.Connector.ID = "invalid"

	unrelated := testConnectorResponseObservation()

	unrelated.State.Connector.ID =
		"00000000-0000-4000-8000-000000000002"

	inconsistent := testConnectorResponseObservation()
	inconsistent.Snapshot = nil

	unrelatedSummary := testConnectorCollectionSummary()

	unrelatedSummary.ConnectorID =
		"00000000-0000-4000-8000-000000000002"

	tests := []struct {
		name   string
		target string
		reader *connectorReaderStub
	}{
		{
			name:   "partially invalid inventory",
			target: connectorsPath,

			reader: &connectorReaderStub{
				states: []connectors.ConnectorCredentialState{
					valid,
					invalid,
				},
			},
		},
		{
			name:   "unrelated observation",
			target: detail,

			reader: &connectorReaderStub{
				observation: unrelated,
			},
		},
		{
			name:   "inconsistent observation",
			target: detail,

			reader: &connectorReaderStub{
				observation: inconsistent,
			},
		},
		{
			name:   "unrelated history",
			target: detail + "/history",

			reader: &connectorReaderStub{
				history: []connectors.CollectionSummary{
					testConnectorCollectionSummary(),
					unrelatedSummary,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := executeConnectorReadRequest(
				tt.reader,
				tt.target,
			)

			requireConnectorReadStatus(
				t,
				response,
				http.StatusInternalServerError,
			)

			object := decodeConnectorReadObject(
				t,
				response,
			)

			for _, field := range []string{
				"connectors",
				"results",
				"snapshot",
				"id",
			} {
				if _, exists := object[field]; exists {
					t.Fatal("invalid data returned partial response")
				}
			}

			if tt.reader.totalCalls() != 1 {
				t.Fatal("unexpected repository operation count")
			}
		})
	}
}
func TestConnectorReadRequestDeadline(t *testing.T) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	for _, target := range []string{
		connectorsPath,
		detail,
		detail + "/history",
	} {
		t.Run(target, func(t *testing.T) {
			reader := &connectorReaderStub{
				observation: testConnectorResponseObservation(),
			}

			before := time.Now()

			response := executeConnectorReadRequest(
				reader,
				target,
			)

			after := time.Now()

			requireConnectorReadStatus(
				t,
				response,
				http.StatusOK,
			)

			if !reader.hasDeadline {
				t.Fatal("repository request was not bounded")
			}

			if reader.deadline.Before(
				before.Add(connectorRequestTimeout),
			) || reader.deadline.After(
				after.Add(connectorRequestTimeout),
			) {
				t.Fatal("incorrect connector request deadline")
			}

			// The derived request context must be
			// released when the handler returns.
			if !errors.Is(
				reader.requestContext.Err(),
				context.Canceled,
			) {
				t.Fatal("connector request context was not released")
			}
		})
	}
}

func TestConnectorReadCanceledContext(t *testing.T) {
	detail := connectorsPath +
		"/" + testConnectorResponseID

	for _, target := range []string{
		connectorsPath,
		detail,
		detail + "/history",
	} {
		t.Run(target, func(t *testing.T) {
			ctx, cancel := context.WithCancel(
				context.Background(),
			)
			cancel()

			reader := &connectorReaderStub{
				observation: testConnectorResponseObservation(),
			}

			request := httptest.NewRequest(
				http.MethodGet,
				target,
				nil,
			).WithContext(ctx)

			response := httptest.NewRecorder()

			newConnectorReadMux(reader).ServeHTTP(
				response,
				request,
			)

			requireConnectorReadStatus(
				t,
				response,
				http.StatusInternalServerError,
			)

			if !strings.Contains(
				response.Body.String(),
				"connector query failed",
			) {
				t.Fatal("incorrect canceled request response")
			}
		})
	}
}
