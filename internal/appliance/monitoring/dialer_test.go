package monitoring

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

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func testProtectedDialer(
	t *testing.T,
) protectedDialer {
	t.Helper()

	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
	})

	if err != nil {
		t.Fatal(err)
	}

	dialer := newProtectedDialer(policy)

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
			conn, err := dialer.dialTCP(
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
	dialer := newProtectedDialer(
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

	conn, err := dialer.dialTCP(
		context.Background(),
		netip.MustParseAddrPort("192.168.1.10:443"),
	)

	if conn != nil ||
		!errors.Is(err, ErrDestinationDenied) {
		t.Fatal("empty policy did not fail closed")
	}

	// An uninitialized dialer must also fail closed.
	var zero protectedDialer

	conn, err = zero.dialTCP(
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

		if remaining <= 0 || remaining > MaxTimeout {
			t.Fatal("connection deadline not bounded")
		}

		return local, nil
	}

	conn, err := dialer.dialTCP(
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

	_, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
		context.Background(), target,
	)

	if err != nil {
		t.Fatal(err)
	}

	_ = conn.Close()

	conn, err = dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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

	conn, err := dialer.dialTCP(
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
			got := normalizeDialError(tc.err)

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

	got := normalizeDialError(raw)

	if got != ErrDialRefused {
		t.Fatalf("incorrect normalized error: %v", got)
	}

	if got.Error() != "monitoring connection refused" {
		t.Fatal("raw diagnostic was exposed")
	}
}

func TestSharedDialErrorCompatibility(t *testing.T) {
	tests := []struct {
		name   string
		shared error
		want   error
	}{
		{
			"nil",
			nil,
			nil,
		},
		{
			"cancelled",
			context.Canceled,
			context.Canceled,
		},
		{
			"deadline exceeded",
			context.DeadlineExceeded,
			context.DeadlineExceeded,
		},
		{
			"invalid target",
			outbound.ErrInvalidDialTarget,
			ErrInvalidDialTarget,
		},
		{
			"destination denied",
			outbound.ErrDestinationDenied,
			ErrDestinationDenied,
		},
		{
			"interface unavailable",
			outbound.ErrInterfaceStateUnavailable,
			ErrInterfaceStateUnavailable,
		},
		{
			"connection refused",
			outbound.ErrDialRefused,
			ErrDialRefused,
		},
		{
			"network failure",
			outbound.ErrDialNetworkFailure,
			ErrDialNetworkFailure,
		},
		{
			"internal failure",
			outbound.ErrDialInternalFailure,
			ErrDialInternalFailure,
		},
		{
			"unexpected diagnostic",
			errors.New("synthetic sensitive diagnostic"),
			ErrDialInternalFailure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeSharedDialError(
				tt.shared,
			)

			if got != tt.want {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					got,
				)
			}
		})
	}
}

func TestSharedDialTimeoutCompatibility(t *testing.T) {
	if outbound.MaxDialTimeout != MaxTimeout {
		t.Fatal(
			"shared dialer changed monitoring connection timeout",
		)
	}
}

func TestSharedDialErrorSanitization(t *testing.T) {
	raw := fmt.Errorf(
		"synthetic sensitive network diagnostic: %w",
		outbound.ErrDialRefused,
	)

	err := normalizeSharedDialError(raw)

	if err != ErrDialRefused {
		t.Fatal("monitoring error identity changed")
	}

	if err.Error() != "monitoring connection refused" {
		t.Fatal("raw network diagnostic was exposed")
	}
}
