package httpserver

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// parseMonitoringRevisionRequest accepts an exact
// JSON object containing one expected revision.
func parseMonitoringRevisionRequest(
	payload []byte,
) (int64, error) {
	fields, err := parseMonitoringMutationObject(
		payload,
		[]string{"expected_revision"},
	)
	if err != nil {
		return 0, err
	}

	value, err := decodeMonitoringString(
		fields["expected_revision"],
	)
	if err != nil {
		return 0, err
	}

	revision, valid := parseMonitoringPositiveInt64(
		value,
	)

	if !valid {
		return 0, errInvalidMonitoringRequest
	}

	return revision, nil
}

// decodeMonitoringRevisionRequest applies the
// existing bounded JSON request validation.
func decodeMonitoringRevisionRequest(
	w http.ResponseWriter,
	r *http.Request,
) (int64, error) {
	payload, err := readMonitoringMutationBody(
		w,
		r,
	)
	if err != nil {
		return 0, err
	}

	return parseMonitoringRevisionRequest(payload)
}

// parseMonitoringDeleteQuery accepts exactly one
// canonical positive expected revision.
func parseMonitoringDeleteQuery(
	rawQuery string,
) (int64, error) {
	if rawQuery == "" ||
		len(rawQuery) > maxMonitoringQueryLength ||
		strings.Contains(rawQuery, "&") {
		return 0, errInvalidMonitoringRequest
	}

	values, err := url.ParseQuery(rawQuery)

	if err != nil || len(values) != 1 {
		return 0, errInvalidMonitoringRequest
	}

	entries := values["expected_revision"]

	if len(entries) != 1 {
		return 0, errInvalidMonitoringRequest
	}

	revision, valid := parseMonitoringPositiveInt64(
		entries[0],
	)

	if !valid {
		return 0, errInvalidMonitoringRequest
	}

	return revision, nil
}

// decodeMonitoringDeleteRequest requires a valid
// revision query and an empty request body.
//
// Unknown body lengths are checked without reading
// an unbounded amount of request data.
func decodeMonitoringDeleteRequest(
	r *http.Request,
) (int64, error) {
	revision, err := parseMonitoringDeleteQuery(
		r.URL.RawQuery,
	)
	if err != nil {
		return 0, err
	}

	if len(r.Header.Values("Content-Encoding")) != 0 {
		return 0, errUnsupportedMonitoringMediaType
	}

	if r.ContentLength > 0 {
		return 0, errInvalidMonitoringRequest
	}

	if r.Body == nil || r.Body == http.NoBody {
		return revision, nil
	}

	// Detect unexpected bodies, including requests
	// using chunked transfer encoding.
	var probe [1]byte

	n, err := io.ReadFull(
		r.Body,
		probe[:],
	)

	if n != 0 || !errors.Is(err, io.EOF) {
		return 0, errInvalidMonitoringRequest
	}

	return revision, nil
}
