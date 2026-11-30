package monitoring

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

func testTCPExecutionCheck(t *testing.T) Check {
	t.Helper()

	id, err := generateID()

	if err != nil {
		t.Fatal(err)
	}

	cfg := testCheckConfig(TypeTCP)
	cfg.Enabled = true

	timestamp := time.Now().UTC().
		Truncate(time.Millisecond).
		Add(-time.Minute)

	return Check{
		ID:        id,
		Revision:  1,
		Config:    cfg,
		CreatedAt: timestamp,
		UpdatedAt: timestamp,
	}
}

func TestNetworkExecutorTCPSuccess(t *testing.T) {
	check := testTCPExecutionCheck(t)

	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	if err := local.SetWriteDeadline(
		time.Now().Add(time.Second),
	); err != nil {
		t.Fatal(err)
	}

	calls := 0

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		calls++

		expected := netip.AddrPortFrom(
			check.Config.Address,
			check.Config.Port,
		).String()

		if network != "tcp4" || address != expected {
			t.Fatal("incorrect TCP destination")
		}

		deadline, ok := ctx.Deadline()

		if !ok ||
			time.Until(deadline) > check.Config.Timeout {
			t.Fatal("execution timeout was not enforced")
		}

		return local, nil
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if calls != 1 {
		t.Fatal("incorrect connection attempt count")
	}

	if err := result.validateForCheck(check); err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultSuccess ||
		result.HTTPStatus != 0 {
		t.Fatal("incorrect TCP success classification")
	}

	if result.StartedAt.Before(check.UpdatedAt) ||
		result.CompletedAt.Before(result.StartedAt) ||
		result.Duration < 0 {
		t.Fatal("incorrect execution timestamps")
	}

	// The executor must close its connection without
	// sending any application payload.
	assertDialerConnectionClosed(t, remote)
}

func TestNetworkExecutorTCPFailureClassifications(
	t *testing.T,
) {
	tests := []struct {
		name string
		err  error
		want ResultClassification
	}{
		{
			"connection refused",
			syscall.ECONNREFUSED,
			ResultConnectionRefused,
		},
		{
			"connection timeout",
			syscall.ETIMEDOUT,
			ResultTimeout,
		},
		{
			"network unreachable",
			syscall.ENETUNREACH,
			ResultNetworkFailure,
		},
		{
			"host unreachable",
			syscall.EHOSTUNREACH,
			ResultNetworkFailure,
		},
		{
			"connection reset",
			syscall.ECONNRESET,
			ResultNetworkFailure,
		},
		{
			"file descriptor exhaustion",
			syscall.EMFILE,
			ResultInternalFailure,
		},
		{
			"temporary resource exhaustion",
			syscall.EAGAIN,
			ResultInternalFailure,
		},
		{
			"socket buffer exhaustion",
			syscall.ENOBUFS,
			ResultInternalFailure,
		},
		{
			"unexpected internal failure",
			errors.New("sensitive internal diagnostic"),
			ResultInternalFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testTCPExecutionCheck(t)
			dialer := testProtectedDialer(t)

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				return nil, tc.err
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				context.Background(),
				check,
			)

			if err != nil {
				t.Fatal(err)
			}

			if err := result.validateForCheck(check); err != nil {
				t.Fatal(err)
			}

			if result.Classification != tc.want ||
				result.HTTPStatus != 0 {
				t.Fatalf(
					"expected %s, got %s",
					tc.want,
					result.Classification,
				)
			}
		})
	}
}

