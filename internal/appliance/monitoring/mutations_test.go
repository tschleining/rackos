package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func createMutationTestCheck(
	t *testing.T,
	repo *Repository,
) Check {
	t.Helper()

	cfg := testCheckConfig(TypeHTTPS)
	cfg.ServerName = "nas.home.arpa"

	check, err := repo.Create(
		context.Background(),
		cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	return check
}

func TestRepositoryUpdateConfiguration(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Minute)
	}

	cfg := original.Config
	cfg.Name = "Updated storage check"
	cfg.Port = 8443
	cfg.Path = "/api/health"
	cfg.Interval = 120 * time.Second

	updated, err := repo.Update(
		ctx, original.ID, original.Revision, cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	if updated.ID != original.ID ||
		updated.Revision != 2 ||
		updated.Config != cfg ||
		updated.CreatedAt != original.CreatedAt ||
		!updated.UpdatedAt.Equal(repo.now()) {
		t.Fatalf("incorrect updated check: %+v", updated)
	}

	stored, err := repo.Get(ctx, original.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != updated {
		t.Fatal("updated configuration was not persisted")
	}
}

func TestRepositoryIdenticalUpdate(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	repo.now = func() time.Time {
		return repositoryTestTime.Add(time.Minute)
	}

	updated, err := repo.Update(
		ctx,
		original.ID,
		original.Revision,
		original.Config,
	)

	if err != nil {
		t.Fatal(err)
	}

	if updated != original {
		t.Fatal("identical update changed revision or timestamp")
	}

	updated, err = repo.SetEnabled(
		ctx,
		original.ID,
		original.Revision,
		original.Config.Enabled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if updated != original {
		t.Fatal("identical enabled status modified the check")
	}
}

func TestRepositoryEnabledLifecycle(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	current := createMutationTestCheck(t, repo)

	for i, enabled := range []bool{
		true,
		false,
		true,
	} {
		repo.now = func() time.Time {
			return repositoryTestTime.Add(
				time.Duration(i+1) * time.Minute,
			)
		}

		expected := current.Config
		expected.Enabled = enabled

		updated, err := repo.SetEnabled(
			ctx,
			current.ID,
			current.Revision,
			enabled,
		)

		if err != nil {
			t.Fatal(err)
		}

		if updated.Revision != current.Revision+1 ||
			updated.Config != expected ||
			updated.CreatedAt != current.CreatedAt ||
			updated.ID != current.ID ||
			!updated.UpdatedAt.Equal(repo.now()) {
			t.Fatal("incorrect enabled state transition")
		}

		current = updated
	}

	if current.Revision != 4 {
		t.Fatal("incorrect final revision")
	}
}

func TestRepositoryRejectsInvalidUpdate(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	cfg := original.Config
	cfg.Port = 0

	updated, err := repo.Update(
		ctx, original.ID, original.Revision, cfg,
	)

	if !errors.Is(err, ErrInvalidCheckConfig) {
		t.Fatalf("expected invalid configuration: %v", err)
	}

	if updated != (Check{}) {
		t.Fatal("failed update returned a check")
	}

	stored, err := repo.Get(ctx, original.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != original {
		t.Fatal("invalid update modified stored state")
	}
}

func TestRepositoryMutationRevisionConflicts(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	current, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.Update(
		ctx,
		original.ID,
		original.Revision,
		current.Config,
	)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected update conflict: %v", err)
	}

	_, err = repo.SetEnabled(
		ctx, original.ID, original.Revision, false,
	)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected enabled conflict: %v", err)
	}

	err = repo.Delete(
		ctx, original.ID, original.Revision,
	)

	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected deletion conflict: %v", err)
	}

	stored, err := repo.Get(ctx, current.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != current {
		t.Fatal("revision conflict modified the check")
	}
}

func TestRepositoryMutationIdentityValidation(
	t *testing.T,
) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	tests := []struct {
		name     string
		id       string
		revision int64
		want     error
	}{
		{
			"invalid identity",
			"invalid",
			1,
			ErrInvalidCheckID,
		},
		{
			"zero revision",
			original.ID,
			0,
			ErrInvalidRevision,
		},
		{
			"negative revision",
			original.ID,
			-1,
			ErrInvalidRevision,
		},
		{
			"missing check",
			missingCheckID,
			1,
			ErrCheckNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := repo.Update(
				ctx, tc.id, tc.revision, original.Config,
			)

			if !errors.Is(err, tc.want) {
				t.Fatalf("unexpected update error: %v", err)
			}

			_, err = repo.SetEnabled(
				ctx, tc.id, tc.revision, true,
			)

			if !errors.Is(err, tc.want) {
				t.Fatalf("unexpected enabled error: %v", err)
			}

			err = repo.Delete(
				ctx, tc.id, tc.revision,
			)

			if !errors.Is(err, tc.want) {
				t.Fatalf("unexpected deletion error: %v", err)
			}
		})
	}
}

func TestRepositoryMutationClockRollback(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	repo.now = func() time.Time {
		return repositoryTestTime.Add(-time.Second)
	}

	updated, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, true,
	)

	if !errors.Is(err, ErrInvalidClock) {
		t.Fatalf("expected clock rejection: %v", err)
	}

	if updated != (Check{}) {
		t.Fatal("failed mutation returned a check")
	}

	stored, err := repo.Get(ctx, original.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != original {
		t.Fatal("clock rollback modified the check")
	}
}

