package httpserver

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const testMonitoringCreatePayload = `{
	"name": "NAS HTTPS",
	"type": "https",
	"address": "192.168.1.10",
	"port": 443,
	"path": "/health",
	"server_name": "nas.home.arpa",
	"interval_seconds": 60,
	"timeout_seconds": 5
}`

func testMonitoringUpdatePayload(
	revision string,
) string {
	return strings.TrimSuffix(
		testMonitoringCreatePayload,
		"}",
	) + `,"expected_revision":` +
		revision + `}`
}

func TestMonitoringRequestCreate(t *testing.T) {
	request, err := parseMonitoringConfigRequest(
		[]byte(testMonitoringCreatePayload),
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	expected := monitoring.CheckConfig{
		Name:       "NAS HTTPS",
		Type:       monitoring.TypeHTTPS,
		Address:    netip.MustParseAddr("192.168.1.10"),
		Port:       443,
		Path:       "/health",
		ServerName: "nas.home.arpa",

		Interval: 60 * time.Second,
		Timeout:  5 * time.Second,
		Enabled:  false,
	}

	if request.config != expected {
		t.Fatal("incorrect parsed monitoring configuration")
	}

	if request.expectedRevision != 0 {
		t.Fatal("creation unexpectedly accepted a revision")
	}
}

func TestMonitoringRequestUpdate(t *testing.T) {
	for _, revision := range []struct {
		raw      string
		expected int64
	}{
		{`"1"`, 1},
		{`"3"`, 3},
		{`"9007199254740993"`, 9007199254740993},
		{`"9223372036854775807"`, math.MaxInt64},
	} {
		t.Run(revision.raw, func(t *testing.T) {
			request, err := parseMonitoringConfigRequest(
				[]byte(
					testMonitoringUpdatePayload(
						revision.raw,
					),
				),
				true,
			)
			if err != nil {
				t.Fatal(err)
			}

			if request.expectedRevision != revision.expected {
				t.Fatal("configuration revision lost precision")
			}

			if request.config.Enabled {
				t.Fatal("replacement unexpectedly enabled configuration")
			}

			if request.config.Name != "NAS HTTPS" {
				t.Fatal("incorrect replacement configuration")
			}
		})
	}
}

func TestMonitoringRequestSupportedProtocols(
	t *testing.T,
) {
	tests := []struct {
		name       string
		kind       monitoring.CheckType
		port       int
		path       string
		serverName string
	}{
		{
			name: "TCP",
			kind: monitoring.TypeTCP,
			port: 22,
		},
		{
			name: "HTTP",
			kind: monitoring.TypeHTTP,
			port: 80,
			path: "/health",
		},
		{
			name: "HTTPS DNS identity",
			kind: monitoring.TypeHTTPS,
			port: 443,
			path: "/health",

			serverName: "nas.home.arpa",
		},
		{
			name: "HTTPS IP identity",
			kind: monitoring.TypeHTTPS,
			port: 443,
			path: "/health",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := json.Marshal(
				map[string]any{
					"name":             tt.name,
					"type":             string(tt.kind),
					"address":          "10.1.2.3",
					"port":             tt.port,
					"path":             tt.path,
					"server_name":      tt.serverName,
					"interval_seconds": 60,
					"timeout_seconds":  5,
				},
			)
			if err != nil {
				t.Fatal(err)
			}

			request, err := parseMonitoringConfigRequest(
				payload,
				false,
			)
			if err != nil {
				t.Fatal(err)
			}

			if request.config.Type != tt.kind ||
				request.config.Port != uint16(tt.port) ||
				request.config.Path != tt.path ||
				request.config.ServerName != tt.serverName {
				t.Fatal("protocol configuration was not preserved")
			}
		})
	}
}

