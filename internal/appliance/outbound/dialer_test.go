package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"
)

func testProtectedDialer(
	t *testing.T,
) ProtectedDialer {
	t.Helper()

	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
	})

	if err != nil {
		t.Fatal(err)
	}

	dialer := NewProtectedDialer(policy)

	dialer.loadInterfaces = testInterfaceLoader(
		"127.0.0.1/8",
		"192.168.1.5/24",
	)

	return dialer
}

func TestProtectedDialerRejectsDestinations(t *testing.T) {
	dialer := testProtectedDialer(t)

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		t.Fatal("prohibited destination reached network dialer")
		return nil, nil
	}

	tests := []struct {
		target string
		want   error
	}{
		{"192.168.1.10:0", ErrInvalidDialTarget},
		{"192.168.1.5:443", ErrDestinationDenied},
		{"192.168.1.0:443", ErrDestinationDenied},
		{"192.168.1.255:443", ErrDestinationDenied},
		{"192.168.2.10:443", ErrDestinationDenied},
		{"10.0.0.1:443", ErrDestinationDenied},
		{"127.0.0.1:443", ErrDestinationDenied},
		{"0.0.0.0:443", ErrDestinationDenied},
		{"169.254.169.254:80", ErrDestinationDenied},
		{"8.8.8.8:443", ErrDestinationDenied},
		{"224.0.0.1:443", ErrDestinationDenied},
		{"255.255.255.255:443", ErrDestinationDenied},
		{"[::1]:443", ErrDestinationDenied},
		{"[fd00::1]:443", ErrDestinationDenied},
		{
			"[::ffff:192.168.1.10]:443",
			ErrDestinationDenied,
		},
	}

	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			conn, err := dialer.DialTCP(
				context.Background(),
				netip.MustParseAddrPort(tc.target),
			)

			if conn != nil {
				_ = conn.Close()
				t.Fatal("prohibited connection returned")
			}

			if !errors.Is(err, tc.want) {
				t.Fatalf(
					"expected %v, got %v",
					tc.want, err,
				)
			}
		})
	}
}

func TestProtectedDialerDenyByDefault(t *testing.T) {
	dialer := NewProtectedDialer(
		DestinationPolicy{},
	)

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		t.Fatal("empty policy permitted network access")
		return nil, nil
	}

	conn, err := dialer.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrDestinationDenied) {
		t.Fatal("empty policy did not fail closed")
	}

	// An uninitialized dialer must also fail closed.
	var zero ProtectedDialer

	conn, err = zero.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrDestinationDenied) {
		t.Fatal("zero-value dialer did not fail closed")
	}
}

func TestProtectedDialerUsesExactDestination(t *testing.T) {
	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	calls := 0

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		calls++

		if network != "tcp4" {
			t.Fatalf("unexpected network: %s", network)
		}

		if address != "192.168.1.10:8443" {
			t.Fatalf("unexpected destination: %s", address)
		}

		deadline, ok := ctx.Deadline()

		if !ok {
			t.Fatal("connection deadline missing")
		}

		remaining := time.Until(deadline)

		if remaining <= 0 || remaining > MaxDialTimeout {
			t.Fatal("connection deadline not bounded")
		}

		return local, nil
	}

	conn, err := dialer.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:8443"),
	)

	if err != nil {
		t.Fatal(err)
	}

	defer conn.Close()

	if conn != local || calls != 1 {
		t.Fatal("incorrect connection result")
	}
}

