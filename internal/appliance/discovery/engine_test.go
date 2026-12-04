package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func testEngine(t *testing.T) *Engine {
	t.Helper()

	engine, err := NewEngine(
		[]string{
			"192.168.1.0/24",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	return engine
}

func TestValidateNetwork(t *testing.T) {
	engine := testEngine(t)

	tests := []struct {
		network string
		wantErr error
	}{
		{"192.168.1.0/24", nil},
		{"192.168.1.128/25", nil},
		{"192.168.1.10/32", nil},

		{"192.168.1.10/24", ErrInvalidNetwork},
		{"192.168.0.0/23", ErrInvalidNetwork},
		{"8.8.8.0/24", ErrInvalidNetwork},
		{"127.0.0.0/24", ErrInvalidNetwork},
		{"169.254.0.0/24", ErrInvalidNetwork},
		{"224.0.0.0/24", ErrInvalidNetwork},
		{"::1/128", ErrInvalidNetwork},
		{"localhost", ErrInvalidNetwork},
		{"192.168.2.0/24", ErrNetworkDenied},
		{"10.0.0.0/24", ErrNetworkDenied},
	}

	for _, tt := range tests {
		t.Run(tt.network, func(t *testing.T) {
			_, err := engine.ValidateNetwork(
				tt.network,
			)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf(
					"expected %v, got %v",
					tt.wantErr,
					err,
				)
			}
		})
	}
}

func TestDiscoveryDefaultDeny(t *testing.T) {
	engine, err := NewEngine(nil)

	if err != nil {
		t.Fatal(err)
	}

	_, err = engine.Scan(
		t.Context(),
		"192.168.1.0/24",
	)

	if !errors.Is(err, ErrNetworkDenied) {
		t.Fatalf(
			"expected network denial, got %v",
			err,
		)
	}
}

func TestEnumerateHosts(t *testing.T) {
	tests := []struct {
		network string
		count   int
		first   string
		last    string
	}{
		{
			"192.168.1.0/24",
			254,
			"192.168.1.1",
			"192.168.1.254",
		},
		{
			"192.168.1.0/30",
			2,
			"192.168.1.1",
			"192.168.1.2",
		},
		{
			"192.168.1.10/31",
			2,
			"192.168.1.10",
			"192.168.1.11",
		},
		{
			"192.168.1.10/32",
			1,
			"192.168.1.10",
			"192.168.1.10",
		},
	}

	for _, tt := range tests {
		t.Run(tt.network, func(t *testing.T) {
			addresses := enumerateHosts(
				netip.MustParsePrefix(
					tt.network,
				),
			)

			if len(addresses) != tt.count {
				t.Fatalf(
					"expected %d addresses, got %d",
					tt.count,
					len(addresses),
				)
			}

			if addresses[0].String() != tt.first {
				t.Fatal("incorrect first address")
			}

			if addresses[len(addresses)-1].
				String() != tt.last {
				t.Fatal("incorrect last address")
			}
		})
	}
}

func TestScanObservedHost(t *testing.T) {
	engine := testEngine(t)

	engine.dial = func(
		_ context.Context,
		target netip.AddrPort,
	) (net.Conn, error) {
		switch target.Port() {
		case 443:
			client, server := net.Pipe()
			_ = server.Close()

			return client, nil

		case 22:
			return nil, outbound.ErrDialRefused

		default:
			return nil, context.DeadlineExceeded
		}
	}

	result, err := engine.Scan(
		t.Context(),
		"192.168.1.10/32",
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(result.Hosts) != 1 {
		t.Fatal("expected one host")
	}

	host := result.Hosts[0]

	if !host.Observed {
		t.Fatal("expected observed host")
	}

	if len(host.Ports) != len(discoveryPorts) {
		t.Fatal("incorrect probe count")
	}

	states := make(map[uint16]ProbeState)

	for _, port := range host.Ports {
		states[port.Port] = port.State
	}

	if states[443] != ProbeOpen {
		t.Fatal("expected open HTTPS port")
	}

	if states[22] != ProbeRefused {
		t.Fatal("expected refused SSH connection")
	}

	if states[80] != ProbeTimeoutState {
		t.Fatal("expected timeout")
	}
}

func TestScanNoResponse(t *testing.T) {
	engine := testEngine(t)

	engine.dial = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	}

	result, err := engine.Scan(
		t.Context(),
		"192.168.1.10/32",
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Hosts[0].Observed {
		t.Fatal(
			"timeout must not establish host presence",
		)
	}
}

func TestScanDestinationDenied(t *testing.T) {
	engine := testEngine(t)

	var attempts atomic.Int64

	engine.dial = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		attempts.Add(1)

		return nil, outbound.ErrDestinationDenied
	}

	result, err := engine.Scan(
		t.Context(),
		"192.168.1.10/32",
	)

	if err != nil {
		t.Fatal(err)
	}

	if attempts.Load() != 1 {
		t.Fatal(
			"probing continued after policy denial",
		)
	}

	host := result.Hosts[0]

	if host.Observed {
		t.Fatal("denied host cannot be observed")
	}

	if len(host.Ports) != 1 ||
		host.Ports[0].State != ProbePolicyDenied {
		t.Fatal("expected policy denial")
	}
}

func TestUnauthorizedScanDoesNotDial(t *testing.T) {
	engine := testEngine(t)

	var attempts atomic.Int64

	engine.dial = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		attempts.Add(1)

		return nil, outbound.ErrDialRefused
	}

	_, err := engine.Scan(
		t.Context(),
		"192.168.2.0/24",
	)

	if !errors.Is(err, ErrNetworkDenied) {
		t.Fatalf("unexpected error: %v", err)
	}

	if attempts.Load() != 0 {
		t.Fatal("unauthorized connection attempted")
	}
}

func TestScanCancellationAndBusy(t *testing.T) {
	engine := testEngine(t)

	started := make(chan struct{}, 1)
	finished := make(chan error, 1)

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

	ctx, cancel := context.WithCancel(
		t.Context(),
	)

	defer cancel()

	go func() {
		_, err := engine.Scan(
			ctx,
			"192.168.1.10/32",
		)

		finished <- err
	}()

	select {
	case <-started:
	case <-t.Context().Done():
		t.Fatal("scan did not start")
	}

	_, err := engine.Scan(
		t.Context(),
		"192.168.1.11/32",
	)

	if !errors.Is(err, ErrDiscoveryBusy) {
		t.Fatalf(
			"expected busy error, got %v",
			err,
		)
	}

	cancel()

	if err := <-finished; !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatalf(
			"expected cancellation, got %v",
			err,
		)
	}
}

func TestScanDeterministicOrder(t *testing.T) {
	engine := testEngine(t)

	engine.dial = func(
		context.Context,
		netip.AddrPort,
	) (net.Conn, error) {
		return nil, outbound.ErrDialRefused
	}

	result, err := engine.Scan(
		t.Context(),
		"192.168.1.0/24",
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(result.Hosts) != 254 {
		t.Fatal("expected 254 hosts")
	}

	expected := netip.MustParseAddr(
		"192.168.1.1",
	)

	for _, host := range result.Hosts {
		if host.Address != expected {
			t.Fatal(
				"results are not in address order",
			)
		}

		if !host.Observed {
			t.Fatal("expected TCP response")
		}

		expected = expected.Next()
	}
}
