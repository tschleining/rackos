package httpserver

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/connectors/proxmox"
)

const testConnectorConfigRequestJSON = `{
	"name": "Proxmox Homelab",
	"type": "proxmox",
	"address": "192.168.1.10",
	"port": 8006,
	"server_name": "pve.home.arpa",
	"interval_seconds": 60,
	"timeout_seconds": 15
}`

func testConnectorUpdateRequestJSON(
	revision string,
) string {
	return strings.TrimSuffix(
		testConnectorConfigRequestJSON,
		"}",
	) + `,"expected_revision":` + revision + `}`
}

func newConnectorConfigHTTPRequest(
	body string,
) *http.Request {
	request := httptest.NewRequest(
		http.MethodPost,
		connectorsPath,
		strings.NewReader(body),
	)

	request.Header.Set(
		"Content-Type",
		"application/json",
	)

	return request
}
func TestConnectorRequestConfiguration(t *testing.T) {
	request, err := parseConnectorConfigRequest(
		[]byte(testConnectorConfigRequestJSON),
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := request.config

	if cfg.Name != "Proxmox Homelab" ||
		cfg.Type != connectors.TypeProxmox ||
		cfg.Address.String() != "192.168.1.10" ||
		cfg.Port != 8006 ||
		cfg.ServerName != "pve.home.arpa" ||
		cfg.Interval != time.Minute ||
		cfg.Timeout != 15*time.Second ||
		cfg.Enabled ||
		request.expectedRevision != 0 {
		t.Fatal("incorrect connector configuration request")
	}
}

func TestConnectorRequestConfigurationUpdate(
	t *testing.T,
) {
	for _, tt := range []struct {
		revision string
		expected int64
	}{
		{`"1"`, 1},
		{`"42"`, 42},
		{`"9223372036854775807"`, math.MaxInt64},
	} {
		request, err := parseConnectorConfigRequest(
			[]byte(
				testConnectorUpdateRequestJSON(
					tt.revision,
				),
			),
			true,
		)
		if err != nil {
			t.Fatal(err)
		}

		if request.expectedRevision != tt.expected ||
			request.config.Enabled {
			t.Fatal("incorrect configuration replacement request")
		}
	}
}

func TestConnectorRequestConfigurationBoundaries(
	t *testing.T,
) {
	tests := []struct {
		name string
		old  string
		new  string
	}{
		{
			"minimum interval",
			`"interval_seconds": 60`,
			`"interval_seconds": 30`,
		},
		{
			"maximum interval",
			`"interval_seconds": 60`,
			`"interval_seconds": 86400`,
		},
		{
			"minimum timeout",
			`"timeout_seconds": 15`,
			`"timeout_seconds": 1`,
		},
		{
			"maximum timeout",
			`"timeout_seconds": 15`,
			`"timeout_seconds": 30`,
		},
		{
			"maximum port",
			`"port": 8006`,
			`"port": 65535`,
		},
		{
			"IP certificate identity",
			`"server_name": "pve.home.arpa"`,
			`"server_name": ""`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := strings.Replace(
				testConnectorConfigRequestJSON,
				tt.old,
				tt.new,
				1,
			)

			request, err :=
				parseConnectorConfigRequest(
					[]byte(payload),
					false,
				)
			if err != nil {
				t.Fatal(err)
			}

			if err := request.config.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestConnectorRequestRejectsInvalidObject(
	t *testing.T,
) {
	appendField := func(field string) string {
		return strings.TrimSuffix(
			testConnectorConfigRequestJSON,
			"}",
		) + "," + field + "}"
	}

	tests := []struct {
		name    string
		payload string
	}{
		{"empty body", ""},
		{"empty object", `{}`},
		{"array", `[]`},
		{"null document", `null`},

		{
			"additional JSON document",
			testConnectorConfigRequestJSON + `{}`,
		},
		{
			"trailing content",
			testConnectorConfigRequestJSON + `invalid`,
		},
		{
			"duplicate field",
			appendField(`"name":"Duplicate"`),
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
			"credential generation",
			appendField(`"credential_generation":"1"`),
		},
		{
			"credential provisioning state",
			appendField(`"credentials_provisioned":true`),
		},
		{
			"credential secret",
			appendField(`"token_secret":"synthetic-secret"`),
		},
		{
			"revision during creation",
			appendField(`"expected_revision":"1"`),
		},
		{
			"missing field",
			strings.Replace(
				testConnectorConfigRequestJSON,
				`"port": 8006,`,
				"",
				1,
			),
		},
		{
			"null field",
			strings.Replace(
				testConnectorConfigRequestJSON,
				`"port": 8006`,
				`"port": null`,
				1,
			),
		},
		{
			"case-altered field",
			strings.Replace(
				testConnectorConfigRequestJSON,
				`"name"`,
				`"Name"`,
				1,
			),
		},
		{
			"escaped field name",
			strings.Replace(
				testConnectorConfigRequestJSON,
				`"name"`,
				`"na\u006de"`,
				1,
			),
		},
		{
			"invalid UTF-8",
			testConnectorConfigRequestJSON + "\xff",
		},
		{
			"unpaired Unicode surrogate",
			strings.Replace(
				testConnectorConfigRequestJSON,
				`"Proxmox Homelab"`,
				`"\ud800"`,
				1,
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err :=
				parseConnectorConfigRequest(
					[]byte(tt.payload),
					false,
				)

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) || request != (connectorConfigRequest{}) {
				t.Fatal("invalid connector object accepted")
			}
		})
	}
}
func TestConnectorRequestRejectsInvalidConfiguration(
	t *testing.T,
) {
	tests := []struct {
		name string
		old  string
		new  string
	}{
		{
			"empty name",
			`"Proxmox Homelab"`,
			`""`,
		},
		{
			"unsupported connector",
			`"proxmox"`,
			`"unsupported"`,
		},
		{
			"malformed address",
			`"192.168.1.10"`,
			`"not-an-address"`,
		},
		{
			"public address",
			`"192.168.1.10"`,
			`"8.8.8.8"`,
		},
		{
			"loopback address",
			`"192.168.1.10"`,
			`"127.0.0.1"`,
		},
		{
			"IPv6 address",
			`"192.168.1.10"`,
			`"fd00::1"`,
		},
		{
			"mapped IPv4 address",
			`"192.168.1.10"`,
			`"::ffff:192.168.1.10"`,
		},
		{
			"hostname instead of address",
			`"192.168.1.10"`,
			`"pve.home.arpa"`,
		},
		{
			"noncanonical address",
			`"192.168.1.10"`,
			`"192.168.001.10"`,
		},
		{
			"invalid server name",
			`"pve.home.arpa"`,
			`"https://pve.home.arpa"`,
		},
		{
			"zero port",
			`"port": 8006`,
			`"port": 0`,
		},
		{
			"port overflow",
			`"port": 8006`,
			`"port": 65536`,
		},
		{
			"negative port",
			`"port": 8006`,
			`"port": -1`,
		},
		{
			"fractional port",
			`"port": 8006`,
			`"port": 8006.5`,
		},
		{
			"exponent port",
			`"port": 8006`,
			`"port": 8e3`,
		},
		{
			"quoted port",
			`"port": 8006`,
			`"port": "8006"`,
		},
		{
			"interval below minimum",
			`"interval_seconds": 60`,
			`"interval_seconds": 29`,
		},
		{
			"interval above maximum",
			`"interval_seconds": 60`,
			`"interval_seconds": 86401`,
		},
		{
			"interval integer overflow",
			`"interval_seconds": 60`,
			`"interval_seconds": 9223372036854775808`,
		},
		{
			"zero timeout",
			`"timeout_seconds": 15`,
			`"timeout_seconds": 0`,
		},
		{
			"excessive timeout",
			`"timeout_seconds": 15`,
			`"timeout_seconds": 31`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := strings.Replace(
				testConnectorConfigRequestJSON,
				tt.old,
				tt.new,
				1,
			)

			request, err :=
				parseConnectorConfigRequest(
					[]byte(payload),
					false,
				)

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) || request != (connectorConfigRequest{}) {
				t.Fatal("invalid connector configuration accepted")
			}
		})
	}
}
func TestConnectorRequestRejectsInvalidSchedule(
	t *testing.T,
) {
	payload := strings.Replace(
		testConnectorConfigRequestJSON,
		`"interval_seconds": 60`,
		`"interval_seconds": 30`,
		1,
	)

	payload = strings.Replace(
		payload,
		`"timeout_seconds": 15`,
		`"timeout_seconds": 30`,
		1,
	)

	request, err := parseConnectorConfigRequest(
		[]byte(payload),
		false,
	)

	if !errors.Is(
		err,
		errInvalidConnectorRequest,
	) || request != (connectorConfigRequest{}) {
		t.Fatal("timeout equal to interval was accepted")
	}
}
func TestConnectorRequestRejectsInvalidRevision(
	t *testing.T,
) {
	tests := []string{
		`""`,
		`"0"`,
		`"-1"`,
		`"+1"`,
		`"01"`,
		`"1.0"`,
		`"1e3"`,
		`" 1"`,
		`"1 "`,
		`"9223372036854775808"`,
		`1`,
		`1.0`,
		`null`,
		`true`,
		`[]`,
		`{}`,
	}

	for _, revision := range tests {
		t.Run(revision, func(t *testing.T) {
			request, err :=
				parseConnectorConfigRequest(
					[]byte(
						testConnectorUpdateRequestJSON(
							revision,
						),
					),
					true,
				)

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) || request != (connectorConfigRequest{}) {
				t.Fatal("invalid update revision accepted")
			}

			value, err := parseConnectorRevisionRequest(
				[]byte(
					`{"expected_revision":` +
						revision + `}`,
				),
			)

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) || value != 0 {
				t.Fatal("invalid lifecycle revision accepted")
			}
		})
	}

	// Configuration replacement requires
	// an explicit expected revision.
	request, err := parseConnectorConfigRequest(
		[]byte(testConnectorConfigRequestJSON),
		true,
	)

	if !errors.Is(
		err,
		errInvalidConnectorRequest,
	) || request != (connectorConfigRequest{}) {
		t.Fatal("update accepted without expected revision")
	}
}

