package monitoring

import "context"

// Executor performs one appliance-native monitoring
// execution.
//
// Target failures are represented as classified results,
// rather than ordinary Go errors.
//
// Returned errors indicate that a trustworthy execution
// result could not be produced.
//
// Executors must:
//
//   - Validate the supplied configuration.
//   - Reject disabled checks.
//   - Enforce destination authorization.
//   - Bound execution by the configured timeout.
//   - Respect parent context cancellation.
//   - Release all network resources.
//   - Avoid exposing sensitive network diagnostics.
//
// Executors do not persist results or modify
// monitoring configurations.
type Executor interface {
	Execute(
		ctx context.Context,
		check Check,
	) (ExecutionResult, error)
}