func TestRepositoryRevisionExhaustion(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	_, err := db.ExecContext(
		ctx,
		`UPDATE monitoring_checks
		 SET revision = ?
		 WHERE id = ?`,
		maxCheckRevision,
		original.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.SetEnabled(
		ctx, original.ID, maxCheckRevision, true,
	)

	if !errors.Is(err, ErrRevisionExhausted) {
		t.Fatalf("expected revision exhaustion: %v", err)
	}

	stored, err := repo.Get(ctx, original.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored.Revision != maxCheckRevision ||
		stored.Config != original.Config {
		t.Fatal("exhausted revision modified the check")
	}
}

func insertMutationTestResult(
	t *testing.T,
	db *sql.DB,
	check Check,
) {
	t.Helper()

	now := check.CreatedAt.UnixMilli()

	_, err := db.Exec(`
		INSERT INTO monitoring_results (
			id,
			check_id,
			revision,
			started_at,
			completed_at,
			duration_millis,
			classification,
			http_status
		) VALUES (?, ?, ?, ?, ?, 100, 'success', 200)`,
		"00000000-0000-4000-8000-000000000051",
		check.ID,
		check.Revision,
		now,
		now+100,
	)

	if err != nil {
		t.Fatal(err)
	}
}

func assertMutationResultCount(
	t *testing.T,
	db *sql.DB,
	checkID string,
	expected int,
) {
	t.Helper()

	var count int

	err := db.QueryRow(
		`SELECT COUNT(*)
		 FROM monitoring_results
		 WHERE check_id = ?`,
		checkID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d results, got %d",
			expected,
			count,
		)
	}
}

func TestRepositoryMutationPreservesHistory(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	enabled, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	insertMutationTestResult(t, db, enabled)

	disabled, err := repo.SetEnabled(
		ctx, enabled.ID, enabled.Revision, false,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertMutationResultCount(t, db, enabled.ID, 1)

	reenabled, err := repo.SetEnabled(
		ctx, disabled.ID, disabled.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertMutationResultCount(t, db, enabled.ID, 1)

	var currentResults int

	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM monitoring_results
		WHERE check_id = ?
		  AND revision = ?`,
		reenabled.ID,
		reenabled.Revision,
	).Scan(&currentResults)

	if err != nil {
		t.Fatal(err)
	}

	if currentResults != 0 {
		t.Fatal("old result became applicable after re-enabling")
	}

	if err := repo.Delete(
		ctx, reenabled.ID, reenabled.Revision,
	); err != nil {
		t.Fatal(err)
	}

	assertMutationResultCount(t, db, enabled.ID, 0)
	assertCheckCount(t, db, 0)

	_, err = repo.Get(ctx, enabled.ID)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatal("deleted check remains available")
	}
}

func TestRepositoryMutationRollback(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	enabled, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, true,
	)

	if err != nil {
		t.Fatal(err)
	}

	insertMutationTestResult(t, db, enabled)

	tx, err := db.BeginTx(ctx, nil)

	if err != nil {
		t.Fatal(err)
	}

	defer tx.Rollback()

	cfg := enabled.Config
	cfg.Name = "Uncommitted configuration"

	updated, err := repo.updateTx(
		ctx, tx, enabled.ID, enabled.Revision, cfg,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = repo.deleteTx(
		ctx, tx, updated.ID, updated.Revision,
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	stored, err := repo.Get(ctx, enabled.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != enabled {
		t.Fatal("rollback did not preserve configuration")
	}

	assertMutationResultCount(t, db, enabled.ID, 1)
}

func TestRepositoryConcurrentUpdates(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	firstDB, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer firstDB.Close()

	secondDB, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer secondDB.Close()

	first := NewRepository(firstDB)
	second := NewRepository(secondDB)

	original := createMutationTestCheck(t, first)

	type outcome struct {
		check Check
		err   error
	}

	start := make(chan struct{})
	results := make(chan outcome, 2)

	for i, repo := range []*Repository{
		first,
		second,
	} {
		cfg := original.Config

		if i == 0 {
			cfg.Port = 8443
		} else {
			cfg.Port = 9443
		}

		go func(repo *Repository, cfg CheckConfig) {
			<-start

			check, err := repo.Update(
				ctx,
				original.ID,
				original.Revision,
				cfg,
			)

			results <- outcome{check, err}
		}(repo, cfg)
	}

	close(start)

	var winner Check
	successes := 0
	conflicts := 0

	for i := 0; i < 2; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++
			winner = result.check

		case errors.Is(result.err, ErrRevisionConflict):
			conflicts++

		default:
			t.Errorf(
				"unexpected mutation error: %v",
				result.err,
			)
		}
	}

	if successes != 1 || conflicts != 1 {
		t.Fatalf(
			"expected one success and one conflict; got %d and %d",
			successes,
			conflicts,
		)
	}

	stored, err := second.Get(ctx, original.ID)

	if err != nil {
		t.Fatal(err)
	}

	if stored != winner || stored.Revision != 2 {
		t.Fatal("concurrent update lost committed state")
	}
}

func TestRepositoryMutationCancellation(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	original := createMutationTestCheck(t, repo)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	_, err := repo.SetEnabled(
		ctx, original.ID, original.Revision, true,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}

	stored, err := repo.Get(
		context.Background(),
		original.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if stored != original {
		t.Fatal("canceled mutation modified the check")
	}
}
