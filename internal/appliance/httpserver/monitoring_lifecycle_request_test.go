package httpserver

import (
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMonitoringLifecycleRevisionRequest(
	t *testing.T,
) {
	tests := []struct {
		payload  string
		expected int64
	}{
		{`{"expected_revision":"1"}`, 1},
		{`{"expected_revision":"42"}`, 42},
		{
			`{"expected_revision":"9007199254740993"}`,
			9007199254740993,
		},
		{
			`{"expected_revision":"9223372036854775807"}`,
			math.MaxInt64,
		},
	}

	for _, tt := range tests {
		revision, err :=
			parseMonitoringRevisionRequest(
				[]byte(tt.payload),
			)

		if err != nil ||
			revision != tt.expected {
			t.Fatalf(
				"incorrect revision: %d, %v",
				revision,
				err,
			)
		}
	}
}

func TestMonitoringLifecycleInvalidRevisionRequests(
	t *testing.T,
) {
	for _, payload := range []string{
		``,
		`null`,
		`[]`,
		`{}`,
		`{"expected_revision":null}`,
		`{"expected_revision":1}`,
		`{"expected_revision":true}`,
		`{"expected_revision":""}`,
		`{"expected_revision":"0"}`,
		`{"expected_revision":"-1"}`,
		`{"expected_revision":"+1"}`,
		`{"expected_revision":"01"}`,
		`{"expected_revision":"1.0"}`,
		`{"expected_revision":"1e1"}`,
		`{"expected_revision":" 1"}`,
		`{"expected_revision":"9223372036854775808"}`,
		`{"expected_revision":"\ud800"}`,
		`{"expected_revision":"1","enabled":true}`,
		`{"expected_revision":"1","expected_revision":"2"}`,
		`{"Expected_Revision":"1"}`,
		`{"\u0065xpected_revision":"1"}`,
		`{"expected_revision":"1"}{}`,
	} {
		t.Run(payload, func(t *testing.T) {
			revision, err :=
				parseMonitoringRevisionRequest(
					[]byte(payload),
				)

			if !errors.Is(
				err,
				errInvalidMonitoringRequest,
			) || revision != 0 {
				t.Fatal("invalid lifecycle request accepted")
			}
		})
	}
}

func TestMonitoringLifecycleDeleteQuery(
	t *testing.T,
) {
	tests := []struct {
		query    string
		expected int64
	}{
		{"expected_revision=1", 1},
		{"expected_revision=42", 42},
		{
			"expected_revision=9007199254740993",
			9007199254740993,
		},
		{
			"expected_revision=9223372036854775807",
			math.MaxInt64,
		},
	}

	for _, tt := range tests {
		revision, err :=
			parseMonitoringDeleteQuery(
				tt.query,
			)

		if err != nil ||
			revision != tt.expected {
			t.Fatalf(
				"incorrect deletion revision: %d, %v",
				revision,
				err,
			)
		}
	}
}

func TestMonitoringLifecycleInvalidDeleteQueries(
	t *testing.T,
) {
	for _, query := range []string{
		"",
		"expected_revision",
		"expected_revision=",
		"expected_revision=0",
		"expected_revision=-1",
		"expected_revision=01",
		"expected_revision=%2B1",
		"expected_revision=1.0",
		"expected_revision=1e1",
		"expected_revision=1%20",
		"expected_revision=9223372036854775808",
		"expected_revision=%ZZ",
		"expected_revision=1&expected_revision=2",
		"expected_revision=1&",
		"&expected_revision=1",
		"expected_revision=1&force=true",
		"expected_revision=1;force=true",
		"revision=1",
		"force=true",
		strings.Repeat("a", maxMonitoringQueryLength+1),
	} {
		t.Run(query, func(t *testing.T) {
			revision, err :=
				parseMonitoringDeleteQuery(query)

			if !errors.Is(
				err,
				errInvalidMonitoringRequest,
			) || revision != 0 {
				t.Fatal("invalid deletion query accepted")
			}
		})
	}
}

func TestMonitoringLifecycleDeleteBody(
	t *testing.T,
) {
	tests := []struct {
		name     string
		payload  string
		unknown  bool
		encoding string
		expected error
	}{
		{
			name: "empty body",
		},
		{
			name:    "unknown empty body",
			unknown: true,
		},
		{
			name:     "JSON body",
			payload:  `{}`,
			expected: errInvalidMonitoringRequest,
		},
		{
			name:     "whitespace body",
			payload:  " ",
			expected: errInvalidMonitoringRequest,
		},
		{
			name:     "unknown nonempty body",
			payload:  `{}`,
			unknown:  true,
			expected: errInvalidMonitoringRequest,
		},
		{
			name:     "encoded request",
			encoding: "gzip",
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name:     "identity encoding",
			encoding: "identity",
			expected: errUnsupportedMonitoringMediaType,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodDelete,
				"https://127.0.0.1:8443"+
					monitoringChecksPath+
					"/"+testMonitoringResponseCheckID+
					"?expected_revision=1",
				strings.NewReader(tt.payload),
			)

			if tt.unknown {
				request.ContentLength = -1
			}

			if tt.encoding != "" {
				request.Header.Set(
					"Content-Encoding",
					tt.encoding,
				)
			}

			revision, err :=
				decodeMonitoringDeleteRequest(
					request,
				)

			if !errors.Is(err, tt.expected) {
				t.Fatalf(
					"expected %v, got %v",
					tt.expected,
					err,
				)
			}

			if tt.expected == nil &&
				revision != 1 {
				t.Fatal("valid deletion lost revision")
			}

			if tt.expected != nil &&
				revision != 0 {
				t.Fatal("invalid deletion returned revision")
			}
		})
	}
}
