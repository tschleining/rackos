package httpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

const (
	monitoringCursorVersion = 1

	maxMonitoringQueryLength  = 2048
	maxMonitoringCursorLength = 512
)

// monitoringCursorPayload defines the versioned
// continuation position for monitoring history.
//
// Cursors are bound to a monitoring check identity.
// They are not authentication credentials.
type monitoringCursorPayload struct {
	Version        int    `json:"version"`
	CheckID        string `json:"check_id"`
	BeforeSequence string `json:"before_sequence"`
}

// parseMonitoringPositiveInt64 accepts canonical
// positive signed 64-bit decimal integers.
//
// Leading zeros, signs, whitespace, fractional values,
// exponent notation, and overflow are rejected.
func parseMonitoringPositiveInt64(
	value string,
) (int64, bool) {
	if len(value) == 0 || len(value) > 19 {
		return 0, false
	}

	parsed, err := strconv.ParseInt(
		value,
		10,
		64,
	)

	if err != nil ||
		parsed < 1 ||
		strconv.FormatInt(parsed, 10) != value {
		return 0, false
	}

	return parsed, true
}

// parseMonitoringHistoryQuery converts validated
// HTTP query parameters into a repository history query.
func parseMonitoringHistoryQuery(
	checkID string,
	rawQuery string,
) (monitoring.HistoryQuery, error) {
	if !monitoring.ValidCheckID(checkID) {
		return monitoring.HistoryQuery{},
			monitoring.ErrInvalidCheckID
	}

	if len(rawQuery) > maxMonitoringQueryLength {
		return monitoring.HistoryQuery{},
			monitoring.ErrInvalidHistoryQuery
	}

	// ParseQuery ignores empty parameter segments.
	// Reject them explicitly rather than silently
	// accepting malformed separators.
	if rawQuery != "" {
		for _, segment := range strings.Split(
			rawQuery,
			"&",
		) {
			if segment == "" {
				return monitoring.HistoryQuery{},
					monitoring.ErrInvalidHistoryQuery
			}
		}
	}

	values, err := url.ParseQuery(rawQuery)

	if err != nil {
		return monitoring.HistoryQuery{},
			monitoring.ErrInvalidHistoryQuery
	}

	query := monitoring.HistoryQuery{
		Limit: monitoring.DefaultHistoryLimit,
	}

	for key, entries := range values {
		if len(entries) != 1 ||
			entries[0] == "" {
			return monitoring.HistoryQuery{},
				monitoring.ErrInvalidHistoryQuery
		}

		value := entries[0]

		switch key {
		case "limit":
			limit, valid :=
				parseMonitoringPositiveInt64(
					value,
				)

			if !valid ||
				limit > int64(monitoring.MaxHistoryLimit) {
				return monitoring.HistoryQuery{},
					monitoring.ErrInvalidHistoryQuery
			}

			query.Limit = int(limit)

		case "cursor":
			sequence, err :=
				decodeMonitoringCursor(
					checkID,
					value,
				)

			if err != nil {
				return monitoring.HistoryQuery{},
					err
			}

			query.BeforeSequence = sequence

		default:
			return monitoring.HistoryQuery{},
				monitoring.ErrInvalidHistoryQuery
		}
	}

	return query, nil
}

// encodeMonitoringCursor serializes an exclusive
// publication sequence boundary.
//
// The cursor representation preserves the full
// signed 64-bit publication sequence range.
func encodeMonitoringCursor(
	checkID string,
	beforeSequence int64,
) (string, error) {
	if !monitoring.ValidCheckID(checkID) {
		return "", monitoring.ErrInvalidCheckID
	}

	if beforeSequence < 1 {
		return "", monitoring.ErrInvalidHistoryQuery
	}

	payload := monitoringCursorPayload{
		Version: monitoringCursorVersion,
		CheckID: checkID,

		BeforeSequence: strconv.FormatInt(
			beforeSequence,
			10,
		),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", monitoring.ErrInvalidHistoryQuery
	}

	encoded := base64.RawURLEncoding.
		EncodeToString(data)

	if len(encoded) > maxMonitoringCursorLength {
		return "", monitoring.ErrInvalidHistoryQuery
	}

	return encoded, nil
}

// decodeMonitoringCursor validates the canonical
// cursor encoding, version, resource identity,
// and exclusive sequence boundary.
func decodeMonitoringCursor(
	checkID string,
	encoded string,
) (int64, error) {
	if !monitoring.ValidCheckID(checkID) {
		return 0, monitoring.ErrInvalidCheckID
	}

	if len(encoded) == 0 ||
		len(encoded) > maxMonitoringCursorLength {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	data, err := base64.RawURLEncoding.
		Strict().DecodeString(encoded)

	if err != nil {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	// Reject alternate Base64 representations,
	// including padding and embedded newlines.
	if base64.RawURLEncoding.EncodeToString(data) !=
		encoded {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	var payload monitoringCursorPayload

	if err := json.Unmarshal(
		data,
		&payload,
	); err != nil {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	// Require the exact canonical representation.
	//
	// This rejects unknown fields, duplicate fields,
	// missing fields, alternate field spellings,
	// and noncanonical JSON representations.
	canonical, err := json.Marshal(payload)

	if err != nil ||
		!bytes.Equal(canonical, data) {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	if payload.Version != monitoringCursorVersion ||
		payload.CheckID != checkID {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	sequence, valid :=
		parseMonitoringPositiveInt64(
			payload.BeforeSequence,
		)

	if !valid {
		return 0, monitoring.ErrInvalidHistoryQuery
	}

	return sequence, nil
}
