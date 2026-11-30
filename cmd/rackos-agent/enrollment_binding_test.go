package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// executeTestEnrollment adapts the existing protocol
// tests to use real persisted enrollment state.
func executeTestEnrollment(
	t *testing.T,
	ctx context.Context,
	connection enrollmentRPCClient,
	pending state.PendingState,
	resume bool,
	existing *state.State,
	logger *slog.Logger,
	wait enrollmentWaitFunc,
) (state.State, error) {
	t.Helper()

	dir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if err := state.SavePending(
		dir, pending,
	); err != nil {
		t.Fatal(err)
	}

	if existing != nil {
		if err := state.Save(
			dir, *existing,
		); err != nil {
			t.Fatal(err)
		}
	}

	return executeEnrollment(
		ctx,
		dir,
		connection,
		pending,
		resume,
		existing,
		logger,
		wait,
	)
}

func prepareBindingRecovery(
	t *testing.T,
) (string, state.PendingState) {
	t.Helper()

	pending := testCLIEnrollmentState(t)

	dir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if err := state.SavePending(
		dir, pending,
	); err != nil {
		t.Fatal(err)
	}

	return dir, pending
}

// runBindingRecovery acquires and releases the
// enrollment lock for each simulated invocation.
//
// No binding information is retained in memory
// between separate calls to this helper.
func runBindingRecovery(
	t *testing.T,
	dir string,
	pending state.PendingState,
	connection enrollmentRPCClient,
	resume bool,
	wait enrollmentWaitFunc,
) (state.State, error) {
	t.Helper()

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	return executeEnrollment(
		context.Background(),
		dir,
		connection,
		pending,
		resume,
		nil,
		enrollmentTestLogger(),
		wait,
	)
}

func TestCLIEnrollmentBindingSurvivesRestart(
	t *testing.T,
) {
	tests := []struct {
		name string

		mutate func(
			*rackosv1.EnrollmentStatusResponse,
		)

		unauthenticated bool
		wantCode        codes.Code
		want            error
		success         bool
	}{
		{
			name:    "matching binding",
			success: true,
		},
		{
			name: "changed installation",
			mutate: func(
				response *rackosv1.EnrollmentStatusResponse,
			) {
				response.InstallationId =
					"different-installation"
			},
			want: errEnrollmentIdentityChanged,
		},
		{
			name: "changed expiration",
			mutate: func(
				response *rackosv1.EnrollmentStatusResponse,
			) {
				response.ExpiresAt = timestamppb.New(
					response.ExpiresAt.AsTime().
						Add(time.Hour),
				)
			},
			want: errEnrollmentIdentityChanged,
		},
		{
			name: "submillisecond expiration change",
			mutate: func(
				response *rackosv1.EnrollmentStatusResponse,
			) {
				response.ExpiresAt = timestamppb.New(
					response.ExpiresAt.AsTime().
						Add(time.Nanosecond),
				)
			},
			wantCode: codes.DataLoss,
		},
		{
			name:            "bound request unauthenticated",
			unauthenticated: true,
			wantCode:        codes.Unauthenticated,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending := prepareBindingRecovery(t)

			first := &scriptedEnrollmentClient{
				submit: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					return testCLIEnrollmentStatus(
						pending,
						rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
					), nil
				},
			}

			var original state.EnrollmentBinding

			// Stop the first invocation while
			// it is waiting for approval.
			_, err := runBindingRecovery(
				t,
				dir,
				pending,
				first,
				false,
				func(
					context.Context,
					time.Duration,
				) bool {
					var loadErr error

					original, loadErr =
						state.LoadEnrollmentBinding(
							dir,
							pending.RequestID,
						)

					if loadErr != nil {
						t.Fatal(loadErr)
					}

					return false
				},
			)

			if !errors.Is(err, context.Canceled) {
				t.Fatalf(
					"unexpected interruption result: %v",
					err,
				)
			}

			if original.RequestID != pending.RequestID ||
				original.InstallationID != cliTestInstallationID ||
				original.ExpiresAtMillis != 1800000000000 {
				t.Fatal("first response was not bound before polling")
			}

			if first.submitCalls != 1 ||
				first.completeCalls != 0 {
				t.Fatal("unexpected initial enrollment sequence")
			}

			// Reload pending state and start a
			// separate enrollment invocation.
			reloaded, err := state.LoadPending(dir)
			if err != nil {
				t.Fatal(err)
			}

			second := &scriptedEnrollmentClient{
				getStatus: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					if test.unauthenticated {
						return nil, status.Error(
							codes.Unauthenticated,
							"unknown pending request",
						)
					}

					response := testCLIEnrollmentStatus(
						reloaded,
						rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
					)

					if test.mutate != nil {
						test.mutate(response)
					}

					return response, nil
				},

				complete: func(
					installationID string,
				) (
					*rackosv1.CompleteEnrollmentResponse,
					error,
				) {
					if !test.success {
						t.Fatal("conflicting binding permitted completion")
					}

					if installationID !=
						original.InstallationID {
						t.Fatal("completion changed installation identity")
					}

					return testCLIEnrollmentCompletion(
						reloaded,
					), nil
				},
			}

			completed, err := runBindingRecovery(
				t,
				dir,
				reloaded,
				second,
				true,
				func(
					context.Context,
					time.Duration,
				) bool {
					t.Fatal("unexpected enrollment wait")
					return false
				},
			)

			switch {
			case test.success:
				if err != nil {
					t.Fatal(err)
				}

				if completed !=
					testCLICompletedState(pending) {
					t.Fatal("recovery changed completed identity")
				}

				if second.completeCalls != 1 {
					t.Fatal("matching binding did not complete")
				}

			case test.want != nil:
				if !errors.Is(err, test.want) {
					t.Fatalf(
						"unexpected binding error: %v",
						err,
					)
				}

			default:
				if status.Code(err) != test.wantCode {
					t.Fatalf(
						"unexpected recovery status: %v",
						err,
					)
				}
			}

			if second.submitCalls != 0 ||
				second.statusCalls != 1 {
				t.Fatal("bound recovery used incorrect RPC sequence")
			}

			if !test.success &&
				second.completeCalls != 0 {
				t.Fatal("failed recovery attempted completion")
			}

			stored, err := state.LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)
			if err != nil {
				t.Fatal(err)
			}

			if stored != original {
				t.Fatal("recovery replaced original binding")
			}

			current, err := state.LoadPending(dir)
			if err != nil {
				t.Fatal(err)
			}

			if current != pending {
				t.Fatal("recovery modified pending credentials")
			}
		})
	}
}

