package connectors

import "context"

// Collector performs one bounded native platform
// collection operation.
//
// Connector state and its protected credential
// record must originate from a consistent
// persistent database observation.
//
// Platform and credential failures are represented
// as classified collection results.
//
// Returned errors indicate that a trustworthy
// collection result could not be produced.
//
// Collectors do not persist observations, modify
// configuration, or establish publication ownership.
type Collector interface {
	Collect(
		ctx context.Context,
		state ConnectorCredentialState,
		record *ProtectedCredentialRecord,
	) (CollectionResult, error)
}
