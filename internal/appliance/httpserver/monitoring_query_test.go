package httpserver

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

func TestMonitoringHistoryQuery(t *testing.T) {
	cursor, err := encodeMonitoringCursor(
		testMonitoringResponseCheckID,
		42,
	)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		raw    string
		limit  int
		before int64
	}{
		{
			name:  "defaults",
			limit: monitoring.DefaultHistoryLimit,
		},
		{
			name:  "minimum limit",
			raw:   "limit=1",
			limit: 1,
		},
		{
			name:  "maximum limit",
			raw:   "limit=100",
			limit: monitoring.MaxHistoryLimit,
		},
		{
			name:   "cursor with default limit",
			raw:    "cursor=" + cursor,
			limit:  monitoring.DefaultHistoryLimit,
			before: 42,
		},
		{
			name:   "cursor with changed limit",
			raw:    "limit=10&cursor=" + cursor,
			limit:  10,
			before: 42,
		},
		{
			name:   "alternate parameter ordering",
			raw:    "cursor=" + cursor + "&limit=5",
			limit:  5,
			before: 42,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query, err :=
				parseMonitoringHistoryQuery(
					testMonitoringResponseCheckID,
					tt.raw,
				)

			if err != nil {
				t.Fatal(err)
			}

			if query.Limit != tt.limit ||
				query.BeforeSequence != tt.before {
				t.Fatalf(
					"unexpected history query: %+v",
					query,
				)
			}
		})
	}
}

func TestMonitoringHistoryRejectsInvalidQueries(
	t *testing.T,
) {
	cursor, err := encodeMonitoringCursor(
		testMonitoringResponseCheckID,
		42,
	)
	if err != nil {
		t.Fatal(err)
	}

	otherCursor, err := encodeMonitoringCursor(
		testMonitoringResponseOtherID,
		42,
	)
	if err != nil {
		t.Fatal(err)
	}

	tests := []string{
		"limit",
		"limit=",
		"limit=0",
		"limit=-1",
		"limit=101",
		"limit=01",
		"limit=1.0",
		"limit=1e1",
		"limit=%2B1",
		"limit=+1",
		"limit=1%20",
		"limit=9223372036854775808",
		"limit=999999999999999999999999",
		"limit=1&limit=2",
		"limit=1&%6cimit=2",
		"limit=%ZZ",
		"limit=1;cursor=invalid",
		"limit=1&",
		"&limit=1",
		"limit=1&&cursor=" + cursor,
		"&",
		"from=2026-01-01T00:00:00Z",
		"to=2026-01-01T00:00:00Z",
		"state=healthy",
		"offset=10",
		"LIMIT=1",
		"cursor",
		"cursor=",
		"cursor=invalid",
		"cursor=" + cursor + "&cursor=" + cursor,
		"cursor=" + otherCursor,
		"cursor=" + strings.Repeat(
			"a",
			maxMonitoringCursorLength+1,
		),
		strings.Repeat(
			"a",
			maxMonitoringQueryLength+1,
		),
	}

	for _, raw := range tests {
		t.Run(raw, func(t *testing.T) {
			query, err :=
				parseMonitoringHistoryQuery(
					testMonitoringResponseCheckID,
					raw,
				)

			if !errors.Is(
				err,
				monitoring.ErrInvalidHistoryQuery,
			) {
				t.Fatalf(
					"expected invalid history query, got %v",
					err,
				)
			}

			if query != (monitoring.HistoryQuery{}) {
				t.Fatal("invalid query returned partial options")
			}
		})
	}

	_, err = parseMonitoringHistoryQuery(
		"invalid",
		"",
	)

	if !errors.Is(
		err,
		monitoring.ErrInvalidCheckID,
	) {
		t.Fatal("invalid check identity was accepted")
	}
}

