package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

const connectorServiceTestTimeout = 5 * time.Second

func awaitConnectorServiceEvent(
	t *testing.T,
	event <-chan struct{},
) {
	t.Helper()

	timer := time.NewTimer(
		connectorServiceTestTimeout,
	)
	defer timer.Stop()

	select {
	case <-event:
		return

	case <-timer.C:
		t.Fatal("timed out waiting for connector service")
	}
}

func TestConnectorServiceNormalShutdown(t *testing.T) {
	tests := []struct {
		name               string
		returnContextError bool
	}{
		{
			name: "nil shutdown result",
		},
		{
			name:               "context shutdown result",
			returnContextError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			started := make(chan struct{})

			service := startConnectorService(
				context.Background(),
				func(ctx context.Context) error {
					close(started)

					<-ctx.Done()

					if tt.returnContextError {
						return ctx.Err()
					}

					return nil
				},
				nil,
			)
			defer service.stop()

			awaitConnectorServiceEvent(t, started)

			service.cancel()

			awaitConnectorServiceEvent(
				t,
				service.done,
			)

			if service.err != nil {
				t.Fatal("normal shutdown reported failure")
			}
		})
	}
}

func TestConnectorServiceUnexpectedTermination(
	t *testing.T,
) {
	synthetic := errors.New(
		"synthetic sensitive execution error",
	)

	tests := []struct {
		name string
		err  error
	}{
		{
			name: "unexpected nil result",
		},
		{
			name: "unexpected execution error",
			err:  synthetic,
		},
		{
			name: "unexpected cancellation",
			err:  context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := startConnectorService(
				context.Background(),
				func(context.Context) error {
					return tt.err
				},
				nil,
			)
			defer service.stop()

			awaitConnectorServiceEvent(
				t,
				service.done,
			)

			if service.err != errConnectorServiceStopped {
				t.Fatal("unexpected termination was not reported")
			}

			if errors.Is(service.err, synthetic) {
				t.Fatal("internal execution error was exposed")
			}
		})
	}
}

func TestConnectorServiceParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	started := make(chan struct{})

	service := startConnectorService(
		ctx,
		func(ctx context.Context) error {
			close(started)

			<-ctx.Done()

			return nil
		},
		nil,
	)
	defer service.stop()

	awaitConnectorServiceEvent(t, started)

	cancel()

	awaitConnectorServiceEvent(
		t,
		service.done,
	)

	if service.err != nil {
		t.Fatal("parent cancellation reported failure")
	}
}

func TestConnectorServiceShutdownWaitsForExecution(
	t *testing.T,
) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})

	var releaseOnce sync.Once

	releaseExecution := func() {
		releaseOnce.Do(func() {
			close(release)
		})
	}

	service := startConnectorService(
		context.Background(),
		func(ctx context.Context) error {
			close(started)

			<-ctx.Done()

			close(canceled)

			// Simulate outstanding scheduler
			// execution during shutdown.
			<-release

			return nil
		},
		nil,
	)

	defer service.stop()
	defer releaseExecution()

	awaitConnectorServiceEvent(t, started)

	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		service.stop()
	}()

	awaitConnectorServiceEvent(t, canceled)

	select {
	case <-service.done:
		t.Fatal("service completed before execution returned")

	default:
	}

	select {
	case <-stopped:
		t.Fatal("service stop returned before execution completed")

	default:
	}

	releaseExecution()

	awaitConnectorServiceEvent(t, stopped)

	if service.err != nil {
		t.Fatal("coordinated shutdown reported failure")
	}

	// Repeated shutdown must remain safe.
	service.stop()
}