func TestConnectorRequestLifecycleRevision(
	t *testing.T,
) {
	for _, tt := range []struct {
		payload  string
		expected int64
	}{
		{
			`{"expected_revision":"1"}`,
			1,
		},
		{
			`{"expected_revision":"42"}`,
			42,
		},
		{
			`{"expected_revision":"9223372036854775807"}`,
			math.MaxInt64,
		},
	} {
		value, err := parseConnectorRevisionRequest(
			[]byte(tt.payload),
		)
		if err != nil {
			t.Fatal(err)
		}

		if value != tt.expected {
			t.Fatal("incorrect lifecycle revision")
		}
	}

	for _, payload := range []string{
		`{}`,
		`{"expected_revision":"1","enabled":true}`,
		`{"expected_revision":"1","expected_revision":"2"}`,
		`{"expected_revision":"1"}{}`,
	} {
		value, err := parseConnectorRevisionRequest(
			[]byte(payload),
		)

		if !errors.Is(
			err,
			errInvalidConnectorRequest,
		) || value != 0 {
			t.Fatal("invalid lifecycle object accepted")
		}
	}
}
func TestConnectorRequestHTTPBoundary(t *testing.T) {
	tests := []struct {
		name   string
		change func(*http.Request)
		want   error
	}{
		{
			name: "valid JSON",
		},
		{
			name: "valid UTF-8 charset",

			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Type",
					"application/json; charset=utf-8",
				)
			},
		},
		{
			name: "missing content type",

			change: func(r *http.Request) {
				r.Header.Del("Content-Type")
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "incorrect content type",

			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Type",
					"text/plain",
				)
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "duplicate content type",

			change: func(r *http.Request) {
				r.Header.Add(
					"Content-Type",
					"application/json",
				)
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "unsupported charset",

			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Type",
					"application/json; charset=utf-16",
				)
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "duplicate charset",

			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Type",
					"application/json; charset=utf-8; charset=utf-8",
				)
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "compressed body",

			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Encoding",
					"gzip",
				)
			},

			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "unexpected query",

			change: func(r *http.Request) {
				r.URL.RawQuery = "enabled=true"
			},

			want: errInvalidConnectorRequest,
		},
		{
			name: "empty query",

			change: func(r *http.Request) {
				r.URL.ForceQuery = true
			},

			want: errInvalidConnectorRequest,
		},
		{
			name: "missing body",

			change: func(r *http.Request) {
				r.Body = nil
			},

			want: errInvalidConnectorRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := newConnectorConfigHTTPRequest(
				testConnectorConfigRequestJSON,
			)

			if tt.change != nil {
				tt.change(request)
			}

			result, err :=
				decodeConnectorConfigRequest(
					httptest.NewRecorder(),
					request,
					false,
				)

			if !errors.Is(err, tt.want) {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					err,
				)
			}

			if tt.want != nil {
				if result != (connectorConfigRequest{}) {
					t.Fatal("failed request returned configuration")
				}

				return
			}

			if result.config.Type !=
				connectors.TypeProxmox {
				t.Fatal("valid request lost configuration")
			}
		})
	}
}
func TestConnectorRequestBodyLimit(t *testing.T) {
	for _, extra := range []int{0, 1} {
		payload := testConnectorConfigRequestJSON +
			strings.Repeat(
				" ",
				maxConnectorConfigRequestBytes-
					len(testConnectorConfigRequestJSON)+extra,
			)

		request := newConnectorConfigHTTPRequest(
			payload,
		)

		result, err :=
			decodeConnectorConfigRequest(
				httptest.NewRecorder(),
				request,
				false,
			)

		if extra == 0 {
			if err != nil {
				t.Fatal(err)
			}

			if result.config.Type !=
				connectors.TypeProxmox {
				t.Fatal("maximum-size request lost configuration")
			}

			continue
		}

		if !errors.Is(
			err,
			errConnectorRequestTooLarge,
		) || result != (connectorConfigRequest{}) {
			t.Fatal("oversized HTTP request accepted")
		}

		// Direct parsing must enforce the same
		// body size limit as HTTP decoding.
		result, err = parseConnectorConfigRequest(
			[]byte(payload),
			false,
		)

		if !errors.Is(
			err,
			errConnectorRequestTooLarge,
		) || result != (connectorConfigRequest{}) {
			t.Fatal("oversized JSON payload accepted")
		}
	}
}
func TestConnectorRequestDeletion(t *testing.T) {
	tests := []struct {
		query    string
		expected int64
	}{
		{"expected_revision=1", 1},
		{"expected_revision=42", 42},
		{
			"expected_revision=9223372036854775807",
			math.MaxInt64,
		},
	}

	for _, tt := range tests {
		request := httptest.NewRequest(
			http.MethodDelete,
			connectorsPath+"/"+
				testConnectorResponseID+
				"?"+tt.query,
			nil,
		)

		revision, err :=
			decodeConnectorDeleteRequest(request)

		if err != nil {
			t.Fatal(err)
		}

		if revision != tt.expected {
			t.Fatal("incorrect deletion revision")
		}
	}
}

