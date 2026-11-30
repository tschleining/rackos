package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRepositoryStatusLifecycle(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	status, err := repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateUnknown ||
		status.LatestResult != nil ||
		status.Check != check {
		t.Fatal("incorrect initial check status")
	}

	execution := testExecutionResult(
		t, check, repositoryTestTime,
	)

	repo.now = func() time.Time {
		return execution.CompletedAt
	}

	published, err := repo.PublishResult(
		ctx, execution,
	)

	if err != nil {
		t.Fatal(err)
	}

	status, err = repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateHealthy ||
		status.LatestResult == nil ||
		*status.LatestResult != published {
		t.Fatal("successful execution did not establish health")
	}

	repo.now = func() time.Time {
		return execution.CompletedAt.Add(
			2*check.Config.Interval +
				check.Config.Timeout,
		)
	}

	status, err = repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateUnknown ||
		status.LatestResult == nil ||
		*status.LatestResult != published {
		t.Fatal("stale result was not correctly represented")
	}

	disabled, err := repo.SetEnabled(
		ctx, check.ID, check.Revision, false,
	)

	if err != nil {
		t.Fatal(err)
	}

	status, err = repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateDisabled ||
		status.LatestResult != nil ||
		status.Check != disabled {
		t.Fatal("incorrect disabled status")
	}

	reenabled, err := repo.SetEnabled(
		ctx, disabled.ID, disabled.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	status, err = repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateUnknown ||
		status.LatestResult != nil ||
		status.Check != reenabled {
		t.Fatal("re-enabled check inherited obsolete health")
	}

	page, err := repo.ListResults(
		ctx, check.ID, HistoryQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(page.Results) != 1 ||
		page.Results[0] != published ||
		page.NextCursor != 0 {
		t.Fatal("configuration changes lost historical results")
	}
}

func TestRepositoryStatusUsesLatestResult(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	tests := []struct {
		classification ResultClassification
		want           HealthState
	}{
		{ResultSuccess, StateHealthy},
		{ResultTimeout, StateUnhealthy},
		{ResultSuccess, StateHealthy},
		{ResultInternalFailure, StateUnknown},
		{ResultSuccess, StateHealthy},
		{ResultPolicyDenied, StateUnknown},
	}

	for i, tc := range tests {
		execution := testExecutionResult(
			t,
			check,
			repositoryTestTime.Add(
				time.Duration(i)*time.Minute,
			),
		)

		execution.Classification = tc.classification

		repo.now = func() time.Time {
			return execution.CompletedAt
		}

		published, err := repo.PublishResult(
			ctx, execution,
		)

		if err != nil {
			t.Fatal(err)
		}

		status, err := repo.GetStatus(
			ctx, check.ID,
		)

		if err != nil {
			t.Fatal(err)
		}

		if status.State != tc.want ||
			status.LatestResult == nil ||
			*status.LatestResult != published {
			t.Fatalf(
				"incorrect health after %s: %s",
				tc.classification,
				status.State,
			)
		}
	}
}

func TestRepositoryStatusClockRollback(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	result := testExecutionResult(
		t, check, repositoryTestTime,
	)

	setResultTestClock(repo)

	if _, err := repo.PublishResult(
		ctx, result,
	); err != nil {
		t.Fatal(err)
	}

	repo.now = func() time.Time {
		return result.CompletedAt.Add(
			-time.Millisecond,
		)
	}

	status, err := repo.GetStatus(ctx, check.ID)

	if err != nil {
		t.Fatal(err)
	}

	if status.State != StateUnknown ||
		status.LatestResult == nil {
		t.Fatal("future-dated result established health")
	}
}

func TestRepositoryHistoryQueryValidation(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	for _, query := range []HistoryQuery{
		{Limit: -1},
		{Limit: MaxHistoryLimit + 1},
		{BeforeSequence: -1},
	} {
		_, err := repo.ListResults(
			ctx, check.ID, query,
		)

		if !errors.Is(err, ErrInvalidHistoryQuery) {
			t.Fatalf("expected invalid history query: %v", err)
		}
	}

	normalized, err := normalizeHistoryQuery(
		HistoryQuery{},
	)

	if err != nil ||
		normalized.Limit != DefaultHistoryLimit {
		t.Fatal("incorrect default history limit")
	}
}

func TestRepositoryHistoryEmptyAndMissing(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	page, err := repo.ListResults(
		ctx, check.ID, HistoryQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if page.Results == nil ||
		len(page.Results) != 0 ||
		page.NextCursor != 0 {
		t.Fatal("incorrect empty history")
	}

	_, err = repo.GetStatus(ctx, missingCheckID)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatalf("incorrect missing status error: %v", err)
	}

	_, err = repo.ListResults(
		ctx, missingCheckID, HistoryQuery{},
	)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatalf("incorrect missing history error: %v", err)
	}

	_, err = repo.GetStatus(ctx, "invalid")

	if !errors.Is(err, ErrInvalidCheckID) {
		t.Fatal("invalid status identity accepted")
	}

	_, err = repo.ListResults(
		ctx, "invalid", HistoryQuery{},
	)

	if !errors.Is(err, ErrInvalidCheckID) {
		t.Fatal("invalid history identity accepted")
	}
}

func TestRepositoryHistoryPagination(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeHTTPS,
	)

	other := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Second)
	}

	first, err := repo.PublishResult(
		ctx,
		testExecutionResult(
			t, check, repositoryTestTime,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	// An unrelated result must never appear in this
	// check's history, even between its sequences.
	_, err = repo.PublishResult(
		ctx,
		testExecutionResult(
			t, other, repositoryTestTime,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	// Change protocol and preserve old HTTPS history.
	cfg := check.Config
	cfg.Type = TypeTCP
	cfg.Path = ""
	cfg.ServerName = ""

	current, err := repo.Update(
		ctx, check.ID, check.Revision, cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	setResultTestClock(repo)

	second, err := repo.PublishResult(
		ctx,
		testExecutionResult(
			t,
			current,
			repositoryTestTime.Add(time.Minute),
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	third, err := repo.PublishResult(
		ctx,
		testExecutionResult(
			t,
			current,
			repositoryTestTime.Add(2*time.Minute),
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	page, err := repo.ListResults(
		ctx,
		check.ID,
		HistoryQuery{Limit: 2},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(page.Results) != 2 ||
		page.Results[0] != third ||
		page.Results[1] != second ||
		page.NextCursor != second.Sequence {
		t.Fatal("incorrect first history page")
	}

	// Publish a new result between page requests.
	// It must not appear in the continuation page.
	_, err = repo.PublishResult(
		ctx,
		testExecutionResult(
			t,
			current,
			repositoryTestTime.Add(3*time.Minute),
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	next, err := repo.ListResults(
		ctx,
		check.ID,
		HistoryQuery{
			Limit:          2,
			BeforeSequence: page.NextCursor,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(next.Results) != 1 ||
		next.Results[0] != first ||
		next.NextCursor != 0 {
		t.Fatal("incorrect continuation page")
	}

	empty, err := repo.ListResults(
		ctx,
		check.ID,
		HistoryQuery{
			BeforeSequence: first.Sequence,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(empty.Results) != 0 ||
		empty.NextCursor != 0 {
		t.Fatal("history continued beyond oldest result")
	}

	otherPage, err := repo.ListResults(
		ctx, other.ID, HistoryQuery{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(otherPage.Results) != 1 ||
		otherPage.Results[0].CheckID != other.ID {
		t.Fatal("history query violated check isolation")
	}
}

func TestRepositoryRejectsInvalidStoredResult(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name  string
		field string
		value any
	}{
		{
			"duration overflow",
			"duration_millis",
			maxResultDurationMillis + 1,
		},
		{
			"HTTPS success without status",
			"http_status",
			nil,
		},
		{
			"execution before configuration",
			"started_at",
			repositoryTestTime.UnixMilli() - 1,
		},
		{
			"unsupported completion timestamp",
			"completed_at",
			int64(253402300800000),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := testMonitoringRepository(t)

			check := createEnabledResultCheck(
				t, repo, TypeHTTPS,
			)

			setResultTestClock(repo)

			result := testExecutionResult(
				t, check, repositoryTestTime,
			)

			if _, err := repo.PublishResult(
				ctx, result,
			); err != nil {
				t.Fatal(err)
			}

			// Simulate values that satisfy coarse SQL
			// constraints but violate Go invariants.
			_, err := db.ExecContext(
				ctx,
				"UPDATE monitoring_results SET "+
					tc.field+" = ? WHERE id = ?",
				tc.value,
				result.ID,
			)

			if err != nil {
				t.Fatal(err)
			}

			status, err := repo.GetStatus(
				ctx, check.ID,
			)

			if !errors.Is(err, ErrInvalidStoredResult) {
				t.Fatalf("invalid stored result accepted: %v", err)
			}

			if status != (CheckStatus{}) {
				t.Fatal("invalid status was returned")
			}

			page, err := repo.ListResults(
				ctx, check.ID, HistoryQuery{},
			)

			if !errors.Is(err, ErrInvalidStoredResult) {
				t.Fatalf("invalid history accepted: %v", err)
			}

			if page.Results != nil ||
				page.NextCursor != 0 {
				t.Fatal("partial invalid history returned")
			}
		})
	}
}

func TestRepositoryRejectsFutureHistoryRevision(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	setResultTestClock(repo)

	result := testExecutionResult(
		t, check, repositoryTestTime,
	)

	if _, err := repo.PublishResult(
		ctx, result,
	); err != nil {
		t.Fatal(err)
	}

	_, err := db.ExecContext(
		ctx,
		`UPDATE monitoring_results
		 SET revision = 2
		 WHERE id = ?`,
		result.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.ListResults(
		ctx, check.ID, HistoryQuery{},
	)

	if !errors.Is(err, ErrInvalidStoredResult) {
		t.Fatalf("future revision accepted: %v", err)
	}
}

func TestRepositoryResultQueryCancellation(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t, repo, TypeTCP,
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	_, err := repo.GetStatus(ctx, check.ID)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected status cancellation: %v", err)
	}

	_, err = repo.ListResults(
		ctx, check.ID, HistoryQuery{},
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected history cancellation: %v", err)
	}
}
