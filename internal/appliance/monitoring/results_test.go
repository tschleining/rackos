package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func createEnabledResultCheck(
	t *testing.T,
	repo *Repository,
	kind CheckType,
) Check {
	t.Helper()

	cfg := testCheckConfig(kind)
	cfg.Enabled = true

	check, err := repo.Create(
		context.Background(), cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	return check
}

func testExecutionResult(
	t *testing.T,
	check Check,
	start time.Time,
) ExecutionResult {
	t.Helper()

	id, err := generateID()

	if err != nil {
		t.Fatal(err)
	}

	result := ExecutionResult{
		ID:             id,
		CheckID:        check.ID,
		Revision:       check.Revision,
		StartedAt:      start.UTC(),
		CompletedAt:    start.Add(100 * time.Millisecond).UTC(),
		Duration:       100 * time.Millisecond,
		Classification: ResultSuccess,
	}

	if check.Config.Type != TypeTCP {
		result.HTTPStatus = 200
	}

	return result
}

func setResultTestClock(repo *Repository) {
	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Hour)
	}
}

func TestExecutionResultValidation(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	valid := testExecutionResult(
		t, check, repositoryTestTime,
	)

	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		mutate func(*ExecutionResult)
	}{
		{
			"invalid result ID",
			func(r *ExecutionResult) { r.ID = "invalid" },
		},
		{
			"invalid check ID",
			func(r *ExecutionResult) { r.CheckID = "" },
		},
		{
			"invalid revision",
			func(r *ExecutionResult) { r.Revision = 0 },
		},
		{
			"missing start",
			func(r *ExecutionResult) {
				r.StartedAt = time.Time{}
			},
		},
		{
			"reversed timestamps",
			func(r *ExecutionResult) {
				r.CompletedAt = r.StartedAt.Add(-time.Second)
			},
		},
		{
			"fractional millisecond",
			func(r *ExecutionResult) {
				r.StartedAt = r.StartedAt.Add(time.Nanosecond)
			},
		},
		{
			"negative duration",
			func(r *ExecutionResult) {
				r.Duration = -time.Millisecond
			},
		},
		{
			"invalid duration precision",
			func(r *ExecutionResult) {
				r.Duration = time.Microsecond
			},
		},
		{
			"unknown classification",
			func(r *ExecutionResult) {
				r.Classification = "unknown"
			},
		},
		{
			"invalid HTTP status",
			func(r *ExecutionResult) {
				r.HTTPStatus = 600
			},
		},
		{
			"success with failure status",
			func(r *ExecutionResult) {
				r.HTTPStatus = 503
			},
		},
		{
			"HTTP failure without status",
			func(r *ExecutionResult) {
				r.Classification = ResultHTTPStatusFailure
				r.HTTPStatus = 0
			},
		},
		{
			"HTTP failure with successful status",
			func(r *ExecutionResult) {
				r.Classification = ResultHTTPStatusFailure
			},
		},
		{
			"timeout with HTTP status",
			func(r *ExecutionResult) {
				r.Classification = ResultTimeout
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := valid
			tc.mutate(&result)

			if !errors.Is(
				result.Validate(),
				ErrInvalidResult,
			) {
				t.Fatal("invalid execution result accepted")
			}
		})
	}
}

func TestRepositoryPublishesResult(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	for _, kind := range []CheckType{
		TypeTCP,
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			repo.now = func() time.Time {
				return repositoryTestTime
			}

			check := createEnabledResultCheck(
				t, repo, kind,
			)

			setResultTestClock(repo)

			result := testExecutionResult(
				t, check, repositoryTestTime,
			)

			stored, err := repo.PublishResult(ctx, result)

			if err != nil {
				t.Fatal(err)
			}

			if stored.Sequence < 1 ||
				stored.ExecutionResult != result {
				t.Fatal("incorrect published result")
			}

			var status sql.NullInt64

			err = db.QueryRow(`
				SELECT http_status
				FROM monitoring_results
				WHERE id = ?
			`, result.ID).Scan(&status)

			if err != nil {
				t.Fatal(err)
			}

			if kind == TypeTCP && status.Valid {
				t.Fatal("TCP result stored an HTTP status")
			}

			if kind != TypeTCP &&
				(!status.Valid || status.Int64 != 200) {
				t.Fatal("incorrect stored HTTP status")
			}

			assertMutationResultCount(
				t, db, check.ID, 1,
			)
		})
	}
}

