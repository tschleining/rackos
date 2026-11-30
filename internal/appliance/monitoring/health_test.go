package monitoring

import (
	"testing"
	"time"
)

func TestEffectiveHealthClassifications(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	execution := testExecutionResult(
		t, check, repositoryTestTime,
	)

	tests := []struct {
		classification ResultClassification
		status         int
		want           HealthState
	}{
		{ResultSuccess, 200, StateHealthy},
		{ResultSuccess, 204, StateHealthy},
		{ResultConnectionRefused, 0, StateUnhealthy},
		{ResultTimeout, 0, StateUnhealthy},
		{ResultNetworkFailure, 0, StateUnhealthy},
		{ResultHTTPStatusFailure, 301, StateUnhealthy},
		{ResultHTTPStatusFailure, 503, StateUnhealthy},
		{ResultTLSVerificationFailure, 0, StateUnhealthy},
		{ResultPolicyDenied, 0, StateUnknown},
		{ResultInternalFailure, 0, StateUnknown},
		{"invalid", 0, StateUnknown},
	}

	for _, tc := range tests {
		t.Run(string(tc.classification), func(t *testing.T) {
			result := Result{
				Sequence:        1,
				ExecutionResult: execution,
			}

			result.Classification = tc.classification
			result.HTTPStatus = tc.status

			got := EffectiveHealth(
				check,
				&result,
				result.CompletedAt.Add(time.Second),
			)

			if got != tc.want {
				t.Fatalf(
					"expected %s, got %s",
					tc.want, got,
				)
			}
		})
	}
}

func TestEffectiveHealthFreshnessBoundary(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	result := Result{
		Sequence: 1,
		ExecutionResult: testExecutionResult(
			t, check, repositoryTestTime,
		),
	}

	freshness := 2*check.Config.Interval +
		check.Config.Timeout

	tests := []struct {
		name string
		now  time.Time
		want HealthState
	}{
		{
			"future result",
			result.CompletedAt.Add(-time.Millisecond),
			StateUnknown,
		},
		{
			"completion",
			result.CompletedAt,
			StateHealthy,
		},
		{
			"freshness boundary minus one millisecond",
			result.CompletedAt.Add(
				freshness - time.Millisecond,
			),
			StateHealthy,
		},
		{
			"exact freshness boundary",
			result.CompletedAt.Add(freshness),
			StateUnknown,
		},
		{
			"expired freshness",
			result.CompletedAt.Add(freshness + time.Second),
			StateUnknown,
		},
		{
			"invalid clock",
			time.Time{},
			StateUnknown,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveHealth(
				check, &result, tc.now,
			)

			if got != tc.want {
				t.Fatalf(
					"expected %s, got %s",
					tc.want, got,
				)
			}
		})
	}

	// Failed results must also lose authority
	// when their freshness expires.
	result.Classification = ResultTimeout

	if got := EffectiveHealth(
		check,
		&result,
		result.CompletedAt.Add(freshness),
	); got != StateUnknown {
		t.Fatal("stale failure remained unhealthy")
	}
}

func TestEffectiveHealthDisabledAndMissingResults(
	t *testing.T,
) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	if got := EffectiveHealth(
		check, nil, repositoryTestTime,
	); got != StateUnknown {
		t.Fatal("missing result established health")
	}

	result := Result{
		Sequence: 1,
		ExecutionResult: testExecutionResult(
			t, check, repositoryTestTime,
		),
	}

	check.Config.Enabled = false

	if got := EffectiveHealth(
		check, &result, result.CompletedAt,
	); got != StateDisabled {
		t.Fatal("disabled check retained effective health")
	}

	if got := EffectiveHealth(
		check, nil, repositoryTestTime,
	); got != StateDisabled {
		t.Fatal("disabled check without history was not disabled")
	}
}

func TestEffectiveHealthRejectsInapplicableResults(
	t *testing.T,
) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	check.Revision = 2

	valid := Result{
		Sequence: 1,
		ExecutionResult: testExecutionResult(
			t, check, repositoryTestTime,
		),
	}

	tests := []struct {
		name   string
		mutate func(*Result)
	}{
		{
			"previous revision",
			func(r *Result) { r.Revision = 1 },
		},
		{
			"future revision",
			func(r *Result) { r.Revision = 3 },
		},
		{
			"different check",
			func(r *Result) {
				r.CheckID = missingCheckID
			},
		},
		{
			"missing sequence",
			func(r *Result) { r.Sequence = 0 },
		},
		{
			"invalid HTTP success",
			func(r *Result) { r.HTTPStatus = 0 },
		},
		{
			"execution predates configuration",
			func(r *Result) {
				r.StartedAt = r.StartedAt.Add(-time.Second)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := valid
			tc.mutate(&result)

			got := EffectiveHealth(
				check,
				&result,
				valid.CompletedAt,
			)

			if got != StateUnknown {
				t.Fatal("inapplicable result established health")
			}
		})
	}

	check.Config.Port = 0

	if got := EffectiveHealth(
		check, &valid, valid.CompletedAt,
	); got != StateUnknown {
		t.Fatal("invalid configuration established health")
	}
}
