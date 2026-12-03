package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const maxMonitoringRequestBytes = 16 * 1024

var (
	errInvalidMonitoringRequest = errors.New(
		"invalid monitoring request",
	)

	errMonitoringRequestTooLarge = errors.New(
		"monitoring request too large",
	)

	errUnsupportedMonitoringMediaType = errors.New(
		"unsupported monitoring media type",
	)
)

type monitoringConfigRequest struct {
	config           monitoring.CheckConfig
	expectedRevision int64
}

// readMonitoringMutationBody enforces the HTTP
// request boundary before JSON interpretation.
//
// Mutation requests do not support query parameters,
// compressed bodies or alternate character encodings.
func readMonitoringMutationBody(
	w http.ResponseWriter,
	r *http.Request,
) ([]byte, error) {
	return readBoundedMutationBody(
		w,
		r,
		maxMonitoringRequestBytes,
	)
}

// readBoundedMutationBody applies the shared JSON
// HTTP request boundary with a caller-supplied limit.
func readBoundedMutationBody(
	w http.ResponseWriter,
	r *http.Request,
	maxBytes int,
) ([]byte, error) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return nil, errInvalidMonitoringRequest
	}

	contentTypes := r.Header.Values("Content-Type")

	if len(contentTypes) != 1 {
		return nil, errUnsupportedMonitoringMediaType
	}

	contentType := contentTypes[0]

	mediaType, params, err := mime.ParseMediaType(
		contentType,
	)

	if err != nil || mediaType != "application/json" {
		return nil, errUnsupportedMonitoringMediaType
	}

	// Only one optional charset parameter is allowed.
	// Reject duplicate parameters and RFC 2231 extended
	// parameter representations.
	parts := strings.Split(contentType, ";")

	if len(parts) > 2 {
		return nil, errUnsupportedMonitoringMediaType
	}

	if len(parts) == 2 {
		name, _, found := strings.Cut(parts[1], "=")

		if !found ||
			!strings.EqualFold(
				strings.TrimSpace(name),
				"charset",
			) ||
			len(params) != 1 ||
			!strings.EqualFold(params["charset"], "utf-8") {
			return nil, errUnsupportedMonitoringMediaType
		}
	} else if len(params) != 0 {
		return nil, errUnsupportedMonitoringMediaType
	}

	if len(r.Header.Values("Content-Encoding")) != 0 {
		return nil, errUnsupportedMonitoringMediaType
	}

	if r.Body == nil {
		return nil, errInvalidMonitoringRequest
	}

	body := http.MaxBytesReader(
		w,
		r.Body,
		int64(maxBytes),
	)
	defer body.Close()

	payload, err := io.ReadAll(body)

	if err != nil {
		clear(payload)

		var sizeErr *http.MaxBytesError

		if errors.As(err, &sizeErr) {
			return nil, errMonitoringRequestTooLarge
		}

		return nil, errInvalidMonitoringRequest
	}

	if !utf8.Valid(payload) {
		clear(payload)

		return nil, errInvalidMonitoringRequest
	}

	return payload, nil
}

// parseMonitoringMutationObject accepts exactly one
// JSON object containing the supplied required fields.
//
// Field names must use their canonical literal JSON
// representation. Escaped aliases, unknown fields,
// duplicate fields and null values are rejected.
func parseMonitoringMutationObject(
	payload []byte,
	required []string,
) (map[string]json.RawMessage, error) {
	return parseBoundedMutationObject(
		payload,
		required,
		maxMonitoringRequestBytes,
	)
}

// clearMutationObjectFields clears mutable JSON
// field buffers owned by the caller.
func clearMutationObjectFields(
	fields map[string]json.RawMessage,
) {
	for name, raw := range fields {
		clear(raw)
		delete(fields, name)
	}
}

// parseBoundedMutationObject accepts exactly one
// JSON object with a complete canonical field set.
//
// Mutable field buffers are cleared on failure.
// Ownership transfers to the caller on success.
func parseBoundedMutationObject(
	payload []byte,
	required []string,
	maxBytes int,
) (map[string]json.RawMessage, error) {
	if len(payload) > maxBytes {
		return nil, errMonitoringRequestTooLarge
	}

	if !utf8.Valid(payload) {
		return nil, errInvalidMonitoringRequest
	}

	allowed := make(
		map[string]struct{},
		len(required),
	)

	for _, name := range required {
		allowed[name] = struct{}{}
	}

	decoder := json.NewDecoder(
		bytes.NewReader(payload),
	)

	start, err := decoder.Token()

	if err != nil || start != json.Delim('{') {
		return nil, errInvalidMonitoringRequest
	}

	fields := make(
		map[string]json.RawMessage,
		len(required),
	)

	success := false

	defer func() {
		if !success {
			clearMutationObjectFields(fields)
		}
	}()

	for decoder.More() {
		keyStart := decoder.InputOffset()

		token, err := decoder.Token()
		if err != nil {
			return nil, errInvalidMonitoringRequest
		}

		name, ok := token.(string)
		if !ok {
			return nil, errInvalidMonitoringRequest
		}

		if _, exists := allowed[name]; !exists {
			return nil, errInvalidMonitoringRequest
		}

		if _, exists := fields[name]; exists {
			return nil, errInvalidMonitoringRequest
		}

		keyEnd := decoder.InputOffset()

		rawKey := bytes.TrimSpace(
			payload[keyStart:keyEnd],
		)

		rawKey = bytes.TrimSpace(
			bytes.TrimPrefix(rawKey, []byte(",")),
		)

		canonicalKey := `"` + name + `"`

		if string(rawKey) != canonicalKey {
			return nil, errInvalidMonitoringRequest
		}

		var raw json.RawMessage

		if err := decoder.Decode(&raw); err != nil {
			clear(raw)

			return nil, errInvalidMonitoringRequest
		}

		if bytes.Equal(
			bytes.TrimSpace(raw),
			[]byte("null"),
		) {
			clear(raw)

			return nil, errInvalidMonitoringRequest
		}

		fields[name] = raw
	}

	end, err := decoder.Token()

	if err != nil || end != json.Delim('}') {
		return nil, errInvalidMonitoringRequest
	}

	if _, err := decoder.Token(); err != io.EOF {
		return nil, errInvalidMonitoringRequest
	}

	if len(fields) != len(required) {
		return nil, errInvalidMonitoringRequest
	}

	success = true

	return fields, nil
}

