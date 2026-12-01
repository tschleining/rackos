package httpserver

import (
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const (
	testMonitoringResponseCheckID = "e2a104d8-9c72-4b31-8fa2-63001b24c9e8"

	testMonitoringResponseResultID = "684f5a92-10a8-4cf2-b60e-0c5664ad8a12"

	testMonitoringResponseOtherID = "00000000-0000-4000-8000-000000000001"
)

func testMonitoringResponseStatus() monitoring.CheckStatus {
	createdAt := time.Date(
		2026, 1, 1,
		12, 0, 0,
		0,
		time.UTC,
	)

	updatedAt := createdAt.Add(
		5 * time.Minute,
	)

	startedAt := updatedAt.Add(
		time.Second,
	)

	cfg := monitoring.DefaultCheckConfig(
		monitoring.TypeHTTPS,
	)

	cfg.Name = "NAS HTTPS"
	cfg.Address = netip.MustParseAddr(
		"192.168.1.10",
	)
	cfg.Port = 443
	cfg.Path = "/health"
	cfg.ServerName = "nas.home.arpa"
	cfg.Enabled = true

	check := monitoring.Check{
		ID:        testMonitoringResponseCheckID,
		Revision:  3,
		Config:    cfg,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}

	result := monitoring.Result{
		Sequence: 42,

		ExecutionResult: monitoring.ExecutionResult{
			ID:       testMonitoringResponseResultID,
			CheckID:  check.ID,
			Revision: check.Revision,

			StartedAt: startedAt,

			CompletedAt: startedAt.Add(
				24 * time.Millisecond,
			),

			Duration: 24 * time.Millisecond,

			Classification: monitoring.ResultSuccess,
			HTTPStatus:     200,
		},
	}

	return monitoring.CheckStatus{
		Check:        check,
		State:        monitoring.StateHealthy,
		LatestResult: &result,
	}
}

// requireMonitoringResponseObject compares the exact
// public JSON field set and each field representation.
func requireMonitoringResponseObject(
	t *testing.T,
	object map[string]json.RawMessage,
	expected map[string]string,
) {
	t.Helper()

	if len(object) != len(expected) {
		t.Fatalf(
			"expected %d JSON fields, got %d",
			len(expected),
			len(object),
		)
	}

	for field, value := range expected {
		actual, exists := object[field]

		if !exists {
			t.Fatalf(
				"missing JSON field %q",
				field,
			)
		}

		if string(actual) != value {
			t.Fatalf(
				"field %q: expected %s, got %s",
				field,
				value,
				actual,
			)
		}
	}
}

func monitoringResponseObject(
	t *testing.T,
	value any,
) map[string]json.RawMessage {
	t.Helper()

	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	var object map[string]json.RawMessage

	if err := json.Unmarshal(
		data,
		&object,
	); err != nil {
		t.Fatal(err)
	}

	if object == nil {
		t.Fatal("expected JSON object")
	}

	return object
}

func TestMonitoringResponseStatusRepresentation(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := monitoringResponseObject(
		t,
		response,
	)

	var latest map[string]json.RawMessage

	if err := json.Unmarshal(
		object["latest_result"],
		&latest,
	); err != nil {
		t.Fatal(err)
	}

	delete(object, "latest_result")

	requireMonitoringResponseObject(
		t,
		object,
		map[string]string{
			"id": `"` +
				testMonitoringResponseCheckID +
				`"`,

			"revision":         `"3"`,
			"name":             `"NAS HTTPS"`,
			"type":             `"https"`,
			"address":          `"192.168.1.10"`,
			"port":             "443",
			"path":             `"/health"`,
			"server_name":      `"nas.home.arpa"`,
			"interval_seconds": "60",
			"timeout_seconds":  "5",
			"enabled":          "true",
			"created_at":       `"2026-01-01T12:00:00Z"`,
			"updated_at":       `"2026-01-01T12:05:00Z"`,
			"state":            `"healthy"`,
		},
	)

	requireMonitoringResponseObject(
		t,
		latest,
		map[string]string{
			"id": `"` +
				testMonitoringResponseResultID +
				`"`,

			"check_id": `"` +
				testMonitoringResponseCheckID +
				`"`,

			"revision":        `"3"`,
			"sequence":        `"42"`,
			"started_at":      `"2026-01-01T12:05:01Z"`,
			"completed_at":    `"2026-01-01T12:05:01.024Z"`,
			"duration_millis": "24",
			"classification":  `"success"`,
			"http_status":     "200",
		},
	)
}

func TestMonitoringResponseNumericPrecision(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	status.Check.Revision = math.MaxInt64
	status.LatestResult.Revision = math.MaxInt64
	status.LatestResult.Sequence = math.MaxInt64

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := monitoringResponseObject(
		t,
		response,
	)

	const expected = `"9223372036854775807"`

	if string(object["revision"]) != expected {
		t.Fatal("configuration revision lost precision")
	}

	latest := monitoringResponseObject(
		t,
		response.LatestResult,
	)

	for _, field := range []string{
		"revision",
		"sequence",
	} {
		if string(latest[field]) != expected {
			t.Fatalf(
				"%s lost signed 64-bit integer precision",
				field,
			)
		}
	}
}

func TestMonitoringResponseMissingLatestResult(
	t *testing.T,
) {
	tests := []struct {
		name    string
		enabled bool
		state   monitoring.HealthState
	}{
		{
			name:    "awaiting execution",
			enabled: true,
			state:   monitoring.StateUnknown,
		},
		{
			name:  "disabled",
			state: monitoring.StateDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			status.Check.Config.Enabled =
				tt.enabled

			status.State = tt.state
			status.LatestResult = nil

			response, err := toMonitoringStatusResponse(
				status,
			)
			if err != nil {
				t.Fatal(err)
			}

			object := monitoringResponseObject(
				t,
				response,
			)

			if string(object["latest_result"]) != "null" {
				t.Fatal("missing latest result is not JSON null")
			}

			if response.Enabled != tt.enabled ||
				response.State != string(tt.state) {
				t.Fatal("incorrect status representation")
			}

			if !tt.enabled &&
				string(object["enabled"]) != "false" {
				t.Fatal("disabled field was omitted")
			}
		})
	}
}

