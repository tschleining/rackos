package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestDiscoveryAdministrativeAuthorization(
	t *testing.T,
) {
	engine := testEngine(t)
	repository := testRepository(t)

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
		repository,
	)

	administrators := admin.NewRepository(
		repository.db,
	)

	sessions := session.NewRepository(
		repository.db,
	)

	account, err := administrators.CreateInitial(
		t.Context(),
		"admin",
		admin.PasswordDigest{
			Scheme: admin.PasswordScheme,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	issued, err := sessions.Issue(
		t.Context(),
		account,
	)

	if err != nil {
		t.Fatal(err)
	}

	administrative := NewAdministrativeService(
		service,
		sessions,
	)

	// Reject invalid persistent session credentials.
	_, err = administrative.Start(
		t.Context(),
		"invalid",
		issued.Session,
		testNetwork,
	)

	if !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf(
			"expected invalid session, got %v",
			err,
		)
	}

	jobs, err := administrative.List(
		t.Context(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(jobs) != 0 {
		t.Fatal("unauthorized job persisted")
	}

	// An authorization failure must not
	// fault the discovery service.
	job, err := administrative.Start(
		t.Context(),
		issued.Token(),
		issued.Session,
		testNetwork,
	)

	if err != nil {
		t.Fatal(err)
	}

	err = administrative.Cancel(
		t.Context(),
		"invalid",
		issued.Session,
		job.ID,
	)

	if !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf(
			"expected invalid session, got %v",
			err,
		)
	}

	detail, err := administrative.Get(
		t.Context(),
		job.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if detail.State != JobRunning {
		t.Fatal("unauthorized cancellation")
	}

	err = administrative.Cancel(
		t.Context(),
		issued.Token(),
		issued.Session,
		job.ID,
	)

	if err != nil {
		t.Fatal(err)
	}

	waitForJob(
		t,
		service,
		job.ID,
		JobCancelled,
	)

	current, err := sessions.Validate(
		t.Context(),
		issued.Token(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if current != issued.Session {
		t.Fatal(
			"discovery mutation renewed session activity",
		)
	}
}
