package connectors

import (
	"context"
	"errors"
)

var (
	ErrCollectionRunnerUnavailable = errors.New(
		"connector collection runner unavailable",
	)

	ErrCollectionExecutionFailure = errors.New(
		"connector collection execution failed",
	)

	ErrInvalidScheduledCollection = errors.New(
		"invalid scheduled connector collection",
	)
)

// CollectionRunner executes one scheduled collection
// against authoritative persistent connector state.
//
// Scheduling frequency, concurrency limits, and
// exclusive execution ownership are enforced by
// the scheduler rather than the runner.
type CollectionRunner struct {
	repository *Repository
	collector  Collector
}

func NewCollectionRunner(
	repository *Repository,
	collector Collector,
) *CollectionRunner {
	return &CollectionRunner{
		repository: repository,
		collector:  collector,
	}
}

// Run executes and publishes one collection for
// the expected connector configuration revision.
//
// A classified collection failure may return a
// successful publication sequence.
//
// An execution error returns no publication sequence.
func (r *CollectionRunner) Run(
	ctx context.Context,
	id string,
	expectedRevision int64,
) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if r == nil ||
		r.repository == nil ||
		r.collector == nil {
		return 0, ErrCollectionRunnerUnavailable
	}

	if !ValidConnectorID(id) || expectedRevision < 1 {
		return 0, ErrInvalidScheduledCollection
	}

	state, record, err := r.repository.CollectionInput(
		ctx,
		id,
	)

	if errors.Is(err, ErrConnectorNotFound) {
		return 0, ErrCollectionPublicationObsolete
	}

	if err != nil {
		return 0, err
	}

	connector := state.Connector

	if connector.ID != id ||
		connector.Revision != expectedRevision ||
		!connector.Config.Enabled {
		return 0, ErrCollectionPublicationObsolete
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	// CollectionInput has already completed its
	// database transaction. No transaction is held
	// during external collection execution.
	result, err := r.collector.Collect(
		ctx,
		state,
		record,
	)

	// Parent cancellation takes precedence over
	// collector results and execution errors.
	if contextErr := ctx.Err(); contextErr != nil {
		return 0, contextErr
	}

	if err != nil {
		// Collector errors must not expose arbitrary
		// external response or credential contents.
		return 0, ErrCollectionExecutionFailure
	}

	if err := result.ValidateForConnector(
		connector,
	); err != nil {
		return 0, ErrInvalidCollectionResult
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	// Publication independently rechecks current
	// configuration ownership inside its transaction.
	return r.repository.PublishCollection(
		ctx,
		result,
	)
}
