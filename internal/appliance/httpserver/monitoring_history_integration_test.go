package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

// exerciseMonitoringHistoryIntegration extends the
// existing persistent authenticated HTTPS fixture.
//
// Synthetic results exercise repository publication
// and history retrieval without initiating outbound
// network connections.
func exerciseMonitoringHistoryIntegration(
	t *testing.T,
	ctx context.Context,
	repository *monitoring.Repository,
	enabled monitoring.Check,
	disabled monitoring.Check,
	published monitoring.Result,
	request func(string, string, bool, int) []byte,
) {
	t.Helper()

	historyPath := func(id string) string {
		return monitoringChecksPath +
			"/" + id + "/history"
	}

	readHistory := func(
		path string,
	) monitoringHistoryResponse {
		t.Helper()

		payload := request(
			http.MethodGet,
			path,
			true,
			http.StatusOK,
		)

		var response monitoringHistoryResponse

		if err := json.Unmarshal(
			payload,
			&response,
		); err != nil {
			t.Fatal(err)
		}

		if response.Results == nil {
			t.Fatal("persistent history returned null results")
		}

		return response
	}

	// Anonymous requests must not disclose history.
	request(
		http.MethodGet,
		historyPath(enabled.ID),
		false,
		http.StatusUnauthorized,
	)

	request(
		http.MethodHead,
		historyPath(enabled.ID),
		false,
		http.StatusUnauthorized,
	)

	// Read the existing persisted execution.
	initial := readHistory(
		historyPath(enabled.ID),
	)

	if len(initial.Results) != 1 ||
		initial.Results[0].ID != published.ID ||
		initial.Results[0].CheckID != enabled.ID ||
		initial.NextCursor != nil {
		t.Fatal("incorrect persisted execution history")
	}

	// Existing disabled checks without executions
	// return an empty collection rather than 404.
	empty := readHistory(
		historyPath(disabled.ID),
	)

	if len(empty.Results) != 0 ||
		empty.NextCursor != nil {
		t.Fatal("incorrect empty persistent history")
	}

	// HEAD must use the same authorization and
	// query processing without returning a body.
	payload := request(
		http.MethodHead,
		historyPath(enabled.ID),
		true,
		http.StatusOK,
	)

	if len(payload) != 0 {
		t.Fatal("history HEAD returned a response body")
	}

	request(
		http.MethodPost,
		historyPath(enabled.ID),
		true,
		http.StatusMethodNotAllowed,
	)

	request(
		http.MethodGet,
		historyPath(enabled.ID)+"?limit=0",
		true,
		http.StatusBadRequest,
	)

	request(
		http.MethodGet,
		historyPath(
			"00000000-0000-4000-8000-000000000099",
		),
		true,
		http.StatusNotFound,
	)

	// Use an independent check to exercise revisions
	// without changing the original fixture records.
	cfg := enabled.Config
	cfg.Name = "History pagination integration"

	check, err := repository.Create(
		ctx,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	publish := func(
		check monitoring.Check,
		id string,
	) monitoring.Result {
		t.Helper()

		// Each publication belongs to a distinct
		// configuration revision. Its timestamp is
		// therefore valid even when configuration
		// changes share a millisecond.
		result, err := repository.PublishResult(
			ctx,
			monitoring.ExecutionResult{
				ID:       id,
				CheckID:  check.ID,
				Revision: check.Revision,

				StartedAt:   check.UpdatedAt,
				CompletedAt: check.UpdatedAt,
				Duration:    0,

				Classification: monitoring.ResultSuccess,
				HTTPStatus:     200,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		return result
	}

	update := func(
		check monitoring.Check,
		name string,
	) monitoring.Check {
		t.Helper()

		cfg := check.Config
		cfg.Name = name

		updated, err := repository.Update(
			ctx,
			check.ID,
			check.Revision,
			cfg,
		)

		if err != nil {
			t.Fatal(err)
		}

		return updated
	}

	first := publish(
		check,
		"00000000-0000-4000-8000-000000000201",
	)

	check = update(
		check,
		"History pagination revision two",
	)

	second := publish(
		check,
		"00000000-0000-4000-8000-000000000202",
	)

	path := historyPath(check.ID)

	// The newest result appears first.
	page := readHistory(
		path + "?limit=1",
	)

	if len(page.Results) != 1 ||
		page.Results[0].ID != second.ID ||
		page.Results[0].Revision != "2" ||
		page.NextCursor == nil {
		t.Fatal("incorrect first persistent history page")
	}

	cursor := *page.NextCursor

	boundary, err := decodeMonitoringCursor(
		check.ID,
		cursor,
	)
	if err != nil {
		t.Fatal(err)
	}

	if boundary != second.Sequence {
		t.Fatal("incorrect persistent continuation sequence")
	}

	// Publish a newer result between page requests.
	// The continuation must not shift or repeat
	// an already retrieved execution.
	check = update(
		check,
		"History pagination revision three",
	)

	third := publish(
		check,
		"00000000-0000-4000-8000-000000000203",
	)

	older := readHistory(
		path + "?limit=10&cursor=" + cursor,
	)

	if len(older.Results) != 1 ||
		older.Results[0].ID != first.ID ||
		older.Results[0].Revision != "1" ||
		older.NextCursor != nil {
		t.Fatal("continuation changed after new publication")
	}

	// Cursors cannot cross monitoring identities.
	request(
		http.MethodGet,
		historyPath(enabled.ID)+"?cursor="+cursor,
		true,
		http.StatusBadRequest,
	)

	// A fresh query observes every retained revision.
	all := readHistory(path)

	expected := []monitoring.Result{
		third,
		second,
		first,
	}

	if len(all.Results) != len(expected) ||
		all.NextCursor != nil {
		t.Fatal("incorrect complete persistent history")
	}

	for i, result := range expected {
		actual := all.Results[i]

		if actual.ID != result.ID ||
			actual.CheckID != check.ID ||
			actual.Sequence != strconv.FormatInt(
				result.Sequence,
				10,
			) ||
			actual.Revision != strconv.FormatInt(
				result.Revision,
				10,
			) {
			t.Fatal("incorrect persistent result representation")
		}
	}

	// Simulate trusted internal deletion.
	// Administrative HTTP deletion is not exposed yet.
	if err := repository.Delete(
		ctx,
		check.ID,
		check.Revision,
	); err != nil {
		t.Fatal(err)
	}

	request(
		http.MethodGet,
		path,
		true,
		http.StatusNotFound,
	)

	request(
		http.MethodGet,
		path+"?cursor="+cursor,
		true,
		http.StatusNotFound,
	)
}
