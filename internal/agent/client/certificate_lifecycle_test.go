package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCertificateRenewalAlreadyDue(
	t *testing.T,
) {
	called := false

	due, err := runUntilCertificateRenewal(
		t.Context(),
		time.Now().Add(-time.Second),
		func(context.Context) error {
			called = true
			return nil
		},
	)

	if err != nil || !due || called {
		t.Fatal("incorrect renewal scheduling")
	}
}

func TestCertificateSupervisorJoinsWorker(
	t *testing.T,
) {
	ctx, cancel := context.WithCancel(
		t.Context(),
	)
	defer cancel()

	stopped := make(chan struct{})

	due, err := runUntilCertificateRenewal(
		ctx,
		time.Now().Add(time.Hour),
		func(workerCtx context.Context) error {
			cancel()

			<-workerCtx.Done()

			close(stopped)

			return nil
		},
	)

	if err != nil || due {
		t.Fatal("incorrect cancellation result")
	}

	select {
	case <-stopped:

	default:
		t.Fatal("supervisor returned before worker exit")
	}
}

func TestCertificateSupervisorPropagatesFailure(
	t *testing.T,
) {
	expected := errors.New(
		"synthetic worker failure",
	)

	due, err := runUntilCertificateRenewal(
		t.Context(),
		time.Now().Add(time.Hour),
		func(context.Context) error {
			return expected
		},
	)

	if due || !errors.Is(err, expected) {
		t.Fatal("monitoring failure was lost")
	}
}

func TestCertificateRequestRetryPolicy(
	t *testing.T,
) {
	tests := []struct {
		code codes.Code
		want bool
	}{
		{codes.Unavailable, true},
		{codes.DeadlineExceeded, true},
		{codes.ResourceExhausted, true},
		{codes.Aborted, true},
		{codes.Internal, true},

		{codes.Unauthenticated, false},
		{codes.PermissionDenied, false},
		{codes.InvalidArgument, false},
		{codes.FailedPrecondition, false},
		{codes.Unimplemented, false},
	}

	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			actual := retryableCertificateError(
				status.Error(
					tt.code,
					"synthetic failure",
				),
			)

			if actual != tt.want {
				t.Fatal("incorrect retry policy")
			}
		})
	}
}