func TestNetworkExecutorTCPPolicyDenied(t *testing.T) {
	check := testTCPExecutionCheck(t)

	executor := NewNetworkExecutor(
		DestinationPolicy{},
	)

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultPolicyDenied {
		t.Fatal("empty policy did not reject execution")
	}

	if err := result.validateForCheck(check); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkExecutorTCPInterfaceFailure(t *testing.T) {
	check := testTCPExecutionCheck(t)

	dialer := testProtectedDialer(t)

	dialer.loadInterfaces = func() (
		[]netip.Prefix,
		error,
	) {
		return nil, errors.New(
			"synthetic interface enumeration failure",
		)
	}

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		t.Fatal("interface failure permitted connection")
		return nil, nil
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultInternalFailure {
		t.Fatal("interface failure established target failure")
	}
}

func TestNetworkExecutorRejectsInvalidChecks(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Check)
		want   error
	}{
		{
			"disabled check",
			func(c *Check) {
				c.Config.Enabled = false
			},
			ErrCheckDisabled,
		},
		{
			"invalid identity",
			func(c *Check) {
				c.ID = "invalid"
			},
			ErrInvalidExecutionCheck,
		},
		{
			"invalid revision",
			func(c *Check) {
				c.Revision = 0
			},
			ErrInvalidExecutionCheck,
		},
		{
			"invalid configuration",
			func(c *Check) {
				c.Config.Port = 0
			},
			ErrInvalidCheckConfig,
		},
		{
			"missing creation timestamp",
			func(c *Check) {
				c.CreatedAt = time.Time{}
			},
			ErrInvalidExecutionCheck,
		},
		{
			"reversed configuration timestamps",
			func(c *Check) {
				c.UpdatedAt = c.CreatedAt.Add(-time.Second)
			},
			ErrInvalidExecutionCheck,
		},
		{
			"future configuration timestamp",
			func(c *Check) {
				c.UpdatedAt = time.Now().UTC().
					Truncate(time.Millisecond).
					Add(time.Hour)
			},
			ErrInvalidClock,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testTCPExecutionCheck(t)
			tc.mutate(&check)

			dialer := testProtectedDialer(t)

			dialer.loadInterfaces = func() (
				[]netip.Prefix,
				error,
			) {
				t.Fatal("invalid execution enumerated interfaces")
				return nil, nil
			}

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				t.Fatal("invalid execution attempted connection")
				return nil, nil
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				context.Background(),
				check,
			)

			if !errors.Is(err, tc.want) {
				t.Fatalf(
					"expected %v, got %v",
					tc.want, err,
				)
			}

			if result != (ExecutionResult{}) {
				t.Fatal("rejected execution returned a result")
			}
		})
	}
}

func TestNetworkExecutorTCPConfiguredTimeout(t *testing.T) {
	check := testTCPExecutionCheck(t)
	check.Config.Timeout = MinTimeout

	dialer := testProtectedDialer(t)

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultTimeout {
		t.Fatal("configured timeout was not classified")
	}

	if result.Duration < MinTimeout-time.Millisecond {
		t.Fatal("execution completed before configured timeout")
	}

	if err := result.validateForCheck(check); err != nil {
		t.Fatal(err)
	}
}

func TestNetworkExecutorTCPParentDeadline(t *testing.T) {
	check := testTCPExecutionCheck(t)

	dialer := testProtectedDialer(t)

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		50*time.Millisecond,
	)

	defer cancel()

	result, err := executor.Execute(ctx, check)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("incorrect parent deadline error: %v", err)
	}

	if result != (ExecutionResult{}) {
		t.Fatal("parent deadline produced a target result")
	}
}

func TestNetworkExecutorCanceledBeforeExecution(
	t *testing.T,
) {
	check := testTCPExecutionCheck(t)

	dialer := testProtectedDialer(t)

	dialer.loadInterfaces = func() (
		[]netip.Prefix,
		error,
	) {
		t.Fatal("canceled execution enumerated interfaces")
		return nil, nil
	}

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		t.Fatal("canceled execution attempted connection")
		return nil, nil
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	result, err := executor.Execute(ctx, check)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("incorrect cancellation error: %v", err)
	}

	if result != (ExecutionResult{}) {
		t.Fatal("canceled execution returned a result")
	}
}

func TestNetworkExecutorCanceledDuringConnection(
	t *testing.T,
) {
	check := testTCPExecutionCheck(t)

	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		cancel()
		return local, nil
	}

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	result, err := executor.Execute(ctx, check)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("incorrect cancellation error: %v", err)
	}

	if result != (ExecutionResult{}) {
		t.Fatal("canceled execution returned a result")
	}

	assertDialerConnectionClosed(t, remote)
}