func TestMonitoringRequestRequiredFields(t *testing.T) {
	for _, field := range []string{
		"name",
		"type",
		"address",
		"port",
		"path",
		"server_name",
		"interval_seconds",
		"timeout_seconds",
	} {
		t.Run(field, func(t *testing.T) {
			var object map[string]json.RawMessage

			if err := json.Unmarshal(
				[]byte(testMonitoringCreatePayload),
				&object,
			); err != nil {
				t.Fatal(err)
			}

			delete(object, field)

			payload, err := json.Marshal(object)
			if err != nil {
				t.Fatal(err)
			}

			request, err := parseMonitoringConfigRequest(
				payload,
				false,
			)

			if !errors.Is(err, errInvalidMonitoringRequest) ||
				request != (monitoringConfigRequest{}) {
				t.Fatal("missing configuration field was accepted")
			}
		})
	}

	_, err := parseMonitoringConfigRequest(
		[]byte(testMonitoringCreatePayload),
		true,
	)

	if !errors.Is(err, errInvalidMonitoringRequest) {
		t.Fatal("replacement accepted missing expected revision")
	}
}

func TestMonitoringRequestRejectsInvalidObjects(
	t *testing.T,
) {
	appendField := func(field string) string {
		return strings.TrimSuffix(
			testMonitoringCreatePayload,
			"}",
		) + "," + field + "}"
	}

	tests := []struct {
		name    string
		payload string
	}{
		{"empty body", ""},
		{"null document", `null`},
		{"array document", `[]`},
		{"empty object", `{}`},
		{"boolean document", `true`},
		{"string document", `"invalid"`},
		{
			"second JSON document",
			testMonitoringCreatePayload + `{}`,
		},
		{
			"trailing data",
			testMonitoringCreatePayload + `invalid`,
		},
		{
			"trailing comma",
			strings.TrimSuffix(
				testMonitoringCreatePayload,
				"}",
			) + ",}",
		},
		{
			"duplicate name",
			appendField(`"name":"duplicate"`),
		},
		{
			"duplicate numeric field",
			appendField(`"port":443`),
		},
		{
			"duplicate escaped field",
			appendField(`"\u006eame":"duplicate"`),
		},
		{
			"unknown field",
			appendField(`"unexpected":true`),
		},
		{
			"enabled field",
			appendField(`"enabled":true`),
		},
		{
			"identity field",
			appendField(`"id":"invalid"`),
		},
		{
			"revision field",
			appendField(`"revision":"1"`),
		},
		{
			"administrator identity",
			appendField(`"administrator_id":"invalid"`),
		},
		{
			"creation revision",
			appendField(`"expected_revision":"1"`),
		},
		{
			"uppercase field",
			strings.Replace(
				testMonitoringCreatePayload,
				`"name"`,
				`"Name"`,
				1,
			),
		},
		{
			"escaped canonical field",
			strings.Replace(
				testMonitoringCreatePayload,
				`"name"`,
				`"\u006eame"`,
				1,
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := parseMonitoringConfigRequest(
				[]byte(tt.payload),
				false,
			)

			if !errors.Is(err, errInvalidMonitoringRequest) {
				t.Fatalf(
					"expected invalid request, got %v",
					err,
				)
			}

			if request != (monitoringConfigRequest{}) {
				t.Fatal("invalid request returned partial configuration")
			}
		})
	}
}