func TestProtectedDialerPreservesEarlierDeadline(t *testing.T) {
	dialer := testProtectedDialer(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)

	defer cancel()

	parentDeadline, _ := ctx.Deadline()

	dialer.dial = func(
		dialCtx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		deadline, ok := dialCtx.Deadline()

		if !ok || !deadline.Equal(parentDeadline) {
			t.Fatal("parent deadline was extended")
		}

		return nil, syscall.ECONNREFUSED
	}

	_, err := dialer.DialTCP(
		ctx,
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if !errors.Is(err, ErrDialRefused) {
		t.Fatalf("unexpected dial result: %v", err)
	}
}

func TestProtectedDialerInterfaceFailure(t *testing.T) {
	dialer := testProtectedDialer(t)

	dialer.loadInterfaces = func() (
		[]netip.Prefix,
		error,
	) {
		return nil, errors.New(
			"synthetic local interface failure",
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

	conn, err := dialer.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrInterfaceStateUnavailable) {
		t.Fatal("interface failure did not fail closed")
	}
}

func TestProtectedDialerRefreshesAuthorization(t *testing.T) {
	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	interfaceCalls := 0
	dialCalls := 0

	dialer.loadInterfaces = func() (
		[]netip.Prefix,
		error,
	) {
		interfaceCalls++

		if interfaceCalls == 1 {
			return []netip.Prefix{
				netip.MustParsePrefix("192.168.1.5/24"),
			}, nil
		}

		// The target becomes an appliance-owned
		// address before the second connection.
		return []netip.Prefix{
			netip.MustParsePrefix("192.168.1.10/24"),
		}, nil
	}

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		dialCalls++
		return local, nil
	}

	target := netip.MustParseAddrPort(
		"192.168.1.10:443",
	)

	conn, err := dialer.DialTCP(
		context.Background(), target,
	)

	if err != nil {
		t.Fatal(err)
	}

	_ = conn.Close()

	conn, err = dialer.DialTCP(
		context.Background(), target,
	)

	if conn != nil ||
		!errors.Is(err, ErrDestinationDenied) {
		t.Fatal("changed interface state was ignored")
	}

	if interfaceCalls != 2 || dialCalls != 1 {
		t.Fatal("authorization was not refreshed")
	}
}

func TestProtectedDialerCanceledBeforeConnection(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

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
		t.Fatal("canceled execution initiated connection")
		return nil, nil
	}

	conn, err := dialer.DialTCP(
		ctx,
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("cancellation was not respected")
	}
}

func TestProtectedDialerCanceledDuringAuthorization(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	dialer.loadInterfaces = func() (
		[]netip.Prefix,
		error,
	) {
		cancel()

		return []netip.Prefix{
			netip.MustParsePrefix("192.168.1.5/24"),
		}, nil
	}

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		t.Fatal("canceled authorization initiated connection")
		return nil, nil
	}

	conn, err := dialer.DialTCP(
		ctx,
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("authorization cancellation was ignored")
	}
}

func assertDialerConnectionClosed(
	t *testing.T,
	remote net.Conn,
) {
	t.Helper()

	err := remote.SetReadDeadline(
		time.Now().Add(time.Second),
	)

	if err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}

	var buffer [1]byte

	_, err = remote.Read(buffer[:])

	if !errors.Is(err, io.EOF) {
		t.Fatalf("connection was not closed: %v", err)
	}
}

func TestProtectedDialerClosesCanceledConnection(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		cancel()
		return local, nil
	}

	conn, err := dialer.DialTCP(
		ctx,
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled connection was returned")
	}

	assertDialerConnectionClosed(t, remote)
}

func TestProtectedDialerClosesFailedConnection(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		return local, syscall.ECONNREFUSED
	}

	conn, err := dialer.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrDialRefused) {
		t.Fatal("failed connection was returned")
	}

	assertDialerConnectionClosed(t, remote)
}

func TestProtectedDialerRejectsMissingConnection(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	dialer.dial = func(
		context.Context,
		string,
		string,
	) (net.Conn, error) {
		return nil, nil
	}

	conn, err := dialer.DialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrDialInternalFailure) {
		t.Fatal("missing connection was treated as success")
	}
}

