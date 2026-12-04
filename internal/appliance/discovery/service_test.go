package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const testNetwork = "192.168.1.10/32"

func testRepository(
	t *testing.T,
) *Repository {
	t.Helper()

	db, err := database.Open(
		t.Context(),
		t.TempDir(),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	return NewRepository(db)
}

func testService(
	t *testing.T,
	engine *Engine,
	repository *Repository,
) *Service {
	t.Helper()

	service, err := NewService(
		t.Context(),
		repository,
		engine,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		ctx, cancel :=
			context.WithTimeout(
				context.Background(),
				StorageTimeout,
			)

		defer cancel()

		if err := service.Shutdown(
			ctx,
		); err != nil {
			t.Error(err)
		}
	})

	return service
}

func waitForJob(
	t *testing.T,
	service *Service,
	id string,
	state JobState,
) JobDetail {
	t.Helper()

	ctx, cancel :=
		context.WithTimeout(
			t.Context(),
			5*time.Second,
		)

	defer cancel()

	ticker := time.NewTicker(
		10 * time.Millisecond,
	)

	defer ticker.Stop()

	for {
		detail, err := service.Get(
			ctx,
			id,
		)

		if err != nil {
			t.Fatal(err)
		}

		if detail.State == state {
			return detail
		}

		if detail.State != JobRunning {
			t.Fatalf(
				"expected %s, got %s",
				state,
				detail.State,
			)
		}

		select {
		case <-ticker.C:

		case <-ctx.Done():
			t.Fatal("job did not finish")
		}
	}
}

func TestDiscoveryServiceCompletesJob(
	t *testing.T,
) {
	engine := testEngine(t)
	repository := testRepository(t)

	engine.dial = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		return nil, outbound.ErrDialRefused
	}

	service := testService(
		t,
		engine,
		repository,
	)

	job, err := service.Start(
		t.Context(),
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	if job.State != JobRunning {
		t.Fatal("expected running job")
	}

	detail := waitForJob(
		t,
		service,
		job.ID,
		JobCompleted,
	)

	if detail.CompletedAt == nil ||
		detail.Result == nil ||
		len(detail.Result.Hosts) != 1 {
		t.Fatal("missing completed result")
	}

	if !detail.Result.Hosts[0].Observed {
		t.Fatal("expected observed host")
	}

	jobs, err := service.List(
		t.Context(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(jobs) != 1 ||
		jobs[0].State != JobCompleted {
		t.Fatal("missing persisted job")
	}
}

func TestDiscoveryServiceCancellation(
	t *testing.T,
) {
	engine := testEngine(t)
	repository := testRepository(t)

	started := make(chan struct{}, 1)

	engine.dial = func(
		ctx context.Context,
		_ netip.AddrPort,
	) (net.Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}

		<-ctx.Done()

		return nil, ctx.Err()
	}

	service := testService(
		t,
		engine,
		repository,
	)

	requestCtx, cancel :=
		context.WithCancel(t.Context())

	defer cancel()

	job, err := service.Start(
		requestCtx,
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	// Cancelling the initiating HTTP request
	// must not cancel the discovery job.
	cancel()

	select {
	case <-started:

	case <-time.After(5 * time.Second):
		t.Fatal("job did not start")
	}

	_, err = service.Start(
		t.Context(),
		testNetwork,
	)

	if !errors.Is(err, ErrDiscoveryBusy) {
		t.Fatalf(
			"expected busy error, got %v",
			err,
		)
	}

	if err := service.Cancel(
		t.Context(),
		job.ID,
	); err != nil {
		t.Fatal(err)
	}

	detail := waitForJob(
		t,
		service,
		job.ID,
		JobCancelled,
	)

	if detail.Result != nil ||
		detail.CompletedAt == nil {
		t.Fatal("invalid cancelled job")
	}
}

func TestDiscoveryServiceRejectsUnauthorizedNetwork(
	t *testing.T,
) {
	service := testService(
		t,
		testEngine(t),
		testRepository(t),
	)

	_, err := service.Start(
		t.Context(),
		"192.168.2.0/24",
	)

	if !errors.Is(err, ErrNetworkDenied) {
		t.Fatalf(
			"expected denial, got %v",
			err,
		)
	}

	jobs, err := service.List(
		t.Context(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(jobs) != 0 {
		t.Fatal("unauthorized job persisted")
	}
}

func TestDiscoveryRestartRecovery(
	t *testing.T,
) {
	repository := testRepository(t)

	job, err := repository.Create(
		t.Context(),
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	service := testService(
		t,
		testEngine(t),
		repository,
	)

	detail, err := service.Get(
		t.Context(),
		job.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if detail.State != JobInterrupted ||
		detail.CompletedAt == nil ||
		detail.Result != nil {
		t.Fatal("running job was not recovered")
	}
}

func TestDiscoveryGracefulShutdown(
	t *testing.T,
) {
	engine := testEngine(t)

	engine.dial = func(
		ctx context.Context,
		_ netip.AddrPort,
	) (net.Conn, error) {
		<-ctx.Done()

		return nil, ctx.Err()
	}

	service := testService(
		t,
		engine,
		testRepository(t),
	)

	job, err := service.Start(
		t.Context(),
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		t.Context(),
		StorageTimeout,
	)

	defer cancel()

	if err := service.Shutdown(
		ctx,
	); err != nil {
		t.Fatal(err)
	}

	detail, err := service.Get(
		t.Context(),
		job.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if detail.State != JobInterrupted ||
		detail.Result != nil {
		t.Fatal("invalid shutdown result")
	}

	_, err = service.Start(
		t.Context(),
		testNetwork,
	)

	if !errors.Is(
		err,
		ErrServiceUnavailable,
	) {
		t.Fatal("closed service accepted a job")
	}
}

func TestDiscoveryJobRetention(
	t *testing.T,
) {
	repository := testRepository(t)

	var oldest string

	for i := 0; i < MaxStoredJobs+5; i++ {
		job, err := repository.Create(
			t.Context(),
			testNetwork,
		)

		if err != nil {
			t.Fatal(err)
		}

		if i == 0 {
			oldest = job.ID
		}

		if err := repository.Finish(
			t.Context(),
			job.ID,
			JobCancelled,
			FailureNone,
			nil,
		); err != nil {
			t.Fatal(err)
		}
	}

	jobs, err := repository.List(
		t.Context(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(jobs) != MaxStoredJobs {
		t.Fatalf(
			"expected %d jobs, got %d",
			MaxStoredJobs,
			len(jobs),
		)
	}

	_, err = repository.Get(
		t.Context(),
		oldest,
	)

	if !errors.Is(err, ErrJobNotFound) {
		t.Fatal("oldest job was not pruned")
	}
}

func TestDiscoveryRejectsInvalidSnapshot(
	t *testing.T,
) {
	repository := testRepository(t)

	job, err := repository.Create(
		t.Context(),
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	err = repository.Finish(
		t.Context(),
		job.ID,
		JobCompleted,
		FailureNone,
		&ScanResult{},
	)

	if !errors.Is(
		err,
		ErrInvalidScanResult,
	) {
		t.Fatalf(
			"expected invalid result, got %v",
			err,
		)
	}

	detail, err := repository.Get(
		t.Context(),
		job.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if detail.State != JobRunning ||
		detail.Result != nil {
		t.Fatal("invalid result was committed")
	}
}