func TestMonitoringResponseTCPResult(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	cfg := &status.Check.Config

	cfg.Type = monitoring.TypeTCP
	cfg.Name = "TCP connectivity"
	cfg.Path = ""
	cfg.ServerName = ""

	status.LatestResult.HTTPStatus = 0

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := monitoringResponseObject(
		t,
		response,
	)

	for _, field := range []string{
		"path",
		"server_name",
	} {
		if string(object[field]) != `""` {
			t.Fatalf(
				"nonapplicable field %q was omitted",
				field,
			)
		}
	}

	latest := monitoringResponseObject(
		t,
		response.LatestResult,
	)

	if string(latest["http_status"]) != "null" {
		t.Fatal("TCP result exposes an invalid HTTP status")
	}
}

func TestMonitoringResponseClassification(
	t *testing.T,
) {
	tests := []struct {
		classification monitoring.ResultClassification
		httpStatus     int
		state          monitoring.HealthState
	}{
		{
			monitoring.ResultSuccess,
			200,
			monitoring.StateHealthy,
		},
		{
			monitoring.ResultConnectionRefused,
			0,
			monitoring.StateUnhealthy,
		},
		{
			monitoring.ResultTimeout,
			0,
			monitoring.StateUnhealthy,
		},
		{
			monitoring.ResultNetworkFailure,
			0,
			monitoring.StateUnhealthy,
		},
		{
			monitoring.ResultHTTPStatusFailure,
			503,
			monitoring.StateUnhealthy,
		},
		{
			monitoring.ResultTLSVerificationFailure,
			0,
			monitoring.StateUnhealthy,
		},
		{
			monitoring.ResultPolicyDenied,
			0,
			monitoring.StateUnknown,
		},
		{
			monitoring.ResultInternalFailure,
			0,
			monitoring.StateUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(
			string(tt.classification),
			func(t *testing.T) {
				status := testMonitoringResponseStatus()

				status.State = tt.state

				status.LatestResult.Classification =
					tt.classification

				status.LatestResult.HTTPStatus =
					tt.httpStatus

				response, err :=
					toMonitoringStatusResponse(
						status,
					)
				if err != nil {
					t.Fatal(err)
				}

				if response.State != string(tt.state) ||
					response.LatestResult.Classification !=
						string(tt.classification) {
					t.Fatal("incorrect result classification")
				}

				if tt.httpStatus == 0 {
					if response.LatestResult.HTTPStatus != nil {
						t.Fatal("unexpected HTTP response status")
					}
				} else {
					actual :=
						response.LatestResult.HTTPStatus

					if actual == nil ||
						*actual != tt.httpStatus {
						t.Fatal("incorrect HTTP response status")
					}
				}
			},
		)
	}
}

func TestMonitoringResponsePreservesEffectiveHealth(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	// A previously successful execution may become
	// stale while remaining the latest stored result.
	status.State = monitoring.StateUnknown

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.State != "unknown" ||
		response.LatestResult == nil ||
		response.LatestResult.Classification !=
			"success" {
		t.Fatal("serialization changed authoritative health")
	}
}

func TestMonitoringResponseUTCNormalization(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	location := time.FixedZone(
		"test-offset",
		-5*60*60,
	)

	status.Check.CreatedAt =
		status.Check.CreatedAt.In(location)

	status.Check.UpdatedAt =
		status.Check.UpdatedAt.In(location)

	status.LatestResult.StartedAt =
		status.LatestResult.StartedAt.In(location)

	status.LatestResult.CompletedAt =
		status.LatestResult.CompletedAt.In(location)

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	timestamps := []struct {
		actual   time.Time
		expected time.Time
	}{
		{
			response.CreatedAt,
			status.Check.CreatedAt,
		},
		{
			response.UpdatedAt,
			status.Check.UpdatedAt,
		},
		{
			response.LatestResult.StartedAt,
			status.LatestResult.StartedAt,
		},
		{
			response.LatestResult.CompletedAt,
			status.LatestResult.CompletedAt,
		},
	}

	for _, timestamp := range timestamps {
		if timestamp.actual.Location() != time.UTC ||
			!timestamp.actual.Equal(
				timestamp.expected,
			) {
			t.Fatal("timestamp normalization changed instant")
		}
	}

	if status.Check.CreatedAt.Location() != location ||
		status.LatestResult.StartedAt.Location() != location {
		t.Fatal("serialization modified repository data")
	}
}

func TestMonitoringResponseMonotonicDuration(
	t *testing.T,
) {
	status := testMonitoringResponseStatus()

	// The persisted elapsed duration is independent
	// of differences between wall-clock timestamps.
	status.LatestResult.CompletedAt =
		status.LatestResult.StartedAt.Add(
			2 * time.Second,
		)

	status.LatestResult.Duration =
		37 * time.Millisecond

	response, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.LatestResult.DurationMillis != 37 {
		t.Fatal("execution duration was recalculated from wall clock")
	}
}

func TestMonitoringResponseEmptyList(
	t *testing.T,
) {
	for _, statuses := range [][]monitoring.CheckStatus{
		nil,
		{},
	} {
		response, err := toMonitoringListResponse(
			statuses,
		)
		if err != nil {
			t.Fatal(err)
		}

		object := monitoringResponseObject(
			t,
			response,
		)

		requireMonitoringResponseObject(
			t,
			object,
			map[string]string{
				"checks": "[]",
				"total":  "0",
			},
		)
	}
}

func TestMonitoringResponseListOrdering(
	t *testing.T,
) {
	first := testMonitoringResponseStatus()

	second := testMonitoringResponseStatus()

	second.Check.ID = testMonitoringResponseOtherID
	second.Check.Config.Name = "Disabled monitoring check"
	second.Check.Config.Enabled = false

	second.State = monitoring.StateDisabled
	second.LatestResult = nil

	statuses := []monitoring.CheckStatus{
		first,
		second,
	}

	response, err := toMonitoringListResponse(
		statuses,
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.Total != 2 ||
		len(response.Checks) != 2 {
		t.Fatal("incorrect monitoring list count")
	}

	for i, status := range statuses {
		if response.Checks[i].ID != status.Check.ID ||
			response.Checks[i].State !=
				string(status.State) {
			t.Fatal("repository ordering was not preserved")
		}
	}
}

func TestMonitoringResponseRejectsInvalidStatus(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*monitoring.CheckStatus)
	}{
		{
			name: "invalid check identity",
			change: func(s *monitoring.CheckStatus) {
				s.Check.ID = "invalid"
			},
		},
		{
			name: "invalid configuration revision",
			change: func(s *monitoring.CheckStatus) {
				s.Check.Revision = 0
			},
		},
		{
			name: "invalid configuration",
			change: func(s *monitoring.CheckStatus) {
				s.Check.Config.Address =
					netip.MustParseAddr("127.0.0.1")
			},
		},
		{
			name: "invalid creation timestamp",
			change: func(s *monitoring.CheckStatus) {
				s.Check.CreatedAt = time.Time{}
			},
		},
		{
			name: "submillisecond timestamp",
			change: func(s *monitoring.CheckStatus) {
				s.Check.CreatedAt =
					s.Check.CreatedAt.Add(time.Nanosecond)
			},
		},
		{
			name: "reversed configuration timestamps",
			change: func(s *monitoring.CheckStatus) {
				s.Check.UpdatedAt =
					s.Check.CreatedAt.Add(-time.Second)
			},
		},
		{
			name: "unknown health state",
			change: func(s *monitoring.CheckStatus) {
				s.State = "unsupported"
			},
		},
		{
			name: "inconsistent disabled status",
			change: func(s *monitoring.CheckStatus) {
				s.State = monitoring.StateDisabled
			},
		},
		{
			name: "healthy without execution result",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult = nil
			},
		},
		{
			name: "unrelated result",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.CheckID =
					testMonitoringResponseOtherID
			},
		},
		{
			name: "obsolete result revision",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.Revision--
			},
		},
		{
			name: "result predates configuration",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.StartedAt =
					s.Check.UpdatedAt.Add(-time.Second)
			},
		},
		{
			name: "invalid publication sequence",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.Sequence = 0
			},
		},
		{
			name: "invalid execution classification",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.Classification =
					"unsupported"
			},
		},
		{
			name: "invalid HTTP status",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.HTTPStatus = 600
			},
		},
		{
			name: "invalid execution duration",
			change: func(s *monitoring.CheckStatus) {
				s.LatestResult.Duration =
					-time.Millisecond
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := testMonitoringResponseStatus()

			tt.change(&status)

			response, err := toMonitoringStatusResponse(
				status,
			)

			if !errors.Is(
				err,
				errInvalidMonitoringResponse,
			) {
				t.Fatalf(
					"expected invalid response error, got %v",
					err,
				)
			}

			if response != (monitoringStatusResponse{}) {
				t.Fatal("invalid status returned a partial response")
			}
		})
	}
}

