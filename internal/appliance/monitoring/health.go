package monitoring

import "time"

// CheckStatus combines persisted configuration with
// its latest applicable result and effective health.
type CheckStatus struct {
	Check        Check
	State        HealthState
	LatestResult *Result
}

// EffectiveHealth derives health from the current
// configuration, latest applicable result, and
// appliance wall clock.
//
// It does not perform network operations or mutate
// persisted configuration or execution history.
func EffectiveHealth(
	check Check,
	latest *Result,
	now time.Time,
) HealthState {
	if !ValidCheckID(check.ID) ||
		check.Revision < 1 ||
		check.Config.Validate() != nil ||
		!validResultTime(check.CreatedAt) ||
		!validResultTime(check.UpdatedAt) ||
		check.UpdatedAt.Before(check.CreatedAt) {
		return StateUnknown
	}

	if !check.Config.Enabled {
		return StateDisabled
	}

	if latest == nil || latest.Sequence < 1 {
		return StateUnknown
	}

	if err := latest.validateForCheck(check); err != nil {
		return StateUnknown
	}

	now = now.UTC()

	if now.Year() < 1970 ||
		now.Year() > 9999 ||
		!validTimestamp(now.UnixMilli()) {
		return StateUnknown
	}

	startedAt := latest.StartedAt.UTC()
	completedAt := latest.CompletedAt.UTC()

	if startedAt.Before(check.UpdatedAt.UTC()) ||
		completedAt.After(now) {
		return StateUnknown
	}

	freshness := 2*check.Config.Interval +
		check.Config.Timeout

	if now.Sub(completedAt) >= freshness {
		return StateUnknown
	}

	switch latest.Classification {
	case ResultSuccess:
		return StateHealthy

	case ResultConnectionRefused,
		ResultTimeout,
		ResultNetworkFailure,
		ResultHTTPStatusFailure,
		ResultTLSVerificationFailure:
		return StateUnhealthy

	case ResultPolicyDenied,
		ResultInternalFailure:
		return StateUnknown

	default:
		return StateUnknown
	}
}
