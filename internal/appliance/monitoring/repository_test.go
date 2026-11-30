package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

const missingCheckID = "00000000-0000-4000-8000-000000000099"

var repositoryTestTime = time.UnixMilli(
	1800000000000,
).UTC()

func openMonitoringTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := database.Open(
		context.Background(),
		t.TempDir(),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		db.Close()
	})

	return db
}

func testMonitoringRepository(
	t *testing.T,
) (*Repository, *sql.DB) {
	t.Helper()

	db := openMonitoringTestDB(t)
	repo := NewRepository(db)

	repo.now = func() time.Time {
		return repositoryTestTime
	}

	return repo, db
}

func assertCheckCount(
	t *testing.T,
	db *sql.DB,
	expected int,
) {
	t.Helper()

	var count int

	err := db.QueryRow(
		"SELECT COUNT(*) FROM monitoring_checks",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != expected {
		t.Fatalf(
			"expected %d checks, got %d",
			expected,
			count,
		)
	}
}

func TestGenerateMonitoringID(t *testing.T) {
	seen := make(map[string]bool)

	for i := 0; i < 256; i++ {
		id, err := generateID()

		if err != nil {
			t.Fatal(err)
		}

		if !ValidCheckID(id) {
			t.Fatal("generated invalid identity")
		}

		if seen[id] {
			t.Fatal("duplicate generated identity")
		}

		seen[id] = true
	}
}

func TestRepositoryCreateAndGet(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	for _, kind := range []CheckType{
		TypeTCP,
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			cfg := testCheckConfig(kind)

			if kind == TypeHTTPS {
				cfg.ServerName = "nas.home.arpa"
				cfg.Path = "/health"
				cfg.Port = 8443
				cfg.Enabled = true
			}

			created, err := repo.Create(ctx, cfg)

			if err != nil {
				t.Fatal(err)
			}

			if !ValidCheckID(created.ID) {
				t.Fatal("invalid generated identity")
			}

			if created.Revision != 1 {
				t.Fatal("incorrect initial revision")
			}

			if created.Config != cfg {
				t.Fatal("configuration changed during creation")
			}

			if !created.CreatedAt.Equal(repositoryTestTime) ||
				!created.UpdatedAt.Equal(repositoryTestTime) {
				t.Fatal("incorrect creation timestamps")
			}

			stored, err := repo.Get(ctx, created.ID)

			if err != nil {
				t.Fatal(err)
			}

			if stored != created {
				t.Fatal("stored configuration differs")
			}
		})
	}

	assertCheckCount(t, db, 3)
}

func TestRepositoryRejectsInvalidConfiguration(
	t *testing.T,
) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	cfg := testCheckConfig(TypeTCP)
	cfg.Address = netip.MustParseAddr("127.0.0.1")

	created, err := repo.Create(ctx, cfg)

	if !errors.Is(err, ErrInvalidCheckConfig) {
		t.Fatal("invalid configuration accepted")
	}

	if created != (Check{}) {
		t.Fatal("failed creation returned a check")
	}

	assertCheckCount(t, db, 0)
}

func TestRepositoryGetInvalidIdentity(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	for _, id := range []string{
		"",
		"invalid",
		"00000000-0000-1000-8000-000000000001",
		"00000000-0000-4000-0000-000000000001",
		"AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA",
	} {
		_, err := repo.Get(ctx, id)

		if !errors.Is(err, ErrInvalidCheckID) {
			t.Fatal("invalid identity accepted")
		}
	}
}

func TestRepositoryGetMissingCheck(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	_, err := repo.Get(
		context.Background(),
		missingCheckID,
	)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatal("incorrect missing check error")
	}
}

func TestRepositoryListEmpty(t *testing.T) {
	repo, _ := testMonitoringRepository(t)

	checks, err := repo.List(context.Background())

	if err != nil {
		t.Fatal(err)
	}

	if checks == nil || len(checks) != 0 {
		t.Fatal("expected nonnil empty check list")
	}
}

func TestRepositoryListOrdering(t *testing.T) {
	ctx := context.Background()
	repo, _ := testMonitoringRepository(t)

	cfg := testCheckConfig(TypeTCP)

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

	checks, err := repo.List(ctx)

	if err != nil {
		t.Fatal(err)
	}

	if len(checks) != 3 {
		t.Fatal("incorrect check count")
	}

	if first.ID > second.ID {
		first, second = second, first
	}

	expected := []Check{
		first,
		second,
		third,
	}

	for i := range expected {
		if checks[i] != expected[i] {
			t.Fatal("incorrect deterministic ordering")
		}
	}
}

