package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func TestRepositoryListStatusesEmpty(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	statuses, err := repo.ListStatuses(
		context.Background(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if statuses == nil || len(statuses) != 0 {
		t.Fatal("expected nonnil empty monitoring status list")
	}
}

func TestRepositoryListStatusesOrdering(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	cfg := testCheckConfig(TypeTCP)
	cfg.Enabled = true

	first, err := repo.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	second, err := repo.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Second)
	}

	third, err := repo.Create(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	if first.ID > second.ID {
		first, second = second, first
	}

	expected := []Check{
		first,
		second,
		third,
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != len(expected) {
		t.Fatal("incorrect monitoring status count")
	}

	for i, status := range statuses {
		if status.Check != expected[i] {
			t.Fatal("incorrect monitoring status ordering")
		}

		if status.State != StateUnknown ||
			status.LatestResult != nil {
			t.Fatal("unexpected initial monitoring health")
		}
	}
}

func TestRepositoryListStatusesHealthStates(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	tests := []struct {
		name           string
		kind           CheckType
		enabled        bool
		publish        bool
		classification ResultClassification
		httpStatus     int
		want           HealthState
	}{
		{
			name:           "Healthy TCP",
			kind:           TypeTCP,
			enabled:        true,
			publish:        true,
			classification: ResultSuccess,
			want:           StateHealthy,
		},
		{
			name:           "Healthy HTTPS",
			kind:           TypeHTTPS,
			enabled:        true,
			publish:        true,
			classification: ResultSuccess,
			httpStatus:     200,
			want:           StateHealthy,
		},
		{
			name:           "Connection refused",
			kind:           TypeTCP,
			enabled:        true,
			publish:        true,
			classification: ResultConnectionRefused,
			want:           StateUnhealthy,
		},
		{
			name:           "HTTP failure",
			kind:           TypeHTTP,
			enabled:        true,
			publish:        true,
			classification: ResultHTTPStatusFailure,
			httpStatus:     503,
			want:           StateUnhealthy,
		},
		{
			name:           "Policy denied",
			kind:           TypeTCP,
			enabled:        true,
			publish:        true,
			classification: ResultPolicyDenied,
			want:           StateUnknown,
		},
		{
			name:           "Internal failure",
			kind:           TypeTCP,
			enabled:        true,
			publish:        true,
			classification: ResultInternalFailure,
			want:           StateUnknown,
		},
		{
			name:    "Awaiting first execution",
			kind:    TypeTCP,
			enabled: true,
			want:    StateUnknown,
		},
		{
			name: "Disabled check",
			kind: TypeTCP,
			want: StateDisabled,
		},
	}

	expected := make(
		map[string]CheckStatus,
		len(tests),
	)

	for _, tt := range tests {
		repo.now = func() time.Time {
			return repositoryTestTime
		}

		cfg := testCheckConfig(tt.kind)
		cfg.Name = tt.name
		cfg.Enabled = tt.enabled

		check, err := repo.Create(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}

		status := CheckStatus{
			Check: check,
			State: tt.want,
		}

		if tt.publish {
			execution := testExecutionResult(
				t,
				check,
				repositoryTestTime,
			)

			execution.Classification =
				tt.classification

			execution.HTTPStatus =
				tt.httpStatus

			repo.now = func() time.Time {
				return execution.CompletedAt
			}

			result, err := repo.PublishResult(
				ctx,
				execution,
			)
			if err != nil {
				t.Fatal(err)
			}

			status.LatestResult = &result
		}

		expected[check.ID] = status
	}

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Second)
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != len(expected) {
		t.Fatal("incorrect monitoring status count")
	}

	seen := make(map[string]bool)

	for _, status := range statuses {
		want, exists := expected[status.Check.ID]

		if !exists || seen[status.Check.ID] {
			t.Fatal("unexpected or duplicate monitoring identity")
		}

		seen[status.Check.ID] = true

		if status.Check != want.Check ||
			status.State != want.State {
			t.Fatalf(
				"incorrect status for %s: %+v",
				status.Check.Config.Name,
				status,
			)
		}

		if want.LatestResult == nil {
			if status.LatestResult != nil {
				t.Fatal("unexpected latest result")
			}

			continue
		}

		if status.LatestResult == nil ||
			*status.LatestResult != *want.LatestResult {
			t.Fatal("incorrect latest result association")
		}
	}
}

func TestRepositoryListStatusesLatestResult(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t,
		repo,
		TypeTCP,
	)

	first := testExecutionResult(
		t,
		check,
		repositoryTestTime,
	)

	repo.now = func() time.Time {
		return first.CompletedAt
	}

	if _, err := repo.PublishResult(
		ctx,
		first,
	); err != nil {
		t.Fatal(err)
	}

	second := testExecutionResult(
		t,
		check,
		repositoryTestTime.Add(time.Second),
	)

	second.Classification = ResultTimeout

	repo.now = func() time.Time {
		return second.CompletedAt
	}

	published, err := repo.PublishResult(
		ctx,
		second,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != 1 ||
		statuses[0].State != StateUnhealthy ||
		statuses[0].LatestResult == nil ||
		*statuses[0].LatestResult != published {
		t.Fatal("status list did not select latest execution")
	}
}

func TestRepositoryListStatusesRevisionIsolation(
	t *testing.T,
) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	check := createEnabledResultCheck(
		t,
		repo,
		TypeHTTPS,
	)

	execution := testExecutionResult(
		t,
		check,
		repositoryTestTime,
	)

	repo.now = func() time.Time {
		return execution.CompletedAt
	}

	published, err := repo.PublishResult(
		ctx,
		execution,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := check.Config
	cfg.Name = "Updated monitoring configuration"

	updated, err := repo.Update(
		ctx,
		check.ID,
		check.Revision,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != 1 ||
		statuses[0].Check != updated ||
		statuses[0].State != StateUnknown ||
		statuses[0].LatestResult != nil {
		t.Fatal("updated check inherited obsolete execution state")
	}

	page, err := repo.ListResults(
		ctx,
		check.ID,
		HistoryQuery{},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(page.Results) != 1 ||
		page.Results[0] != published {
		t.Fatal("status query lost historical execution data")
	}

	disabled, err := repo.SetEnabled(
		ctx,
		updated.ID,
		updated.Revision,
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err = repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != 1 ||
		statuses[0].Check != disabled ||
		statuses[0].State != StateDisabled ||
		statuses[0].LatestResult != nil {
		t.Fatal("incorrect disabled monitoring status")
	}
}

func TestRepositoryListStatusesSharedClock(
	t *testing.T,
) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	var completedAt time.Time
	var freshness time.Duration

	for i := 0; i < 2; i++ {
		repo.now = func() time.Time {
			return repositoryTestTime
		}

		check := createEnabledResultCheck(
			t,
			repo,
			TypeTCP,
		)

		execution := testExecutionResult(
			t,
			check,
			repositoryTestTime,
		)

		completedAt = execution.CompletedAt

		freshness = 2*check.Config.Interval +
			check.Config.Timeout

		repo.now = func() time.Time {
			return execution.CompletedAt
		}

		if _, err := repo.PublishResult(
			ctx,
			execution,
		); err != nil {
			t.Fatal(err)
		}
	}

	boundary := completedAt.Add(freshness)

	calls := 0

	// The first clock reading occurs immediately
	// before expiration. Additional readings would
	// cross the freshness boundary.
	repo.now = func() time.Time {
		calls++

		if calls == 1 {
			return boundary.Add(-time.Millisecond)
		}

		return boundary
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if calls != 1 {
		t.Fatalf(
			"expected one health evaluation timestamp, got %d",
			calls,
		)
	}

	if len(statuses) != 2 {
		t.Fatal("incorrect monitoring status count")
	}

	for _, status := range statuses {
		if status.State != StateHealthy ||
			status.LatestResult == nil {
			t.Fatal("inconsistent health evaluation timestamp")
		}
	}

	// At the exact freshness boundary both
	// results must become unknown.
	repo.now = func() time.Time {
		return boundary
	}

	statuses, err = repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	for _, status := range statuses {
		if status.State != StateUnknown ||
			status.LatestResult == nil {
			t.Fatal("incorrect stale-result handling")
		}
	}
}

func TestRepositoryListStatusesSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		15*time.Second,
	)
	defer cancel()

	dir := t.TempDir()

	readerDB, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer readerDB.Close()

	writerDB, err := database.OpenExisting(
		ctx,
		dir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer writerDB.Close()

	reader := NewRepository(readerDB)
	writer := NewRepository(writerDB)

	writer.now = func() time.Time {
		return repositoryTestTime
	}

	check := createEnabledResultCheck(
		t,
		writer,
		TypeTCP,
	)

	execution := testExecutionResult(
		t,
		check,
		repositoryTestTime,
	)

	writer.now = func() time.Time {
		return execution.CompletedAt
	}

	original, err := writer.PublishResult(
		ctx,
		execution,
	)
	if err != nil {
		t.Fatal(err)
	}

	var updated Check
	var replacement Result

	clockCalls := 0

	// ListStatuses reads the configuration before
	// requesting its shared evaluation timestamp.
	//
	// Commit a new configuration revision and result
	// through a separate database connection at
	// exactly that boundary.
	reader.now = func() time.Time {
		clockCalls++

		if clockCalls != 1 {
			t.Fatal("unexpected repeated clock evaluation")
		}

		updatedAt := repositoryTestTime.Add(
			time.Second,
		)

		writer.now = func() time.Time {
			return updatedAt
		}

		cfg := check.Config
		cfg.Name = "Concurrent configuration update"

		var err error

		updated, err = writer.Update(
			ctx,
			check.ID,
			check.Revision,
			cfg,
		)
		if err != nil {
			t.Fatal(err)
		}

		next := testExecutionResult(
			t,
			updated,
			updatedAt,
		)

		next.Classification = ResultTimeout

		writer.now = func() time.Time {
			return next.CompletedAt
		}

		replacement, err = writer.PublishResult(
			ctx,
			next,
		)
		if err != nil {
			t.Fatal(err)
		}

		return next.CompletedAt
	}

	statuses, err := reader.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// The first query must retain the original
	// configuration and original execution result.
	if len(statuses) != 1 ||
		statuses[0].Check != check ||
		statuses[0].State != StateHealthy ||
		statuses[0].LatestResult == nil ||
		*statuses[0].LatestResult != original {
		t.Fatal("monitoring status mixed database snapshots")
	}

	reader.now = func() time.Time {
		return replacement.CompletedAt
	}

	statuses, err = reader.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// A new transaction must observe the committed
	// replacement configuration and execution.
	if len(statuses) != 1 ||
		statuses[0].Check != updated ||
		statuses[0].State != StateUnhealthy ||
		statuses[0].LatestResult == nil ||
		*statuses[0].LatestResult != replacement {
		t.Fatal("subsequent query did not observe committed state")
	}
}

func TestRepositoryListStatusesInvalidStoredCheck(
	t *testing.T,
) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	createEnabledResultCheck(
		t,
		repo,
		TypeTCP,
	)

	invalid := createEnabledResultCheck(
		t,
		repo,
		TypeTCP,
	)

	// This address satisfies the coarse SQL
	// constraints but violates application validation.
	_, err := db.ExecContext(
		ctx,
		`UPDATE monitoring_checks
		 SET address = ?
		 WHERE id = ?`,
		"8.8.8.8",
		invalid.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err := repo.ListStatuses(ctx)

	if !errors.Is(err, ErrInvalidStoredCheck) {
		t.Fatalf(
			"expected invalid stored check, got %v",
			err,
		)
	}

	if statuses != nil {
		t.Fatal("invalid configuration returned partial statuses")
	}
}

func TestRepositoryListStatusesInvalidStoredResult(
	t *testing.T,
) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	createEnabledResultCheck(
		t,
		repo,
		TypeTCP,
	)

	check := createEnabledResultCheck(
		t,
		repo,
		TypeHTTPS,
	)

	execution := testExecutionResult(
		t,
		check,
		repositoryTestTime,
	)

	repo.now = func() time.Time {
		return execution.CompletedAt
	}

	if _, err := repo.PublishResult(
		ctx,
		execution,
	); err != nil {
		t.Fatal(err)
	}

	// HTTPS success without an HTTP status is
	// invalid under the application contract.
	_, err := db.ExecContext(
		ctx,
		`UPDATE monitoring_results
		 SET http_status = NULL
		 WHERE id = ?`,
		execution.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err := repo.ListStatuses(ctx)

	if !errors.Is(err, ErrInvalidStoredResult) {
		t.Fatalf(
			"expected invalid stored result, got %v",
			err,
		)
	}

	if statuses != nil {
		t.Fatal("invalid result returned partial statuses")
	}
}

func TestRepositoryListStatusesCapacity(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	cfg := testCheckConfig(TypeTCP)
	cfg.Enabled = false

	for i := 0; i < MaxChecks; i++ {
		if _, err := repo.Create(
			ctx,
			cfg,
		); err != nil {
			t.Fatal(err)
		}
	}

	statuses, err := repo.ListStatuses(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(statuses) != MaxChecks {
		t.Fatal("incorrect maximum-capacity status count")
	}

	for _, status := range statuses {
		if status.State != StateDisabled ||
			status.LatestResult != nil {
			t.Fatal("incorrect disabled check status")
		}
	}

	extraID, err := generateID()
	if err != nil {
		t.Fatal(err)
	}

	// Bypass application-level capacity enforcement
	// to simulate unexpected persisted state.
	_, err = db.ExecContext(
		ctx,
		`INSERT INTO monitoring_checks (
			id,
			revision,
			name,
			type,
			address,
			port,
			path,
			server_name,
			interval_seconds,
			timeout_seconds,
			enabled,
			created_at,
			updated_at
		)
		SELECT
			?,
			revision,
			name,
			type,
			address,
			port,
			path,
			server_name,
			interval_seconds,
			timeout_seconds,
			enabled,
			created_at,
			updated_at
		FROM monitoring_checks
		LIMIT 1`,
		extraID,
	)
	if err != nil {
		t.Fatal(err)
	}

	statuses, err = repo.ListStatuses(ctx)

	if !errors.Is(err, ErrInvalidStoredCheck) {
		t.Fatalf(
			"expected excessive capacity rejection, got %v",
			err,
		)
	}

	if statuses != nil {
		t.Fatal("excessive capacity returned partial statuses")
	}
}

func TestRepositoryListStatusesCancellation(
	t *testing.T,
) {
	repo, _ := testMonitoringRepository(t)

	createEnabledResultCheck(
		t,
		repo,
		TypeTCP,
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	statuses, err := repo.ListStatuses(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf(
			"expected status query cancellation, got %v",
			err,
		)
	}

	if statuses != nil {
		t.Fatal("canceled query returned statuses")
	}
}