func TestConnectorRequestRejectsInvalidDeletion(
	t *testing.T,
) {
	tests := []string{
		"",
		"expected_revision=",
		"expected_revision=0",
		"expected_revision=-1",
		"expected_revision=01",
		"expected_revision=1.0",
		"expected_revision=9223372036854775808",
		"expected_revision=1&expected_revision=2",
		"expected_revision=1&force=true",
		"revision=1",
		"expected_revision=%31",
		"%65xpected_revision=1",
		"expected_revision=1&",
	}

	for _, query := range tests {
		t.Run(query, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodDelete,
				connectorsPath+"/"+
					testConnectorResponseID+
					"?"+query,
				nil,
			)

			revision, err :=
				decodeConnectorDeleteRequest(
					request,
				)

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) || revision != 0 {
				t.Fatal("invalid deletion query accepted")
			}
		})
	}
}

func TestConnectorRequestRejectsDeletionBody(
	t *testing.T,
) {
	for _, contentLength := range []int64{
		2,
		-1,
		0,
	} {
		request := httptest.NewRequest(
			http.MethodDelete,
			connectorsPath+"/"+
				testConnectorResponseID+
				"?expected_revision=1",
			strings.NewReader("{}"),
		)

		request.ContentLength = contentLength

		revision, err :=
			decodeConnectorDeleteRequest(request)

		if !errors.Is(
			err,
			errInvalidConnectorRequest,
		) || revision != 0 {
			t.Fatal("unexpected deletion body accepted")
		}
	}

	request := httptest.NewRequest(
		http.MethodDelete,
		connectorsPath+"/"+
			testConnectorResponseID+
			"?expected_revision=1",
		nil,
	)

	request.Header.Set(
		"Content-Encoding",
		"gzip",
	)

	revision, err :=
		decodeConnectorDeleteRequest(request)

	if !errors.Is(
		err,
		errUnsupportedConnectorMediaType,
	) || revision != 0 {
		t.Fatal("encoded deletion request accepted")
	}
}
func TestConnectorRequestLifecycleHTTPBoundary(
	t *testing.T,
) {
	request := newConnectorConfigHTTPRequest(
		`{"expected_revision":"42"}`,
	)

	revision, err := decodeConnectorRevisionRequest(
		httptest.NewRecorder(),
		request,
	)

	if err != nil || revision != 42 {
		t.Fatal("valid lifecycle request was rejected")
	}

	request = newConnectorConfigHTTPRequest(
		`{"expected_revision":"42"}`,
	)

	request.Header.Del("Content-Type")

	revision, err = decodeConnectorRevisionRequest(
		httptest.NewRecorder(),
		request,
	)

	if !errors.Is(
		err,
		errUnsupportedConnectorMediaType,
	) || revision != 0 {
		t.Fatal("invalid lifecycle media type accepted")
	}

	request = newConnectorConfigHTTPRequest(
		`{"expected_revision":"42"}`,
	)

	request.URL.RawQuery = "force=true"

	revision, err = decodeConnectorRevisionRequest(
		httptest.NewRecorder(),
		request,
	)

	if !errors.Is(
		err,
		errInvalidConnectorRequest,
	) || revision != 0 {
		t.Fatal("unexpected lifecycle query accepted")
	}
}