func TestMonitoringResponseRejectsInvalidList(
	t *testing.T,
) {
	valid := testMonitoringResponseStatus()

	invalid := testMonitoringResponseStatus()
	invalid.Check.ID = "invalid"

	tests := []struct {
		name     string
		statuses []monitoring.CheckStatus
	}{
		{
			name: "invalid record after valid record",
			statuses: []monitoring.CheckStatus{
				valid,
				invalid,
			},
		},
		{
			name: "duplicate check identity",
			statuses: []monitoring.CheckStatus{
				valid,
				valid,
			},
		},
		{
			name: "excessive check capacity",
			statuses: make(
				[]monitoring.CheckStatus,
				monitoring.MaxChecks+1,
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, err := toMonitoringListResponse(
				tt.statuses,
			)

			if !errors.Is(
				err,
				errInvalidMonitoringResponse,
			) {
				t.Fatalf(
					"expected invalid list error, got %v",
					err,
				)
			}

			if response.Checks != nil ||
				response.Total != 0 {
				t.Fatal("invalid list returned partial data")
			}
		})
	}
}

func testMonitoringHistoryResults() []monitoring.Result {
	status := testMonitoringResponseStatus()

	first := *status.LatestResult

	second := first

	second.ID = testMonitoringResponseOtherID
	second.Sequence = first.Sequence - 1

	// Historical results may belong to a previous
	// configuration revision.
	second.Revision = first.Revision - 1

	second.Classification =
		monitoring.ResultTimeout

	second.HTTPStatus = 0

	return []monitoring.Result{
		first,
		second,
	}
}

