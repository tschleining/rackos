package monitoring

import (
	"context"
	"crypto/x509"
	"errors"
	"net/netip"
	"time"
)

var (
	ErrInvalidExecutionCheck = errors.New(
		"invalid monitoring execution check",
	)

	ErrUnsupportedExecutionType = errors.New(
		"unsupported monitoring execution type",
	)
)

// NetworkExecutor performs appliance-native network
// health checks through the protected dialer.
//
// The executor does not persist execution results.
type NetworkExecutor struct {
	dialer protectedDialer

	// Private test seam for controlled certificate
	// verification tests. Production uses system roots.
	tlsRoots *x509.CertPool
}

var _ Executor = (*NetworkExecutor)(nil)

func NewNetworkExecutor(
	policy DestinationPolicy,
) *NetworkExecutor {
	return &NetworkExecutor{
		dialer: newProtectedDialer(policy),
	}
}

// executionOutcome contains protocol-specific
// information collected during a single execution.
type executionOutcome struct {
	classification ResultClassification
	httpStatus     int
}

// Execute performs a single bounded monitoring
// execution.
//
// Parent context cancellation prevents publication
// of an execution result.
//
// The configured execution timeout is distinct from
// cancellation of the parent scheduling operation.
func (e *NetworkExecutor) Execute(
	ctx context.Context,
	check Check,
) (ExecutionResult, error) {
	if err := ctx.Err(); err != nil {
		return ExecutionResult{}, err
	}

	if err := check.Config.Validate(); err != nil {
		return ExecutionResult{}, err
	}

	if !ValidCheckID(check.ID) ||
		check.Revision < 1 ||
		!validResultTime(check.CreatedAt) ||
		!validResultTime(check.UpdatedAt) ||
		check.UpdatedAt.Before(check.CreatedAt) {
		return ExecutionResult{}, ErrInvalidExecutionCheck
	}

	if !check.Config.Enabled {
		return ExecutionResult{}, ErrCheckDisabled
	}

	// HTTPS requires additional verified TLS handling.
	switch check.Config.Type {
	case TypeTCP, TypeHTTP, TypeHTTPS:
	default:
		return ExecutionResult{}, ErrUnsupportedExecutionType
	}

	id, err := generateID()

	if err != nil {
		return ExecutionResult{}, ErrDialInternalFailure
	}

	if err := ctx.Err(); err != nil {
		return ExecutionResult{}, err
	}

	// Preserve the monotonic clock reading for
	// elapsed duration measurement.
	started := time.Now()

	startedAt := started.UTC().Truncate(
		time.Millisecond,
	)

	if !validResultTime(startedAt) ||
		startedAt.Before(check.UpdatedAt) {
		return ExecutionResult{}, ErrInvalidClock
	}

	executionCtx, cancel := context.WithTimeout(
		ctx,
		check.Config.Timeout,
	)

	defer cancel()

	var outcome executionOutcome

	switch check.Config.Type {
	case TypeTCP:
		outcome, err = e.executeTCP(
			executionCtx,
			check.Config,
		)

	case TypeHTTP, TypeHTTPS:
		outcome, err = e.executeHTTP(
			executionCtx,
			check.Config,
		)

	default:
		return ExecutionResult{}, ErrUnsupportedExecutionType
	}

	finished := time.Now()

	// A parent cancellation or deadline is not a
	// target connectivity failure.
	if contextErr := ctx.Err(); contextErr != nil {
		return ExecutionResult{}, contextErr
	}

	if err != nil {
		return ExecutionResult{}, err
	}

	completedAt := finished.UTC().Truncate(
		time.Millisecond,
	)

	elapsed := finished.Sub(started)

	// A reversed wall-clock timestamp cannot
	// establish a trustworthy execution result.
	if !validResultTime(completedAt) ||
		completedAt.Before(startedAt) ||
		elapsed < 0 {
		return ExecutionResult{}, ErrInvalidClock
	}

	result := ExecutionResult{
		ID:          id,
		CheckID:     check.ID,
		Revision:    check.Revision,
		StartedAt:   startedAt,
		CompletedAt: completedAt,
		Duration: elapsed.Truncate(
			time.Millisecond,
		),
		Classification: outcome.classification,
		HTTPStatus:     outcome.httpStatus,
	}

	if err := result.validateForCheck(check); err != nil {
		return ExecutionResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return ExecutionResult{}, err
	}

	return result, nil
}

// executeTCP verifies successful TCP connection
// establishment without sending application data.
func (e *NetworkExecutor) executeTCP(
	ctx context.Context,
	cfg CheckConfig,
) (executionOutcome, error) {
	target := netip.AddrPortFrom(
		cfg.Address,
		cfg.Port,
	)

	conn, err := e.dialer.dialTCP(
		ctx,
		target,
	)

	if err != nil {
		return classifyConnectionOutcome(err)
	}

	// TCP connectivity has been established.
	// Closing the connection does not require reading
	// or writing application protocol data.
	_ = conn.Close()

	return executionOutcome{
		classification: ResultSuccess,
	}, nil
}

// classifyConnectionOutcome converts protected
// dialer outcomes into monitoring classifications.
//
// Cancellation does not produce a monitoring result.
func classifyConnectionOutcome(
	err error,
) (executionOutcome, error) {
	var classification ResultClassification

	switch {
	case err == nil:
		classification = ResultSuccess

	case errors.Is(err, context.Canceled):
		return executionOutcome{}, context.Canceled

	case errors.Is(err, ErrDestinationDenied):
		classification = ResultPolicyDenied

	case errors.Is(err, ErrDialRefused):
		classification = ResultConnectionRefused

	case errors.Is(err, context.DeadlineExceeded):
		classification = ResultTimeout

	case errors.Is(err, ErrDialNetworkFailure):
		classification = ResultNetworkFailure

	default:
		classification = ResultInternalFailure
	}

	return executionOutcome{
		classification: classification,
	}, nil
}