const (
	testConnectorRequestTokenID = "rackos@pve!monitoring"

	testConnectorRequestTokenSecret = "9f36b1c2-7a84-4d59-b321-8e6c02f147ad"
)

func testConnectorCredentialRequestJSON() string {
	return strings.TrimSuffix(
		testConnectorUpdateRequestJSON(`"3"`),
		"}",
	) + `,

		"token_id":"` +
		testConnectorRequestTokenID + `",

		"token_secret":"` +
		testConnectorRequestTokenSecret + `",

		"trust_mode":"system",
		"ca_bundle":""
	}`
}

// testConnectorRequestCABundle generates an
// isolated synthetic CA for request validation.
func testConnectorRequestCABundle(
	t *testing.T,
) string {
	t.Helper()

	publicKey, privateKey, err :=
		ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(privateKey)

	now := time.Now()

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),

		Subject: pkix.Name{
			CommonName: "RackOS request test CA",
		},

		NotBefore: now.Add(-time.Hour),
		NotAfter:  now.Add(24 * time.Hour),

		BasicConstraintsValid: true,
		IsCA:                  true,

		KeyUsage: x509.KeyUsageCertSign |
			x509.KeyUsageCRLSign,
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		template,
		publicKey,
		privateKey,
	)
	if err != nil {
		t.Fatal(err)
	}

	return string(
		pem.EncodeToMemory(
			&pem.Block{
				Type:  "CERTIFICATE",
				Bytes: der,
			},
		),
	)
}

