package main

import (
	"context"
	"errors"
	"log/slog"
)

var errConnectorServiceStopped = errors.New(
	"connector service stopped unexpectedly",
)

// connectorService supervises the connector
// scheduler throughout the appliance lifecycle.
//
// The final execution error is read only after
// the done channel has been closed.
type connectorService struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func startConnectorService(
	parent context.Context,
	run func(context.Context) error,
	logger *slog.Logger,
) *connectorService {
	ctx, cancel := context.WithCancel(parent)

	service := &connectorService{
		cancel: cancel,
		done:   make(chan struct{}),
	}

	go func() {
		defer close(service.done)

		err := run(ctx)

		contextErr := ctx.Err()

		// Normal scheduler shutdown may return nil
		// or the corresponding context error.
		if contextErr != nil &&
			(err == nil || errors.Is(err, contextErr)) {
			return
		}

		// Any other termination is unexpected.
		// Never expose arbitrary execution errors.
		service.err = errConnectorServiceStopped

		if logger != nil {
			logger.Error(
				"Appliance connector service stopped unexpectedly",
			)
		}
	}()

	return service
}

// stop cancels the scheduler and waits until all
// scheduler-owned execution has completed.
//
// It is safe to call stop more than once.
func (service *connectorService) stop() {
	service.cancel()

	<-service.done
}