func TestRepositoryRejectsIncompatibleResult(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	tcp := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	http := createEnabledResultCheck(
		t, repo, TypeHTTP,
	)

	setResultTestClock(repo)

	tcpResult := testExecutionResult(
		t, tcp, repositoryTestTime,
	)
	tcpResult.HTTPStatus = 200

	httpResult := testExecutionResult(
		t, http, repositoryTestTime,
	)
	httpResult.HTTPStatus = 0

	tlsResult := httpResult
	tlsResult.Classification = ResultTLSVerificationFailure

	for _, result := range []ExecutionResult{
		tcpResult,
		httpResult,
		tlsResult,
	} {
		stored, err := repo.PublishResult(ctx, result)

		if !errors.Is(err, ErrInvalidResult) {
			t.Fatalf("expected invalid result: %v", err)
		}

		if stored != (Result{}) {
			t.Fatal("failed publication returned a result")
		}
	}

	assertMutationResultCount(t, db, tcp.ID, 0)
	assertMutationResultCount(t, db, http.ID, 0)
}

func TestRepositoryRejectsObsoleteResults(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	original := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	obsolete := testExecutionResult(
		t, original, repositoryTestTime,
	)

	disabled, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, false,
	)

	if err != nil {
		t.Fatal(err)
	}

	setResultTestClock(repo)

	_, err = repo.PublishResult(ctx, obsolete)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected revision conflict: %v", err)
	}

	disabledResult := testExecutionResult(
		t, disabled, repositoryTestTime,
	)

	_, err = repo.PublishResult(ctx, disabledResult)

	if !errors.Is(err, ErrCheckDisabled) {
		t.Fatalf("expected disabled check rejection: %v", err)
	}

	reenabled, err := repo.SetEnabled(
		ctx, disabled.ID, disabled.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.PublishResult(ctx, obsolete)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("obsolete result accepted: %v", err)
	}

	// A result claiming the new revision cannot predate
	// the modification that established that revision.
	premature := testExecutionResult(
		t, reenabled, repositoryTestTime,
	)

	_, err = repo.PublishResult(ctx, premature)

	if !errors.Is(err, ErrResultOutOfOrder) {
		t.Fatalf("premature result accepted: %v", err)
	}

	if err := repo.Delete(
		ctx, reenabled.ID, reenabled.Revision,
	); err != nil {
		t.Fatal(err)
	}

	_, err = repo.PublishResult(ctx, premature)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatalf("deleted check accepted result: %v", err)
	}

	assertMutationResultCount(t, db, original.ID, 0)
	assertCheckCount(t, db, 0)
}

func TestRepositoryResultOrdering(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	setResultTestClock(repo)

	start := repositoryTestTime.Add(time.Minute)

	first := testExecutionResult(t, check, start)

	stored, err := repo.PublishResult(ctx, first)

	if err != nil {
		t.Fatal(err)
	}

	for _, value := range []time.Time{
		start.Add(-time.Second),
		start,
		start.Add(50 * time.Millisecond),
	} {
		delayed := testExecutionResult(
			t, check, value,
		)

		_, err := repo.PublishResult(ctx, delayed)

		if !errors.Is(err, ErrResultOutOfOrder) {
			t.Fatalf("out-of-order result accepted: %v", err)
		}
	}

	second := testExecutionResult(
		t, check, start.Add(time.Minute),
	)

	next, err := repo.PublishResult(ctx, second)

	if err != nil {
		t.Fatal(err)
	}

	if next.Sequence <= stored.Sequence {
		t.Fatal("publication sequence did not advance")
	}

	// Replaying an already published result is rejected.
	_, err = repo.PublishResult(ctx, second)

	if !errors.Is(err, ErrResultOutOfOrder) {
		t.Fatalf("duplicate result replay accepted: %v", err)
	}

	assertMutationResultCount(t, db, check.ID, 2)
}

func TestRepositoryResultFutureTimestamp(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	result := testExecutionResult(
		t, check, repositoryTestTime,
	)

	_, err := repo.PublishResult(ctx, result)

	if !errors.Is(err, ErrInvalidClock) {
		t.Fatalf("future result accepted: %v", err)
	}

	assertMutationResultCount(t, db, check.ID, 0)
}

