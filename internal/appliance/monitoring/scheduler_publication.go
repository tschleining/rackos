package monitoring

import (
	"context"
	"errors"
)

// schedulerWorkerOutcome represents internal worker
// lifecycle outcomes, not target health classifications.
type schedulerWorkerOutcome string

const (
	workerPublished schedulerWorkerOutcome = "published"

	workerCanceled schedulerWorkerOutcome = "canceled"

	workerObsolete schedulerWorkerOutcome = "obsolete"

	workerExecutionFailed schedulerWorkerOutcome = "execution_failed"

	workerInvalidResult schedulerWorkerOutcome = "invalid_result"

	workerPublicationFailed schedulerWorkerOutcome = "publication_failed"

	workerResultOutOfOrder schedulerWorkerOutcome = "result_out_of_order"
)

// schedulerCompletion identifies a finished worker.
//
// Raw executor and database errors are deliberately
// excluded from completion notifications.
type schedulerCompletion struct {
	id       string
	token    uint64
	revision int64
	outcome  schedulerWorkerOutcome
}

// executeWorker executes an immutable configuration
// snapshot and publishes its result.
//
// The worker retains its execution reservation until
// both execution and publication have finished.
func (s *scheduler) executeWorker(
	ctx context.Context,
	running schedulerExecution,
) schedulerCompletion {
	completion := schedulerCompletion{
		id:       running.check.ID,
		token:    running.token,
		revision: running.check.Revision,
	}

	if ctx.Err() != nil {
		completion.outcome = workerCanceled
		return completion
	}

	result, err := s.executor.Execute(
		ctx,
		running.check,
	)

	// An executor may finish successfully after
	// cancellation has already been requested.
	if ctx.Err() != nil {
		completion.outcome = workerCanceled
		return completion
	}

	if err != nil {
		completion.outcome = workerExecutionFailed
		return completion
	}

	// Defend the persistence boundary against
	// invalid or mismatched executor results.
	if result.validateForCheck(running.check) != nil ||
		result.StartedAt.Before(running.check.UpdatedAt) {
		completion.outcome = workerInvalidResult
		return completion
	}

	// Repository operations have their own deadline.
	// This is not part of the target execution timeout.
	publicationCtx, cancel := context.WithTimeout(
		ctx,
		SchedulerRepositoryTimeout,
	)

	defer cancel()

	if publicationCtx.Err() != nil {
		if ctx.Err() != nil {
			completion.outcome = workerCanceled
		} else {
			completion.outcome = workerPublicationFailed
		}

		return completion
	}

	_, err = s.source.PublishResult(
		publicationCtx,
		result,
	)

	// Successful publication means the repository
	// has reported a committed transaction.
	if err == nil {
		completion.outcome = workerPublished
		return completion
	}

	if ctx.Err() != nil {
		completion.outcome = workerCanceled
		return completion
	}

	switch {
	case errors.Is(err, ErrCheckNotFound),
		errors.Is(err, ErrRevisionConflict),
		errors.Is(err, ErrCheckDisabled):

		completion.outcome = workerObsolete

	case errors.Is(err, ErrResultOutOfOrder):
		completion.outcome = workerResultOutOfOrder

	default:
		completion.outcome = workerPublicationFailed
	}

	return completion
}

// reportCompletion emits sanitized scheduler diagnostics.
//
// Ordinary monitoring results are persisted rather
// than logged for every execution.
//
// Raw errors, remote addresses, request paths, response
// data, and certificate details are not logged here.
func (s *scheduler) reportCompletion(
	completion schedulerCompletion,
) {
	switch completion.outcome {
	case workerPublished, workerCanceled:
		return

	case workerObsolete:
		s.logger.Debug(
			"Obsolete monitoring result discarded",
			"check_id", completion.id,
			"revision", completion.revision,
		)

	case workerExecutionFailed,
		workerInvalidResult,
		workerPublicationFailed,
		workerResultOutOfOrder:

		s.logger.Warn(
			"Monitoring execution did not publish a result",
			"check_id", completion.id,
			"revision", completion.revision,
			"category", string(completion.outcome),
		)
	}
}