func TestMonitoringHistoryResponse(t *testing.T) {
	results := testMonitoringHistoryResults()

	query := monitoring.HistoryQuery{
		Limit: 2,
	}

	page := monitoring.HistoryPage{
		Results: results,

		NextCursor: results[1].Sequence,
	}

	response, err := toMonitoringHistoryResponse(
		testMonitoringResponseCheckID,
		query,
		page,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(response.Results) != 2 ||
		response.NextCursor == nil {
		t.Fatal("incorrect monitoring history response")
	}

	if response.Results[0].Sequence != "42" ||
		response.Results[1].Sequence != "41" {
		t.Fatal("incorrect historical publication ordering")
	}

	if response.Results[0].Revision != "3" ||
		response.Results[1].Revision != "2" {
		t.Fatal("historical configuration revision was lost")
	}

	if response.Results[0].HTTPStatus == nil ||
		*response.Results[0].HTTPStatus != 200 {
		t.Fatal("HTTP status was not preserved")
	}

	if response.Results[1].HTTPStatus != nil ||
		response.Results[1].Classification != "timeout" {
		t.Fatal("incorrect historical failure representation")
	}

	beforeSequence, err :=
		decodeMonitoringCursor(
			testMonitoringResponseCheckID,
			*response.NextCursor,
		)

	if err != nil {
		t.Fatal(err)
	}

	if beforeSequence != results[1].Sequence {
		t.Fatal("incorrect continuation boundary")
	}

	object := monitoringResponseObject(
		t,
		response,
	)

	if len(object) != 2 {
		t.Fatal("unexpected history response fields")
	}

	if _, exists := object["results"]; !exists {
		t.Fatal("missing results field")
	}

	if _, exists := object["next_cursor"]; !exists {
		t.Fatal("missing continuation field")
	}
}

func TestMonitoringHistoryResponseEmpty(t *testing.T) {
	response, err := toMonitoringHistoryResponse(
		testMonitoringResponseCheckID,
		monitoring.HistoryQuery{},
		monitoring.HistoryPage{},
	)

	if err != nil {
		t.Fatal(err)
	}

	requireMonitoringResponseObject(
		t,
		monitoringResponseObject(t, response),
		map[string]string{
			"results":     "[]",
			"next_cursor": "null",
		},
	)
}

func TestMonitoringHistoryResponseFinalPage(
	t *testing.T,
) {
	results := testMonitoringHistoryResults()

	for _, limit := range []int{
		2,
		10,
	} {
		response, err := toMonitoringHistoryResponse(
			testMonitoringResponseCheckID,
			monitoring.HistoryQuery{
				Limit: limit,
			},
			monitoring.HistoryPage{
				Results: results,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		if len(response.Results) != 2 ||
			response.NextCursor != nil {
			t.Fatal("final page has an unexpected continuation")
		}

		object := monitoringResponseObject(
			t,
			response,
		)

		if string(object["next_cursor"]) != "null" {
			t.Fatal("final page cursor is not JSON null")
		}
	}
}

func TestMonitoringHistoryResponsePrecision(
	t *testing.T,
) {
	results := testMonitoringHistoryResults()

	results[0].Sequence = math.MaxInt64
	results[0].Revision = math.MaxInt64

	response, err := toMonitoringHistoryResponse(
		testMonitoringResponseCheckID,
		monitoring.HistoryQuery{
			Limit: 1,
		},
		monitoring.HistoryPage{
			Results: results[:1],

			NextCursor: math.MaxInt64,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	object := monitoringResponseObject(
		t,
		response.Results[0],
	)

	const expected = `"9223372036854775807"`

	for _, field := range []string{
		"revision",
		"sequence",
	} {
		if string(object[field]) != expected {
			t.Fatal("historical integer precision was lost")
		}
	}

	if response.NextCursor == nil {
		t.Fatal("missing continuation cursor")
	}

	boundary, err := decodeMonitoringCursor(
		testMonitoringResponseCheckID,
		*response.NextCursor,
	)

	if err != nil {
		t.Fatal(err)
	}

	if boundary != math.MaxInt64 {
		t.Fatal("continuation sequence lost precision")
	}
}

func TestMonitoringHistoryResponseRejectsInvalid(
	t *testing.T,
) {
	tests := []struct {
		name string

		change func(
			*monitoring.HistoryQuery,
			*monitoring.HistoryPage,
		)
	}{
		{
			name: "negative limit",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.Limit = -1
			},
		},
		{
			name: "excessive limit",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.Limit = monitoring.MaxHistoryLimit + 1
			},
		},
		{
			name: "negative continuation boundary",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.BeforeSequence = -1
			},
		},
		{
			name: "oversized result page",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.Limit = 1
			},
		},
		{
			name: "unrelated check result",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results[1].CheckID =
					testMonitoringResponseOtherID
			},
		},
		{
			name: "duplicate result identity",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results[1].ID =
					p.Results[0].ID
			},
		},
		{
			name: "duplicate publication sequence",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results[1].Sequence =
					p.Results[0].Sequence
			},
		},
		{
			name: "ascending publication order",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results[0], p.Results[1] =
					p.Results[1], p.Results[0]
			},
		},
		{
			name: "inclusive continuation boundary",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.BeforeSequence =
					p.Results[0].Sequence
			},
		},
		{
			name: "result newer than continuation",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.BeforeSequence =
					p.Results[0].Sequence - 1
			},
		},
		{
			name: "negative next cursor",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.NextCursor = -1
			},
		},
		{
			name: "incorrect next cursor",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.NextCursor =
					p.Results[0].Sequence
			},
		},
		{
			name: "partial page with continuation",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				q.Limit = 10
			},
		},
		{
			name: "empty page with continuation",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results = nil
			},
		},
		{
			name: "invalid execution result",
			change: func(
				q *monitoring.HistoryQuery,
				p *monitoring.HistoryPage,
			) {
				p.Results[1].Classification =
					"unsupported"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := testMonitoringHistoryResults()

			query := monitoring.HistoryQuery{
				Limit: 2,
			}

			page := monitoring.HistoryPage{
				Results: results,

				NextCursor: results[1].Sequence,
			}

			tt.change(&query, &page)

			response, err :=
				toMonitoringHistoryResponse(
					testMonitoringResponseCheckID,
					query,
					page,
				)

			if !errors.Is(
				err,
				errInvalidMonitoringResponse,
			) {
				t.Fatalf(
					"expected invalid history response, got %v",
					err,
				)
			}

			if response.Results != nil ||
				response.NextCursor != nil {
				t.Fatal("invalid history returned partial data")
			}
		})
	}
}