func testConnectorCustomTrustRequestJSON(
	t *testing.T,
	bundle string,
) string {
	t.Helper()

	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}

	payload := strings.Replace(
		testConnectorCredentialRequestJSON(),
		`"trust_mode":"system"`,
		`"trust_mode":"custom"`,
		1,
	)

	return strings.Replace(
		payload,
		`"ca_bundle":""`,
		`"ca_bundle":`+string(encoded),
		1,
	)
}
func TestConnectorRequestCredentials(t *testing.T) {
	request, err := parseConnectorCredentialRequest(
		[]byte(testConnectorCredentialRequestJSON()),
	)
	if err != nil {
		t.Fatal(err)
	}

	defer request.clearSensitiveData()

	if request.expectedRevision != 3 ||
		request.config.Enabled ||
		request.config.Type != connectors.TypeProxmox ||
		request.trust.Mode != connectors.TrustModeSystem ||
		len(request.trust.CABundle) != 0 {
		t.Fatal("incorrect credential request configuration")
	}

	expected, err := proxmox.NewCredential(
		testConnectorRequestTokenID,
		testConnectorRequestTokenSecret,
	)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := proxmox.EncodeCredential(
		expected,
	)
	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	if string(request.plaintext) != string(encoded) {
		t.Fatal("incorrect encoded connector credential")
	}
}
func TestConnectorRequestCredentialCustomTrust(
	t *testing.T,
) {
	bundle := testConnectorRequestCABundle(t)

	payload := testConnectorCustomTrustRequestJSON(
		t,
		bundle,
	)

	request, err := parseConnectorCredentialRequest(
		[]byte(payload),
	)
	if err != nil {
		t.Fatal(err)
	}

	defer request.clearSensitiveData()

	if string(request.trust.Mode) != "custom" ||
		string(request.trust.CABundle) != bundle ||
		len(request.plaintext) == 0 {
		t.Fatal("incorrect custom trust request")
	}
}
func TestConnectorRequestRejectsInvalidCredentials(
	t *testing.T,
) {
	valid := testConnectorCredentialRequestJSON()

	tests := []struct {
		name    string
		payload string
	}{
		{
			"missing token identity",
			strings.Replace(
				valid,
				`"token_id":"`+
					testConnectorRequestTokenID+`",`,
				"",
				1,
			),
		},
		{
			"invalid token identity",
			strings.Replace(
				valid,
				testConnectorRequestTokenID,
				"invalid-token-id",
				1,
			),
		},
		{
			"invalid token secret",
			strings.Replace(
				valid,
				testConnectorRequestTokenSecret,
				"invalid-secret",
				1,
			),
		},
		{
			"empty token secret",
			strings.Replace(
				valid,
				testConnectorRequestTokenSecret,
				"",
				1,
			),
		},
		{
			"duplicate token secret",
			strings.TrimSuffix(valid, "}") +
				`,"token_secret":"duplicate"}`,
		},
		{
			"unknown credential field",
			strings.TrimSuffix(valid, "}") +
				`,"password":"synthetic"}`,
		},
		{
			"implicit enablement",
			strings.TrimSuffix(valid, "}") +
				`,"enabled":true}`,
		},
		{
			"TLS verification bypass",
			strings.TrimSuffix(valid, "}") +
				`,"insecure_skip_verify":true}`,
		},
		{
			"null certificate bundle",
			strings.Replace(
				valid,
				`"ca_bundle":""`,
				`"ca_bundle":null`,
				1,
			),
		},
		{
			"unsupported trust mode",
			strings.Replace(
				valid,
				`"trust_mode":"system"`,
				`"trust_mode":"insecure"`,
				1,
			),
		},
		{
			"system trust with custom bundle",
			strings.Replace(
				valid,
				`"ca_bundle":""`,
				`"ca_bundle":"unexpected"`,
				1,
			),
		},
		{
			"custom trust without bundle",
			testConnectorCustomTrustRequestJSON(
				t,
				"",
			),
		},
		{
			"malformed custom certificate",
			testConnectorCustomTrustRequestJSON(
				t,
				"not a PEM certificate",
			),
		},
		{
			"oversized certificate bundle",
			testConnectorCustomTrustRequestJSON(
				t,
				strings.Repeat(
					"A",
					connectors.MaxTrustBundleBytes+1,
				),
			),
		},
		{
			"additional JSON document",
			valid + `{}`,
		},
		{
			"escaped credential field",
			strings.Replace(
				valid,
				`"token_secret"`,
				`"token_\u0073ecret"`,
				1,
			),
		},
		{
			"malformed credential Unicode",
			strings.Replace(
				valid,
				testConnectorRequestTokenSecret,
				`\ud800`,
				1,
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err :=
				parseConnectorCredentialRequest(
					[]byte(tt.payload),
				)

			defer request.clearSensitiveData()

			if !errors.Is(
				err,
				errInvalidConnectorRequest,
			) {
				t.Fatal("invalid credential request accepted")
			}

			if request.plaintext != nil ||
				request.trust.CABundle != nil {
				t.Fatal("failed request retained sensitive buffers")
			}
		})
	}
}
func TestConnectorRequestCredentialRedaction(
	t *testing.T,
) {
	request, err := parseConnectorCredentialRequest(
		[]byte(testConnectorCredentialRequestJSON()),
	)
	if err != nil {
		t.Fatal(err)
	}

	defer request.clearSensitiveData()

	formats := []string{
		"%v",
		"%+v",
		"%#v",
		"%s",
		"%q",
		"%x",
	}

	for _, format := range formats {
		formatted := fmt.Sprintf(format, request)

		if formatted !=
			"[redacted connector credential request]" {
			t.Fatal("credential request formatting was not redacted")
		}
	}

	data, err := json.Marshal(request)

	if err == nil || len(data) != 0 {
		t.Fatal("credential request permitted JSON serialization")
	}
}