func TestRepositoryCapacity(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	cfg := testCheckConfig(TypeTCP)

	for i := 0; i < MaxChecks; i++ {
		cfg.Name = fmt.Sprintf("Check %d", i)

		if _, err := repo.Create(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}

	created, err := repo.Create(ctx, cfg)

	if !errors.Is(err, ErrCheckLimit) {
		t.Fatal("check capacity was not enforced")
	}

	if created != (Check{}) {
		t.Fatal("capacity failure returned a check")
	}

	assertCheckCount(t, db, MaxChecks)

	checks, err := repo.List(ctx)

	if err != nil {
		t.Fatal(err)
	}

	if len(checks) != MaxChecks {
		t.Fatal("incorrect bounded list size")
	}
}

func TestRepositoryConcurrentCapacity(t *testing.T) {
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

	cfg := testCheckConfig(TypeTCP)

	for i := 0; i < MaxChecks-1; i++ {
		if _, err := first.Create(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}

	// Separate database handles compete for the
	// final available configuration slot.
	start := make(chan struct{})
	results := make(chan error, 2)

	for _, repo := range []*Repository{
		first,
		second,
	} {
		go func(repo *Repository) {
			<-start

			_, err := repo.Create(ctx, cfg)
			results <- err
		}(repo)
	}

	close(start)

	successes := 0
	capacityFailures := 0

	for i := 0; i < 2; i++ {
		err := <-results

		switch {
		case err == nil:
			successes++

		case errors.Is(err, ErrCheckLimit):
			capacityFailures++

		default:
			t.Errorf("unexpected creation failure: %v", err)
		}
	}

	if successes != 1 || capacityFailures != 1 {
		t.Fatalf(
			"expected one success and one capacity failure; got %d and %d",
			successes,
			capacityFailures,
		)
	}

	assertCheckCount(t, firstDB, MaxChecks)
}

func TestRepositoryRejectsInvalidClock(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	for _, value := range []time.Time{
		time.Time{},
		time.UnixMilli(0),
		time.Date(
			10000, 1, 1, 0, 0, 0, 0,
			time.UTC,
		),
	} {
		repo.now = func() time.Time {
			return value
		}

		created, err := repo.Create(
			ctx,
			testCheckConfig(TypeTCP),
		)

		if !errors.Is(err, ErrInvalidClock) {
			t.Fatal("invalid clock accepted")
		}

		if created != (Check{}) {
			t.Fatal("invalid clock returned a check")
		}
	}

	assertCheckCount(t, db, 0)
}

func TestRepositoryRejectsInvalidStoredConfiguration(
	t *testing.T,
) {
	ctx := context.Background()

	tests := []struct {
		name  string
		field string
		value any
	}{
		{"public address", "address", "8.8.8.8"},
		{"loopback address", "address", "127.0.0.1"},
		{"malformed address", "address", "192.168.1.999"},
		{"noncanonical address", "address", "192.168.1.010"},
		{"invalid path", "path", "/../health"},
		{"query string", "path", "/health?secret=value"},
		{"invalid server name", "server_name", "*.home.arpa"},
		{"invalid display name", "name", "NAS\u202Ehost"},
		{"invalid timestamp", "updated_at", int64(253402300800000)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := testMonitoringRepository(t)

			cfg := testCheckConfig(TypeHTTPS)

			check, err := repo.Create(ctx, cfg)

			if err != nil {
				t.Fatal(err)
			}

			// These values satisfy the coarse database
			// constraints but violate Go validation.
			_, err = db.ExecContext(
				ctx,
				"UPDATE monitoring_checks SET "+
					tc.field+" = ? WHERE id = ?",
				tc.value,
				check.ID,
			)

			if err != nil {
				t.Fatal(err)
			}

			stored, err := repo.Get(ctx, check.ID)

			if !errors.Is(err, ErrInvalidStoredCheck) {
				t.Fatal("invalid stored configuration accepted")
			}

			if stored != (Check{}) {
				t.Fatal("invalid stored check returned")
			}

			checks, err := repo.List(ctx)

			if !errors.Is(err, ErrInvalidStoredCheck) {
				t.Fatal("invalid stored list accepted")
			}

			if checks != nil {
				t.Fatal("partial check list returned")
			}
		})
	}
}

func TestRepositoryCreationRollback(t *testing.T) {
	ctx := context.Background()
	repo, db := testMonitoringRepository(t)

	tx, err := db.BeginTx(ctx, nil)

	if err != nil {
		t.Fatal(err)
	}

	defer tx.Rollback()

	check, err := repo.createTx(
		ctx,
		tx,
		testCheckConfig(TypeTCP),
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	_, err = repo.Get(ctx, check.ID)

	if !errors.Is(err, ErrCheckNotFound) {
		t.Fatal("rolled-back check remains accessible")
	}

	assertCheckCount(t, db, 0)
}

func TestRepositoryCreationCancellation(t *testing.T) {
	repo, db := testMonitoringRepository(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	created, err := repo.Create(
		ctx,
		testCheckConfig(TypeTCP),
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled creation did not fail")
	}

	if created != (Check{}) {
		t.Fatal("canceled creation returned a check")
	}

	assertCheckCount(t, db, 0)
}

func TestRepositoryPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	repo := NewRepository(db)

	cfg := testCheckConfig(TypeHTTPS)
	cfg.Path = "/health"
	cfg.ServerName = "nas.home.arpa"

	created, err := repo.Create(ctx, cfg)

	if err != nil {
		t.Fatal(err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	defer reopened.Close()

	stored, err := NewRepository(reopened).Get(
		ctx,
		created.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if stored != created {
		t.Fatal("configuration changed across restart")
	}
}
