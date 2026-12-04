package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const (
	MaxConcurrentHosts = 16
	ProbeTimeout       = 750 * time.Millisecond
	MaxScanDuration    = 2 * time.Minute
	MinPrefixBits      = 24
)

var (
	ErrInvalidNetwork = errors.New(
		"invalid discovery network",
	)

	ErrNetworkDenied = errors.New(
		"discovery network is not authorized",
	)

	ErrDiscoveryBusy = errors.New(
		"discovery job already running",
	)
)

var discoveryPorts = [...]uint16{
	22,
	80,
	443,
	445,
	3389,
	8006,
}

type ProbeState string

const (
	ProbeOpen           ProbeState = "open"
	ProbeRefused        ProbeState = "refused"
	ProbeTimeoutState   ProbeState = "timeout"
	ProbeNetworkFailure ProbeState = "network_failure"
	ProbePolicyDenied   ProbeState = "policy_denied"
	ProbeInternalError  ProbeState = "internal_failure"
)

type PortResult struct {
	Port  uint16
	State ProbeState
}

type HostResult struct {
	Address  netip.Addr
	Observed bool
	Ports    []PortResult
}

type ScanResult struct {
	Network     netip.Prefix
	StartedAt   time.Time
	CompletedAt time.Time
	Hosts       []HostResult
}

type dialFunc func(
	context.Context,
	netip.AddrPort,
) (net.Conn, error)

// Engine performs bounded TCP discovery against
// explicitly authorized private IPv4 networks.
type Engine struct {
	allowed []netip.Prefix
	dial    dialFunc
	active  chan struct{}
}

func NewEngine(
	allowedNetworks []string,
) (*Engine, error) {
	policy, err := outbound.NewDestinationPolicy(
		allowedNetworks,
	)

	if err != nil {
		return nil, err
	}

	allowed := make(
		[]netip.Prefix,
		0,
		len(allowedNetworks),
	)

	for _, value := range allowedNetworks {
		allowed = append(
			allowed,
			netip.MustParsePrefix(value),
		)
	}

	dialer := outbound.NewProtectedDialer(
		policy,
	)

	return &Engine{
		allowed: allowed,
		dial:    dialer.DialTCP,
		active:  make(chan struct{}, 1),
	}, nil
}

// ValidateNetwork requires an entire requested
// network to be contained in an authorized prefix.
func (e *Engine) ValidateNetwork(
	value string,
) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)

	if err != nil ||
		!prefix.Addr().Is4() ||
		!prefix.Addr().IsPrivate() ||
		prefix.Bits() < MinPrefixBits ||
		prefix != prefix.Masked() ||
		prefix.String() != value {
		return netip.Prefix{}, ErrInvalidNetwork
	}

	for _, allowed := range e.allowed {
		if prefix.Bits() >= allowed.Bits() &&
			allowed.Contains(prefix.Addr()) {
			return prefix, nil
		}
	}

	return netip.Prefix{}, ErrNetworkDenied
}

// enumerateHosts excludes conventional network
// and broadcast addresses. /31 and /32 prefixes
// retain their point-to-point and host semantics.
func enumerateHosts(
	prefix netip.Prefix,
) []netip.Addr {
	count := 1 << uint(
		32-prefix.Bits(),
	)

	addresses := make(
		[]netip.Addr,
		0,
		count,
	)

	address := prefix.Addr()

	for i := 0; i < count; i++ {
		if prefix.Bits() >= 31 ||
			(i != 0 && i != count-1) {
			addresses = append(
				addresses,
				address,
			)
		}

		address = address.Next()
	}

	return addresses
}

func classifyProbe(
	err error,
) ProbeState {
	switch {
	case err == nil:
		return ProbeOpen

	case errors.Is(
		err,
		outbound.ErrDialRefused,
	):
		return ProbeRefused

	case errors.Is(
		err,
		context.DeadlineExceeded,
	):
		return ProbeTimeoutState

	case errors.Is(
		err,
		outbound.ErrDestinationDenied,
	):
		return ProbePolicyDenied

	case errors.Is(
		err,
		outbound.ErrDialNetworkFailure,
	):
		return ProbeNetworkFailure

	default:
		return ProbeInternalError
	}
}

func (e *Engine) probeHost(
	ctx context.Context,
	address netip.Addr,
) HostResult {
	result := HostResult{
		Address: address,
		Ports: make(
			[]PortResult,
			0,
			len(discoveryPorts),
		),
	}

	for _, port := range discoveryPorts {
		if ctx.Err() != nil {
			break
		}

		probeCtx, cancel := context.WithTimeout(
			ctx,
			ProbeTimeout,
		)

		connection, err := e.dial(
			probeCtx,
			netip.AddrPortFrom(
				address,
				port,
			),
		)

		if connection != nil {
			_ = connection.Close()
		} else if err == nil {
			err = outbound.ErrDialInternalFailure
		}

		cancel()

		if ctx.Err() != nil {
			break
		}

		state := classifyProbe(err)

		result.Ports = append(
			result.Ports,
			PortResult{
				Port:  port,
				State: state,
			},
		)

		// A successful or refused connection
		// provides evidence of a TCP response.
		// It does not establish device identity.
		if state == ProbeOpen ||
			state == ProbeRefused {
			result.Observed = true
		}

		// Stop probing this destination if
		// authorization or internal state fails.
		if state == ProbePolicyDenied ||
			state == ProbeInternalError {
			break
		}
	}

	return result
}

func (e *Engine) Scan(
	ctx context.Context,
	network string,
) (ScanResult, error) {
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}

	prefix, err := e.ValidateNetwork(
		network,
	)

	if err != nil {
		return ScanResult{}, err
	}

	// Allow only one active scan per engine.
	select {
	case e.active <- struct{}{}:
		defer func() {
			<-e.active
		}()

	default:
		return ScanResult{}, ErrDiscoveryBusy
	}

	ctx, cancel := context.WithTimeout(
		ctx,
		MaxScanDuration,
	)

	defer cancel()

	addresses := enumerateHosts(
		prefix,
	)

	result := ScanResult{
		Network:   prefix,
		StartedAt: time.Now().UTC(),
		Hosts: make(
			[]HostResult,
			len(addresses),
		),
	}

	workerCount := min(
		MaxConcurrentHosts,
		len(addresses),
	)

	var next atomic.Int64
	var workers sync.WaitGroup

	workers.Add(workerCount)

	for range workerCount {
		go func() {
			defer workers.Done()

			for ctx.Err() == nil {
				index := int(
					next.Add(1) - 1,
				)

				if index >= len(addresses) {
					return
				}

				result.Hosts[index] =
					e.probeHost(
						ctx,
						addresses[index],
					)
			}
		}()
	}

	workers.Wait()

	// Do not publish incomplete scans as
	// successful discovery results.
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}

	result.CompletedAt = time.Now().UTC()

	return result, nil
}