func TestConnectorRequestCredentialCleanup(
	t *testing.T,
) {
	payload := testConnectorCustomTrustRequestJSON(
		t,
		testConnectorRequestCABundle(t),
	)

	request, err := parseConnectorCredentialRequest(
		[]byte(payload),
	)
	if err != nil {
		t.Fatal(err)
	}

	defer request.clearSensitiveData()

	// Retain aliases to verify that the underlying
	// mutable buffers are actually cleared.
	plaintext := request.plaintext
	bundle := request.trust.CABundle

	if len(plaintext) == 0 || len(bundle) == 0 {
		t.Fatal("credential request lost expected buffers")
	}

	request.clearSensitiveData()

	if request.plaintext != nil ||
		request.trust.CABundle != nil {
		t.Fatal("credential request retained cleared buffers")
	}

	for _, buffer := range [][]byte{
		plaintext,
		bundle,
	} {
		for _, value := range buffer {
			if value != 0 {
				t.Fatal("credential buffer was not cleared")
			}
		}
	}

	// Repeated cleanup must remain safe.
	request.clearSensitiveData()
}
func TestConnectorRequestCredentialBodyLimit(
	t *testing.T,
) {
	valid := testConnectorCredentialRequestJSON()

	for _, extra := range []int{0, 1} {
		payload := valid + strings.Repeat(
			" ",
			maxConnectorCredentialRequestBytes-
				len(valid)+extra,
		)

		httpRequest := newConnectorConfigHTTPRequest(
			payload,
		)

		request, err :=
			decodeConnectorCredentialRequest(
				httptest.NewRecorder(),
				httpRequest,
			)

		request.clearSensitiveData()

		if extra == 0 {
			if err != nil {
				t.Fatal(err)
			}

			continue
		}

		if !errors.Is(
			err,
			errConnectorRequestTooLarge,
		) {
			t.Fatal("oversized credential body accepted")
		}

		request, err =
			parseConnectorCredentialRequest(
				[]byte(payload),
			)

		request.clearSensitiveData()

		if !errors.Is(
			err,
			errConnectorRequestTooLarge,
		) {
			t.Fatal("oversized credential payload accepted")
		}
	}
}