func TestCLIEnrollmentRejectCorruptBindingBeforeRPC(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	path := filepath.Join(
		dir,
		state.EnrollmentBindingFilename,
	)

	const corrupt = "invalid binding JSON"

	if err := os.WriteFile(
		path,
		[]byte(corrupt),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	connection := &scriptedEnrollmentClient{}

	_, err := runBindingRecovery(
		t,
		dir,
		pending,
		connection,
		true,
		func(
			context.Context,
			time.Duration,
		) bool {
			return false
		},
	)

	if !errors.Is(
		err,
		state.ErrInvalidEnrollmentBinding,
	) {
		t.Fatalf(
			"corrupt binding was not rejected: %v",
			err,
		)
	}

	if connection.submitCalls != 0 ||
		connection.statusCalls != 0 ||
		connection.completeCalls != 0 {
		t.Fatal("corrupt binding permitted enrollment RPC")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != corrupt {
		t.Fatal("corrupt binding was overwritten")
	}
}

func TestCLIEnrollmentBindingPublicationRequired(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	connection := &scriptedEnrollmentClient{
		submit: func() (
			*rackosv1.EnrollmentStatusResponse,
			error,
		) {
			// Simulate a filesystem publication
			// failure after receiving approval.
			if err := os.Mkdir(
				filepath.Join(
					dir,
					state.EnrollmentBindingFilename,
				),
				0700,
			); err != nil {
				t.Fatal(err)
			}

			return testCLIEnrollmentStatus(
				pending,
				rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
			), nil
		},
	}

	_, err := runBindingRecovery(
		t,
		dir,
		pending,
		connection,
		false,
		func(
			context.Context,
			time.Duration,
		) bool {
			t.Fatal("binding failure permitted polling")
			return false
		},
	)

	if !errors.Is(
		err,
		state.ErrInvalidEnrollmentBinding,
	) {
		t.Fatalf(
			"unexpected binding publication result: %v",
			err,
		)
	}

	if connection.submitCalls != 1 ||
		connection.statusCalls != 0 ||
		connection.completeCalls != 0 {
		t.Fatal("binding publication failure permitted completion")
	}

	current, err := state.LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if current != pending {
		t.Fatal("binding failure modified pending credentials")
	}

	_, err = state.Load(dir)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed binding publication created completed identity")
	}
}

func TestCLIEnrollmentRejectInvalidInitialBinding(
	t *testing.T,
) {
	tests := []struct {
		name   string
		mutate func(
			*rackosv1.EnrollmentStatusResponse,
		)
	}{
		{
			name: "missing installation identity",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.InstallationId = ""
			},
		},
		{
			name: "missing expiration",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.ExpiresAt = nil
			},
		},
		{
			name: "invalid expiration precision",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.ExpiresAt = timestamppb.New(
					r.ExpiresAt.AsTime().
						Add(time.Nanosecond),
				)
			},
		},
		{
			name: "unknown state",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.State = rackosv1.EnrollmentState(999)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending := prepareBindingRecovery(t)

			connection := &scriptedEnrollmentClient{
				submit: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					response := testCLIEnrollmentStatus(
						pending,
						rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
					)

					test.mutate(response)

					return response, nil
				},
			}

			_, err := runBindingRecovery(
				t,
				dir,
				pending,
				connection,
				false,
				func(
					context.Context,
					time.Duration,
				) bool {
					t.Fatal("invalid binding permitted polling")
					return false
				},
			)

			if status.Code(err) != codes.DataLoss {
				t.Fatalf(
					"invalid initial response accepted: %v",
					err,
				)
			}

			if connection.completeCalls != 0 {
				t.Fatal("invalid initial binding permitted completion")
			}

			_, err = state.LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)

			if !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid response created a binding")
			}
		})
	}
}