func TestMonitoringCursorRoundTrip(t *testing.T) {
	for _, sequence := range []int64{
		1,
		42,
		9007199254740993,
		math.MaxInt64,
	} {
		encoded, err := encodeMonitoringCursor(
			testMonitoringResponseCheckID,
			sequence,
		)

		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(encoded, "=") ||
			len(encoded) > maxMonitoringCursorLength {
			t.Fatal("incorrect cursor encoding")
		}

		decoded, err := decodeMonitoringCursor(
			testMonitoringResponseCheckID,
			encoded,
		)

		if err != nil {
			t.Fatal(err)
		}

		if decoded != sequence {
			t.Fatal("cursor lost publication sequence precision")
		}

		reencoded, err := encodeMonitoringCursor(
			testMonitoringResponseCheckID,
			decoded,
		)
		if err != nil {
			t.Fatal(err)
		}

		if reencoded != encoded {
			t.Fatal("cursor encoding is not deterministic")
		}
	}

	encoded, err := encodeMonitoringCursor(
		testMonitoringResponseCheckID,
		math.MaxInt64,
	)
	if err != nil {
		t.Fatal(err)
	}

	data, err := base64.RawURLEncoding.
		DecodeString(encoded)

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

	requireMonitoringResponseObject(
		t,
		object,
		map[string]string{
			"version": "1",

			"check_id": `"` +
				testMonitoringResponseCheckID +
				`"`,

			"before_sequence": `"9223372036854775807"`,
		},
	)
}

func TestMonitoringCursorRejectsInvalid(
	t *testing.T,
) {
	id := testMonitoringResponseCheckID

	encoded, err := encodeMonitoringCursor(
		id,
		42,
	)
	if err != nil {
		t.Fatal(err)
	}

	prefix := `{"version":1,"check_id":"` +
		id +
		`","before_sequence":`

	rawPayloads := []string{
		`null`,
		`[]`,
		`{}`,
		`{"version":2,"check_id":"` +
			id +
			`","before_sequence":"42"}`,

		`{"version":1,"check_id":"` +
			testMonitoringResponseOtherID +
			`","before_sequence":"42"}`,

		`{"version":1,"before_sequence":"42"}`,
		`{"version":1,"check_id":"` + id + `"}`,

		prefix + `"0"}`,
		prefix + `"-1"}`,
		prefix + `"01"}`,
		prefix + `"+1"}`,
		prefix + `"1.0"}`,
		prefix + `"1e1"}`,
		prefix + `" 1"}`,
		prefix + `"9223372036854775808"}`,
		prefix + `42}`,
		prefix + `null}`,

		prefix + `"42","unexpected":true}`,
		prefix + `"42","before_sequence":"42"}`,

		prefix + `"42"}{}`,
		prefix + `"42"} `,

		`{"check_id":"` + id +
			`","version":1,"before_sequence":"42"}`,

		`{"version":1, "check_id":"` + id +
			`","before_sequence":"42"}`,
	}

	invalid := []string{
		"",
		"invalid",
		"!!!!",
		encoded + "=",
		encoded + "\n",
		strings.Repeat(
			"a",
			maxMonitoringCursorLength+1,
		),
	}

	for _, payload := range rawPayloads {
		invalid = append(
			invalid,
			base64.RawURLEncoding.EncodeToString(
				[]byte(payload),
			),
		)
	}

	for _, cursor := range invalid {
		t.Run(cursor, func(t *testing.T) {
			sequence, err :=
				decodeMonitoringCursor(
					id,
					cursor,
				)

			if !errors.Is(
				err,
				monitoring.ErrInvalidHistoryQuery,
			) {
				t.Fatalf(
					"expected invalid cursor, got %v",
					err,
				)
			}

			if sequence != 0 {
				t.Fatal("invalid cursor returned a sequence")
			}
		})
	}

	for _, sequence := range []int64{
		0,
		-1,
		math.MinInt64,
	} {
		cursor, err := encodeMonitoringCursor(
			id,
			sequence,
		)

		if !errors.Is(
			err,
			monitoring.ErrInvalidHistoryQuery,
		) || cursor != "" {
			t.Fatal("invalid sequence was encoded")
		}
	}

	_, err = encodeMonitoringCursor(
		"invalid",
		42,
	)

	if !errors.Is(
		err,
		monitoring.ErrInvalidCheckID,
	) {
		t.Fatal("invalid cursor identity was encoded")
	}

	_, err = decodeMonitoringCursor(
		"invalid",
		encoded,
	)

	if !errors.Is(
		err,
		monitoring.ErrInvalidCheckID,
	) {
		t.Fatal("invalid requested identity was accepted")
	}
}