func TestRepositoryResultRetention(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	other := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Second)
	}

	oldest := testExecutionResult(
		t, check, repositoryTestTime,
	)

	if _, err := repo.PublishResult(
		ctx, oldest,
	); err != nil {
		t.Fatal(err)
	}

	unrelated := testExecutionResult(
		t, other, repositoryTestTime,
	)

	if _, err := repo.PublishResult(
		ctx, unrelated,
	); err != nil {
		t.Fatal(err)
	}

	// Change the configuration while preserving
	// its original result history.
	cfg := check.Config
	cfg.Name = "Updated check"

	current, err := repo.Update(
		ctx, check.ID, check.Revision, cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	setResultTestClock(repo)

	for i := 1; i < MaxResultsPerCheck; i++ {
		result := testExecutionResult(
			t,
			current,
			repositoryTestTime.Add(
				time.Duration(i+1)*time.Second,
			),
		)

		if _, err := repo.PublishResult(
			ctx, result,
		); err != nil {
			t.Fatalf("publish result %d: %v", i, err)
		}
	}

	assertMutationResultCount(
		t, db, current.ID, MaxResultsPerCheck,
	)

	overflow := testExecutionResult(
		t,
		current,
		repositoryTestTime.Add(
			time.Duration(MaxResultsPerCheck+1)*
				time.Second,
		),
	)

	// Simulate a retention failure. The new result
	// must not remain committed if pruning fails.
	_, err = db.Exec(`
		CREATE TRIGGER fail_monitoring_prune
		BEFORE DELETE ON monitoring_results
		BEGIN
			SELECT RAISE(
				ABORT, 'synthetic retention failure'
			);
		END
	`)

	if err != nil {
		t.Fatal(err)
	}

	stored, err := repo.PublishResult(ctx, overflow)

	if err == nil || stored != (Result{}) {
		t.Fatal("retention failure did not roll back publication")
	}

	assertMutationResultCount(
		t, db, current.ID, MaxResultsPerCheck,
	)

	var count int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE id = ?
	`, overflow.ID).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("failed publication retained a result")
	}

	_, err = db.Exec(
		"DROP TRIGGER fail_monitoring_prune",
	)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := repo.PublishResult(
		ctx, overflow,
	); err != nil {
		t.Fatal(err)
	}

	assertMutationResultCount(
		t, db, current.ID, MaxResultsPerCheck,
	)

	assertMutationResultCount(t, db, other.ID, 1)

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE id = ?
	`, oldest.ID).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("oldest result was not pruned")
	}

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
		  AND revision = ?
	`, current.ID, current.Revision).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != MaxResultsPerCheck {
		t.Fatal("retention did not span configuration revisions")
	}
}

func TestRepositoryResultCancellation(t *testing.T) {
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	setResultTestClock(repo)

	result := testExecutionResult(
		t, check, repositoryTestTime,
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	stored, err := repo.PublishResult(ctx, result)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled publication: %v", err)
	}

	if stored != (Result{}) {
		t.Fatal("canceled publication returned a result")
	}

	assertMutationResultCount(t, db, check.ID, 0)
}
func TestRepositoryPublishesFailureClassifications(
	t *testing.T,
) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	setResultTestClock(repo)

	tests := []struct {
		classification ResultClassification
		status         int
	}{
		{ResultConnectionRefused, 0},
		{ResultTimeout, 0},
		{ResultNetworkFailure, 0},
		{ResultHTTPStatusFailure, 301},
		{ResultHTTPStatusFailure, 503},
		{ResultTLSVerificationFailure, 0},
		{ResultPolicyDenied, 0},
		{ResultInternalFailure, 0},
	}

	for i, tc := range tests {
		result := testExecutionResult(
			t,
			check,
			repositoryTestTime.Add(
				time.Duration(i+1)*time.Minute,
			),
		)

		result.Classification = tc.classification
		result.HTTPStatus = tc.status

		stored, err := repo.PublishResult(
			ctx, result,
		)

		if err != nil {
			t.Fatalf(
				"publish %s: %v",
				tc.classification,
				err,
			)
		}

		if stored.ExecutionResult != result {
			t.Fatal("published failure result changed")
		}
	}

	assertMutationResultCount(
		t, db, check.ID, len(tests),
	)
}
