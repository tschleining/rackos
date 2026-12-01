package httpserver

import (
	"errors"
	"strconv"
	"time"

	"github.com/tschleining/rackos/internal/appliance/monitoring"
)

var errInvalidMonitoringResponse = errors.New(
	"invalid monitoring response",
)

// monitoringResultResponse represents a persisted
// monitoring execution result.
//
// Revisions and publication sequences use decimal
// strings to preserve signed 64-bit integer precision
// in JavaScript clients.
type monitoringResultResponse struct {
	ID       string `json:"id"`
	CheckID  string `json:"check_id"`
	Revision string `json:"revision"`
	Sequence string `json:"sequence"`

	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`

	DurationMillis int64 `json:"duration_millis"`

	Classification string `json:"classification"`
	HTTPStatus     *int   `json:"http_status"`
}

// monitoringStatusResponse represents the current
// monitoring configuration and authoritative effective
// health state.
//
// Optional results remain explicit JSON null values.
// Configuration fields remain present even when empty
// or disabled.
type monitoringStatusResponse struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`

	Name       string `json:"name"`
	Type       string `json:"type"`
	Address    string `json:"address"`
	Port       uint16 `json:"port"`
	Path       string `json:"path"`
	ServerName string `json:"server_name"`

	IntervalSeconds int64 `json:"interval_seconds"`
	TimeoutSeconds  int64 `json:"timeout_seconds"`

	Enabled bool `json:"enabled"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	State string `json:"state"`

	LatestResult *monitoringResultResponse `json:"latest_result"`
}

// monitoringListResponse contains the complete bounded
// monitoring configuration and status collection.
type monitoringListResponse struct {
	Checks []monitoringStatusResponse `json:"checks"`
	Total  int                        `json:"total"`
}

// validMonitoringResponseTime verifies that a
// configuration timestamp can be represented using
// the public monitoring timestamp contract.
func validMonitoringResponseTime(
	value time.Time,
) bool {
	utc := value.UTC()

	return utc.Year() >= 1970 &&
		utc.Year() <= 9999 &&
		utc.UnixMilli() > 0 &&
		utc.Equal(
			utc.Truncate(time.Millisecond),
		)
}

// toMonitoringResultResponse converts a validated
// execution result into its public representation.
//
// Execution duration is taken from the persisted
// monotonic measurement rather than recalculated
// from wall-clock timestamps.
func toMonitoringResultResponse(
	result monitoring.Result,
) (monitoringResultResponse, error) {
	if result.Sequence < 1 ||
		result.Validate() != nil {
		return monitoringResultResponse{},
			errInvalidMonitoringResponse
	}

	response := monitoringResultResponse{
		ID:      result.ID,
		CheckID: result.CheckID,

		Revision: strconv.FormatInt(
			result.Revision,
			10,
		),

		Sequence: strconv.FormatInt(
			result.Sequence,
			10,
		),

		StartedAt:   result.StartedAt.UTC(),
		CompletedAt: result.CompletedAt.UTC(),

		DurationMillis: result.Duration.Milliseconds(),

		Classification: string(
			result.Classification,
		),
	}

	// A zero internal HTTP status represents an
	// unavailable response status, not HTTP status 0.
	if result.HTTPStatus != 0 {
		httpStatus := result.HTTPStatus

		response.HTTPStatus = &httpStatus
	}

	return response, nil
}

// toMonitoringStatusResponse converts a repository
// status snapshot into its public representation.
//
// Effective health is supplied by the repository.
// Serialization must not independently evaluate
// freshness using a different wall-clock timestamp.
func toMonitoringStatusResponse(
	status monitoring.CheckStatus,
) (monitoringStatusResponse, error) {
	check := status.Check
	cfg := check.Config

	if !monitoring.ValidCheckID(check.ID) ||
		check.Revision < 1 ||
		cfg.Validate() != nil ||
		!validMonitoringResponseTime(check.CreatedAt) ||
		!validMonitoringResponseTime(check.UpdatedAt) ||
		check.UpdatedAt.Before(check.CreatedAt) {
		return monitoringStatusResponse{},
			errInvalidMonitoringResponse
	}

	switch status.State {
	case monitoring.StateUnknown,
		monitoring.StateHealthy,
		monitoring.StateUnhealthy,
		monitoring.StateDisabled:

	default:
		return monitoringStatusResponse{},
			errInvalidMonitoringResponse
	}

	// Administrative enablement and effective health
	// must agree on whether the check is disabled.
	if cfg.Enabled ==
		(status.State == monitoring.StateDisabled) {
		return monitoringStatusResponse{},
			errInvalidMonitoringResponse
	}

	if status.LatestResult == nil &&
		(status.State == monitoring.StateHealthy ||
			status.State == monitoring.StateUnhealthy) {
		return monitoringStatusResponse{},
			errInvalidMonitoringResponse
	}

	response := monitoringStatusResponse{
		ID: check.ID,

		Revision: strconv.FormatInt(
			check.Revision,
			10,
		),

		Name:       cfg.Name,
		Type:       string(cfg.Type),
		Address:    cfg.Address.String(),
		Port:       cfg.Port,
		Path:       cfg.Path,
		ServerName: cfg.ServerName,

		IntervalSeconds: int64(
			cfg.Interval / time.Second,
		),

		TimeoutSeconds: int64(
			cfg.Timeout / time.Second,
		),

		Enabled: cfg.Enabled,

		CreatedAt: check.CreatedAt.UTC(),
		UpdatedAt: check.UpdatedAt.UTC(),

		State: string(status.State),
	}

	if status.LatestResult != nil {
		result := *status.LatestResult

		// The latest result must belong to the
		// current configuration snapshot.
		if result.CheckID != check.ID ||
			result.Revision != check.Revision ||
			result.StartedAt.Before(check.UpdatedAt) {
			return monitoringStatusResponse{},
				errInvalidMonitoringResponse
		}

		latest, err := toMonitoringResultResponse(
			result,
		)

		if err != nil {
			return monitoringStatusResponse{}, err
		}

		response.LatestResult = &latest
	}

	return response, nil
}

// toMonitoringListResponse converts a consistent
// repository snapshot into the public list response.
//
// Repository ordering is preserved. Empty collections
// are represented as JSON arrays.
//
// Invalid records prevent returning a partial response.
func toMonitoringListResponse(
	statuses []monitoring.CheckStatus,
) (monitoringListResponse, error) {
	if len(statuses) > monitoring.MaxChecks {
		return monitoringListResponse{},
			errInvalidMonitoringResponse
	}

	response := monitoringListResponse{
		Checks: make(
			[]monitoringStatusResponse,
			0,
			len(statuses),
		),

		Total: len(statuses),
	}

	seen := make(
		map[string]struct{},
		len(statuses),
	)

	for _, status := range statuses {
		if _, exists := seen[status.Check.ID]; exists {
			return monitoringListResponse{},
				errInvalidMonitoringResponse
		}

		record, err := toMonitoringStatusResponse(
			status,
		)

		if err != nil {
			return monitoringListResponse{}, err
		}

		seen[status.Check.ID] = struct{}{}

		response.Checks = append(
			response.Checks,
			record,
		)
	}

	return response, nil
}

// monitoringHistoryResponse represents a bounded
// page of persisted monitoring execution results.
//
// A null continuation cursor indicates that no
// additional retained results exist.
type monitoringHistoryResponse struct {
	Results    []monitoringResultResponse `json:"results"`
	NextCursor *string                    `json:"next_cursor"`
}

// toMonitoringHistoryResponse converts a repository
// history page into its public HTTP representation.
//
// Results may belong to earlier configuration
// revisions, but must belong to the requested check.
//
// Repository ordering and continuation boundaries
// are validated before constructing the response.
func toMonitoringHistoryResponse(
	checkID string,
	query monitoring.HistoryQuery,
	page monitoring.HistoryPage,
) (monitoringHistoryResponse, error) {
	if !monitoring.ValidCheckID(checkID) {
		return monitoringHistoryResponse{},
			errInvalidMonitoringResponse
	}

	limit := query.Limit

	if limit == 0 {
		limit = monitoring.DefaultHistoryLimit
	}

	if limit < 1 ||
		limit > monitoring.MaxHistoryLimit ||
		query.BeforeSequence < 0 ||
		len(page.Results) > limit ||
		page.NextCursor < 0 {
		return monitoringHistoryResponse{},
			errInvalidMonitoringResponse
	}

	response := monitoringHistoryResponse{
		Results: make(
			[]monitoringResultResponse,
			0,
			len(page.Results),
		),
	}

	previousSequence := query.BeforeSequence

	seen := make(
		map[string]struct{},
		len(page.Results),
	)

	for _, result := range page.Results {
		if result.CheckID != checkID {
			return monitoringHistoryResponse{},
				errInvalidMonitoringResponse
		}

		// Continuation boundaries are exclusive.
		// Returned sequences must strictly decrease.
		if previousSequence != 0 &&
			result.Sequence >= previousSequence {
			return monitoringHistoryResponse{},
				errInvalidMonitoringResponse
		}

		if _, exists := seen[result.ID]; exists {
			return monitoringHistoryResponse{},
				errInvalidMonitoringResponse
		}

		record, err := toMonitoringResultResponse(
			result,
		)

		if err != nil {
			return monitoringHistoryResponse{},
				err
		}

		seen[result.ID] = struct{}{}

		response.Results = append(
			response.Results,
			record,
		)

		previousSequence = result.Sequence
	}

	if page.NextCursor != 0 {
		// A continuation requires a complete page
		// and must match its final returned sequence.
		if len(page.Results) != limit ||
			page.NextCursor != previousSequence {
			return monitoringHistoryResponse{},
				errInvalidMonitoringResponse
		}

		cursor, err := encodeMonitoringCursor(
			checkID,
			page.NextCursor,
		)

		if err != nil {
			return monitoringHistoryResponse{},
				errInvalidMonitoringResponse
		}

		response.NextCursor = &cursor
	}

	return response, nil
}