func TestMonitoringRequestRejectsInvalidValues(
	t *testing.T,
) {
	tests := []struct {
		name string
		old  string
		new  string
	}{
		{"null name", `"NAS HTTPS"`, `null`},
		{"numeric name", `"NAS HTTPS"`, `123`},
		{"boolean name", `"NAS HTTPS"`, `true`},
		{"object name", `"NAS HTTPS"`, `{}`},
		{"array name", `"NAS HTTPS"`, `[]`},
		{"empty name", `"NAS HTTPS"`, `""`},
		{"leading name whitespace", `"NAS HTTPS"`, `" NAS"`},
		{"control character", `"NAS HTTPS"`, `"NAS\nHTTPS"`},
		{"high surrogate", `"NAS HTTPS"`, `"\ud800"`},
		{"low surrogate", `"NAS HTTPS"`, `"\udc00"`},
		{"invalid surrogate pair", `"NAS HTTPS"`, `"\ud800\u0041"`},
		{"invalid UTF-8", `"NAS HTTPS"`, "\"\xff\""},
		{"invalid type", `"https"`, `"icmp"`},
		{"uppercase type", `"https"`, `"HTTPS"`},
		{"public address", `"192.168.1.10"`, `"8.8.8.8"`},
		{"loopback address", `"192.168.1.10"`, `"127.0.0.1"`},
		{"hostname address", `"192.168.1.10"`, `"nas.home.arpa"`},
		{"IPv6 address", `"192.168.1.10"`, `"fd00::1"`},
		{"mapped IPv4", `"192.168.1.10"`, `"::ffff:192.168.1.10"`},
		{"noncanonical IPv4", `"192.168.1.10"`, `"192.168.1.010"`},
		{"zero port", `"port": 443`, `"port": 0`},
		{"negative port", `"port": 443`, `"port": -1`},
		{"oversized port", `"port": 443`, `"port": 65536`},
		{"quoted port", `"port": 443`, `"port": "443"`},
		{"null port", `"port": 443`, `"port": null`},
		{"fractional port", `"port": 443`, `"port": 443.0`},
		{"exponent port", `"port": 443`, `"port": 443e0`},
		{"leading zero port", `"port": 443`, `"port": 0443`},
		{"overflow port", `"port": 443`, `"port": 9223372036854775808`},
		{"relative path", `"/health"`, `"health"`},
		{"query in path", `"/health"`, `"/health?key=value"`},
		{"dot path", `"/health"`, `"/../health"`},
		{"escaped path", `"/health"`, `"/%68ealth"`},
		{"double slash", `"/health"`, `"//health"`},
		{"uppercase TLS name", `"nas.home.arpa"`, `"NAS.home.arpa"`},
		{"wildcard TLS name", `"nas.home.arpa"`, `"*.home.arpa"`},
		{"IP TLS name", `"nas.home.arpa"`, `"192.168.1.10"`},
		{"short interval", `"interval_seconds": 60`, `"interval_seconds": 29`},
		{"long interval", `"interval_seconds": 60`, `"interval_seconds": 86401`},
		{"overflow interval", `"interval_seconds": 60`, `"interval_seconds": 9223372036854775807`},
		{"zero timeout", `"timeout_seconds": 5`, `"timeout_seconds": 0`},
		{"long timeout", `"timeout_seconds": 5`, `"timeout_seconds": 11`},
		{"fractional timeout", `"timeout_seconds": 5`, `"timeout_seconds": 5.5`},
		{"TCP with HTTPS settings", `"https"`, `"tcp"`},
		{"HTTP with TLS settings", `"https"`, `"http"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := strings.Replace(
				testMonitoringCreatePayload,
				tt.old,
				tt.new,
				1,
			)

			if payload == testMonitoringCreatePayload {
				t.Fatal("test did not modify request payload")
			}

			request, err := parseMonitoringConfigRequest(
				[]byte(payload),
				false,
			)

			if !errors.Is(err, errInvalidMonitoringRequest) ||
				request != (monitoringConfigRequest{}) {
				t.Fatalf(
					"invalid configuration was accepted: %v",
					err,
				)
			}
		})
	}
}

func TestMonitoringRequestUnicode(t *testing.T) {
	for _, value := range []struct {
		raw      string
		expected string
	}{
		{`"NAS Café"`, "NAS Café"},
		{`"NAS Caf\u00e9"`, "NAS Café"},
		{`"NAS \ud83d\ude80"`, "NAS 🚀"},
		{`"NAS \ufffd"`, "NAS �"},
	} {
		payload := strings.Replace(
			testMonitoringCreatePayload,
			`"NAS HTTPS"`,
			value.raw,
			1,
		)

		request, err := parseMonitoringConfigRequest(
			[]byte(payload),
			false,
		)
		if err != nil {
			t.Fatal(err)
		}

		if request.config.Name != value.expected {
			t.Fatal("valid Unicode representation was altered")
		}
	}
}

func TestMonitoringRequestRejectsInvalidRevisions(
	t *testing.T,
) {
	for _, revision := range []string{
		`null`,
		`1`,
		`true`,
		`{}`,
		`[]`,
		`""`,
		`"0"`,
		`"-1"`,
		`"+1"`,
		`"01"`,
		`"1.0"`,
		`"1e1"`,
		`" 1"`,
		`"1 "`,
		`"9223372036854775808"`,
	} {
		t.Run(revision, func(t *testing.T) {
			request, err := parseMonitoringConfigRequest(
				[]byte(
					testMonitoringUpdatePayload(
						revision,
					),
				),
				true,
			)

			if !errors.Is(err, errInvalidMonitoringRequest) ||
				request != (monitoringConfigRequest{}) {
				t.Fatal("invalid expected revision was accepted")
			}
		})
	}

	// Repeated expected revisions must not silently
	// select the last supplied value.
	payload := strings.TrimSuffix(
		testMonitoringUpdatePayload(`"1"`),
		"}",
	) + `,"expected_revision":"2"}`

	_, err := parseMonitoringConfigRequest(
		[]byte(payload),
		true,
	)

	if !errors.Is(err, errInvalidMonitoringRequest) {
		t.Fatal("duplicate expected revision was accepted")
	}
}

func TestMonitoringRequestConfigurationBounds(
	t *testing.T,
) {
	payload := strings.Replace(
		testMonitoringCreatePayload,
		`"port": 443`,
		`"port": 65535`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"interval_seconds": 60`,
		`"interval_seconds": 86400`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"timeout_seconds": 5`,
		`"timeout_seconds": 10`,
		1,
	)

	request, err := parseMonitoringConfigRequest(
		[]byte(payload),
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if request.config.Port != 65535 ||
		request.config.Interval != monitoring.MaxInterval ||
		request.config.Timeout != monitoring.MaxTimeout {
		t.Fatal("maximum configuration values were not preserved")
	}

	payload = strings.Replace(
		testMonitoringCreatePayload,
		`"port": 443`,
		`"port": 1`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"interval_seconds": 60`,
		`"interval_seconds": 30`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"timeout_seconds": 5`,
		`"timeout_seconds": 1`,
		1,
	)

	request, err = parseMonitoringConfigRequest(
		[]byte(payload),
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	if request.config.Port != 1 ||
		request.config.Interval != monitoring.MinInterval ||
		request.config.Timeout != monitoring.MinTimeout {
		t.Fatal("minimum configuration values were not preserved")
	}
}

func TestMonitoringRequestHTTPBoundary(t *testing.T) {
	tests := []struct {
		name            string
		query           string
		contentTypes    []string
		contentEncoding string
		payload         string
		expected        error
	}{
		{
			name:         "JSON request",
			contentTypes: []string{"application/json"},
			payload:      testMonitoringCreatePayload,
		},
		{
			name: "UTF-8 charset",
			contentTypes: []string{
				"application/json; charset=utf-8",
			},
			payload: testMonitoringCreatePayload,
		},
		{
			name: "quoted charset",
			contentTypes: []string{
				`application/json; charset="UTF-8"`,
			},
			payload: testMonitoringCreatePayload,
		},
		{
			name:     "missing media type",
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name:         "incorrect media type",
			contentTypes: []string{"text/plain"},
			payload:      testMonitoringCreatePayload,
			expected:     errUnsupportedMonitoringMediaType,
		},
		{
			name: "duplicate content type",
			contentTypes: []string{
				"application/json",
				"application/json",
			},
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name: "unsupported charset",
			contentTypes: []string{
				"application/json; charset=utf-16",
			},
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name: "duplicate charset",
			contentTypes: []string{
				"application/json; charset=utf-8; charset=utf-8",
			},
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name: "unsupported parameter",
			contentTypes: []string{
				"application/json; version=1",
			},
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name: "extended charset parameter",
			contentTypes: []string{
				"application/json; charset*=utf-8''utf-8",
			},
			payload:  testMonitoringCreatePayload,
			expected: errUnsupportedMonitoringMediaType,
		},
		{
			name:            "compressed body",
			contentTypes:    []string{"application/json"},
			contentEncoding: "gzip",
			payload:         testMonitoringCreatePayload,
			expected:        errUnsupportedMonitoringMediaType,
		},
		{
			name:            "identity encoding header",
			contentTypes:    []string{"application/json"},
			contentEncoding: "identity",
			payload:         testMonitoringCreatePayload,
			expected:        errUnsupportedMonitoringMediaType,
		},
		{
			name:         "unexpected query",
			query:        "?enabled=true",
			contentTypes: []string{"application/json"},
			payload:      testMonitoringCreatePayload,
			expected:     errInvalidMonitoringRequest,
		},
		{
			name:         "empty query marker",
			query:        "?",
			contentTypes: []string{"application/json"},
			payload:      testMonitoringCreatePayload,
			expected:     errInvalidMonitoringRequest,
		},
		{
			name:         "empty request",
			contentTypes: []string{"application/json"},
			expected:     errInvalidMonitoringRequest,
		},
		{
			name:         "invalid JSON",
			contentTypes: []string{"application/json"},
			payload:      "{",
			expected:     errInvalidMonitoringRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodPost,
				"https://127.0.0.1:8443"+
					monitoringChecksPath+tt.query,
				strings.NewReader(tt.payload),
			)

			for _, contentType := range tt.contentTypes {
				request.Header.Add(
					"Content-Type",
					contentType,
				)
			}

			if tt.contentEncoding != "" {
				request.Header.Set(
					"Content-Encoding",
					tt.contentEncoding,
				)
			}

			result, err := decodeMonitoringConfigRequest(
				httptest.NewRecorder(),
				request,
				false,
			)

			if !errors.Is(err, tt.expected) {
				t.Fatalf(
					"expected %v, got %v",
					tt.expected,
					err,
				)
			}

			if tt.expected != nil {
				if result != (monitoringConfigRequest{}) {
					t.Fatal("rejected request returned configuration")
				}
				return
			}

			if result.config.Name != "NAS HTTPS" {
				t.Fatal("valid request returned incorrect configuration")
			}
		})
	}
}

func TestMonitoringRequestBodyLimit(t *testing.T) {
	for _, size := range []int{
		maxMonitoringRequestBytes - 1,
		maxMonitoringRequestBytes,
		maxMonitoringRequestBytes + 1,
	} {
		payload := testMonitoringCreatePayload +
			strings.Repeat(
				" ",
				size-len(testMonitoringCreatePayload),
			)

		request := httptest.NewRequest(
			http.MethodPost,
			"https://127.0.0.1:8443"+
				monitoringChecksPath,
			strings.NewReader(payload),
		)

		request.Header.Set(
			"Content-Type",
			"application/json",
		)

		// Verify actual body size enforcement without
		// relying on a declared Content-Length.
		request.ContentLength = -1

		result, err := decodeMonitoringConfigRequest(
			httptest.NewRecorder(),
			request,
			false,
		)

		if size > maxMonitoringRequestBytes {
			if !errors.Is(err, errMonitoringRequestTooLarge) ||
				result != (monitoringConfigRequest{}) {
				t.Fatal("oversized monitoring body was accepted")
			}
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if result.config.Name != "NAS HTTPS" {
			t.Fatal("bounded request lost configuration")
		}
	}
}