// decodeMonitoringString accepts only JSON strings.
//
// Reuse the existing authentication request Unicode
// validation to reject unpaired surrogate escapes.
func decodeMonitoringString(
	raw json.RawMessage,
) (string, error) {
	if len(raw) < 2 ||
		raw[0] != '"' ||
		raw[len(raw)-1] != '"' ||
		!utf8.Valid(raw) ||
		!validLoginStringUnicode(raw) {
		return "", errInvalidMonitoringRequest
	}

	var value string

	if err := json.Unmarshal(raw, &value); err != nil {
		return "", errInvalidMonitoringRequest
	}

	return value, nil
}

// decodeMonitoringInteger accepts canonical positive
// JSON integers without converting through float64.
func decodeMonitoringInteger(
	raw json.RawMessage,
	maximum int64,
) (int64, error) {
	value, valid := parseMonitoringPositiveInt64(
		string(raw),
	)

	if !valid || value > maximum {
		return 0, errInvalidMonitoringRequest
	}

	return value, nil
}

// parseMonitoringConfigRequest interprets a complete
// creation or configuration replacement request.
//
// Only replacement requests accept expected_revision.
func parseMonitoringConfigRequest(
	payload []byte,
	update bool,
) (monitoringConfigRequest, error) {
	required := []string{
		"name",
		"type",
		"address",
		"port",
		"path",
		"server_name",
		"interval_seconds",
		"timeout_seconds",
	}

	if update {
		required = append(
			required,
			"expected_revision",
		)
	}

	fields, err := parseMonitoringMutationObject(
		payload,
		required,
	)
	if err != nil {
		return monitoringConfigRequest{}, err
	}

	values := make(map[string]string, 5)

	for _, name := range []string{
		"name",
		"type",
		"address",
		"path",
		"server_name",
	} {
		value, err := decodeMonitoringString(
			fields[name],
		)
		if err != nil {
			return monitoringConfigRequest{}, err
		}

		values[name] = value
	}

	address, err := monitoring.ParseTargetAddress(
		values["address"],
	)
	if err != nil {
		return monitoringConfigRequest{},
			errInvalidMonitoringRequest
	}

	port, err := decodeMonitoringInteger(
		fields["port"],
		65535,
	)
	if err != nil {
		return monitoringConfigRequest{}, err
	}

	interval, err := decodeMonitoringInteger(
		fields["interval_seconds"],
		int64(monitoring.MaxInterval/time.Second),
	)
	if err != nil {
		return monitoringConfigRequest{}, err
	}

	timeout, err := decodeMonitoringInteger(
		fields["timeout_seconds"],
		int64(monitoring.MaxTimeout/time.Second),
	)
	if err != nil {
		return monitoringConfigRequest{}, err
	}

	cfg := monitoring.CheckConfig{
		Name:       values["name"],
		Type:       monitoring.CheckType(values["type"]),
		Address:    address,
		Port:       uint16(port),
		Path:       values["path"],
		ServerName: values["server_name"],

		Interval: time.Duration(interval) * time.Second,
		Timeout:  time.Duration(timeout) * time.Second,

		Enabled: false,
	}

	if err := cfg.Validate(); err != nil {
		return monitoringConfigRequest{},
			errInvalidMonitoringRequest
	}

	result := monitoringConfigRequest{
		config: cfg,
	}

	if update {
		revision, err := decodeMonitoringString(
			fields["expected_revision"],
		)
		if err != nil {
			return monitoringConfigRequest{}, err
		}

		value, valid := parseMonitoringPositiveInt64(
			revision,
		)

		if !valid {
			return monitoringConfigRequest{},
				errInvalidMonitoringRequest
		}

		result.expectedRevision = value
	}

	return result, nil
}

// decodeMonitoringConfigRequest combines HTTP request
// validation and complete configuration parsing.
func decodeMonitoringConfigRequest(
	w http.ResponseWriter,
	r *http.Request,
	update bool,
) (monitoringConfigRequest, error) {
	payload, err := readMonitoringMutationBody(
		w,
		r,
	)
	if err != nil {
		return monitoringConfigRequest{}, err
	}

	return parseMonitoringConfigRequest(
		payload,
		update,
	)
}