func TestConnectorRequestIndependentBodyLimits(
	t *testing.T,
) {
	payload := testConnectorConfigRequestJSON +
		strings.Repeat(
			" ",
			maxConnectorConfigRequestBytes+1,
		)

	_, err := decodeConnectorConfigRequest(
		httptest.NewRecorder(),
		newConnectorConfigHTTPRequest(payload),
		false,
	)

	if !errors.Is(
		err,
		errConnectorRequestTooLarge,
	) {
		t.Fatal("ordinary configuration body limit increased")
	}

	credentialPayload :=
		testConnectorCredentialRequestJSON() +
			strings.Repeat(
				" ",
				maxConnectorConfigRequestBytes+1,
			)

	request, err :=
		decodeConnectorCredentialRequest(
			httptest.NewRecorder(),
			newConnectorConfigHTTPRequest(
				credentialPayload,
			),
		)

	defer request.clearSensitiveData()

	if err != nil {
		t.Fatal(err)
	}

	if len(request.plaintext) == 0 {
		t.Fatal("valid credential body lost credential material")
	}
}
func TestConnectorRequestCredentialHTTPBoundary(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*http.Request)
		want   error
	}{
		{
			name: "valid request",
		},
		{
			name: "missing content type",
			change: func(r *http.Request) {
				r.Header.Del("Content-Type")
			},
			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "compressed body",
			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Encoding",
					"gzip",
				)
			},
			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "unsupported charset",
			change: func(r *http.Request) {
				r.Header.Set(
					"Content-Type",
					"application/json; charset=utf-16",
				)
			},
			want: errUnsupportedConnectorMediaType,
		},
		{
			name: "unexpected query",
			change: func(r *http.Request) {
				r.URL.RawQuery = "force=true"
			},
			want: errInvalidConnectorRequest,
		},
		{
			name: "missing body",
			change: func(r *http.Request) {
				r.Body = nil
			},
			want: errInvalidConnectorRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpRequest := newConnectorConfigHTTPRequest(
				testConnectorCredentialRequestJSON(),
			)

			if tt.change != nil {
				tt.change(httpRequest)
			}

			request, err :=
				decodeConnectorCredentialRequest(
					httptest.NewRecorder(),
					httpRequest,
				)

			defer request.clearSensitiveData()

			if !errors.Is(err, tt.want) {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					err,
				)
			}

			if tt.want != nil &&
				request.plaintext != nil {
				t.Fatal("failed HTTP request retained credentials")
			}

			if tt.want == nil &&
				len(request.plaintext) == 0 {
				t.Fatal("valid HTTP request lost credentials")
			}
		})
	}
}