func TestNormalizeDialError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"nil", nil, nil},
		{
			"canceled",
			context.Canceled,
			context.Canceled,
		},
		{
			"deadline",
			context.DeadlineExceeded,
			context.DeadlineExceeded,
		},
		{
			"refused",
			syscall.ECONNREFUSED,
			ErrDialRefused,
		},
		{
			"timeout",
			syscall.ETIMEDOUT,
			context.DeadlineExceeded,
		},
		{
			"network unreachable",
			syscall.ENETUNREACH,
			ErrDialNetworkFailure,
		},
		{
			"host unreachable",
			syscall.EHOSTUNREACH,
			ErrDialNetworkFailure,
		},
		{
			"network down",
			syscall.ENETDOWN,
			ErrDialNetworkFailure,
		},
		{
			"connection reset",
			syscall.ECONNRESET,
			ErrDialNetworkFailure,
		},
		{
			"local resource exhaustion",
			syscall.EMFILE,
			ErrDialInternalFailure,
		},
		{
			"local permission failure",
			syscall.EACCES,
			ErrDialInternalFailure,
		},
		{
			"unexpected error",
			errors.New("sensitive internal diagnostic"),
			ErrDialInternalFailure,
		},
		{
			"temporary resource exhaustion",
			syscall.EAGAIN,
			ErrDialInternalFailure,
		},
		{
			"socket buffer exhaustion",
			syscall.ENOBUFS,
			ErrDialInternalFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeDialError(tc.err)

			if got != tc.want {
				t.Fatalf(
					"expected %v, got %v",
					tc.want, got,
				)
			}
		})
	}
}

func TestNormalizeDialErrorWrapped(t *testing.T) {
	raw := &net.OpError{
		Op:  "dial",
		Net: "tcp4",
		Addr: &net.TCPAddr{
			IP:   net.IPv4(192, 168, 1, 10),
			Port: 443,
		},
		Err: fmt.Errorf(
			"sensitive diagnostic: %w",
			syscall.ECONNREFUSED,
		),
	}

	got := NormalizeDialError(raw)

	if got != ErrDialRefused {
		t.Fatalf("incorrect normalized error: %v", got)
	}

	if got.Error() != "outbound connection refused" {
		t.Fatal("raw diagnostic was exposed")
	}
}

func TestDialTCPWithDependencies(t *testing.T) {
	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	target := netip.MustParseAddrPort(
		"192.168.1.10:8006",
	)

	interfaceCalls := 0
	dialCalls := 0

	loadInterfaces := func() (
		[]netip.Prefix,
		error,
	) {
		interfaceCalls++

		return []netip.Prefix{
			netip.MustParsePrefix(
				"127.0.0.1/8",
			),

			netip.MustParsePrefix(
				"192.168.1.5/24",
			),
		}, nil
	}

	dial := func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		dialCalls++

		if network != "tcp4" ||
			address != target.String() {
			t.Fatal("unexpected connection destination")
		}

		deadline, ok := ctx.Deadline()

		if !ok {
			t.Fatal("connection deadline missing")
		}

		if remaining := time.Until(deadline); remaining <= 0 ||
			remaining > MaxDialTimeout {
			t.Fatal("invalid connection deadline")
		}

		return local, nil
	}

	// The dependency seam must not bypass
	// destination authorization.
	conn, err := DialTCPWithDependencies(
		context.Background(),
		DestinationPolicy{},
		target,
		loadInterfaces,
		dial,
	)

	if conn != nil ||
		!errors.Is(err, ErrDestinationDenied) {
		t.Fatal("empty policy did not deny connection")
	}

	if interfaceCalls != 0 || dialCalls != 0 {
		t.Fatal("denied destination reached dependencies")
	}

	// A permitted destination must pass
	// through the same protected connection
	// establishment implementation.
	conn, err = DialTCPWithDependencies(
		context.Background(),
		dialer.policy,
		target,
		loadInterfaces,
		dial,
	)

	if err != nil {
		t.Fatal(err)
	}

	if conn != local {
		t.Fatal("incorrect connection returned")
	}

	_ = conn.Close()

	if interfaceCalls != 1 || dialCalls != 1 {
		t.Fatal("incorrect connection dependency usage")
	}
}

func TestDialTCPWithDependenciesRejectsMissingDialer(
	t *testing.T,
) {
	dialer := testProtectedDialer(t)

	conn, err := DialTCPWithDependencies(
		context.Background(),
		dialer.policy,

		netip.MustParseAddrPort(
			"192.168.1.10:8006",
		),

		dialer.loadInterfaces,
		nil,
	)

	if conn != nil ||
		!errors.Is(err, ErrDialInternalFailure) {
		t.Fatal("missing dialer did not fail closed")
	}
}
