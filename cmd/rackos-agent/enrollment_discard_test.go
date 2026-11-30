package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func saveDiscardTestBinding(
	t *testing.T,
	dir string,
	pending state.PendingState,
) state.EnrollmentBinding {
	t.Helper()

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	binding, err := state.NewEnrollmentBinding(
		pending.RequestID,
		cliTestInstallationID,
		1800000000000,
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := state.SaveEnrollmentBinding(
		dir, binding,
	); err != nil {
		t.Fatal(err)
	}

	return binding
}

func assertDiscardPendingPreserved(
	t *testing.T,
	dir string,
	expected state.PendingState,
) {
	t.Helper()

	actual, err := state.LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != expected {
		t.Fatal("failed discard modified pending enrollment")
	}
}

func TestCLIEnrollmentDiscardTerminalStates(
	t *testing.T,
) {
	for _, remoteState := range []rackosv1.EnrollmentState{
		rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
	} {
		t.Run(remoteState.String(), func(t *testing.T) {
			for _, hasBinding := range []bool{
				false, true,
			} {
				name := "legacy pending state"

				if hasBinding {
					name = "bound pending state"
				}

				t.Run(name, func(t *testing.T) {
					dir, pending :=
						prepareBindingRecovery(t)

					if hasBinding {
						saveDiscardTestBinding(
							t, dir, pending,
						)
					}

					calls := 0

					err := discardEnrollmentWithStatus(
						context.Background(),
						dir,
						pending.RequestID,
						func(
							_ context.Context,
							actual state.PendingState,
						) (*rackosv1.EnrollmentStatusResponse, error) {
							calls++

							if actual != pending {
								t.Fatal("discard changed enrollment credentials")
							}

							return testCLIEnrollmentStatus(
								pending,
								remoteState,
							), nil
						},
					)

					if err != nil {
						t.Fatal(err)
					}

					if calls != 1 {
						t.Fatal("discard did not verify terminal state")
					}

					for _, name := range []string{
						state.PendingFilename,
						state.EnrollmentBindingFilename,
						state.Filename,
					} {
						_, err := os.Lstat(
							filepath.Join(dir, name),
						)

						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("unexpected enrollment artifact remains")
						}
					}

					entries, err := os.ReadDir(dir)
					if err != nil {
						t.Fatal(err)
					}

					if len(entries) != 1 ||
						entries[0].Name() !=
							state.EnrollmentLockFilename {
						t.Fatal("unexpected state directory contents")
					}

					// A fresh pending enrollment may
					// now be published in this directory.
					replacement := testCLIEnrollmentState(t)

					release, err := state.LockEnrollment(dir)
					if err != nil {
						t.Fatal(err)
					}
					defer release()

					if err := state.SavePending(
						dir,
						replacement,
					); err != nil {
						t.Fatal(err)
					}
				})
			}
		})
	}
}

func TestCLIEnrollmentDiscardRejectNonTerminalStates(
	t *testing.T,
) {
	for _, remoteState := range []rackosv1.EnrollmentState{
		rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED,
	} {
		t.Run(remoteState.String(), func(t *testing.T) {
			dir, pending := prepareBindingRecovery(t)

			binding := saveDiscardTestBinding(
				t, dir, pending,
			)

			err := discardEnrollmentWithStatus(
				context.Background(),
				dir,
				pending.RequestID,
				func(
					context.Context,
					state.PendingState,
				) (*rackosv1.EnrollmentStatusResponse, error) {
					return testCLIEnrollmentStatus(
						pending,
						remoteState,
					), nil
				},
			)

			if !errors.Is(
				err,
				errDiscardEnrollmentNotTerminal,
			) {
				t.Fatalf(
					"nonterminal enrollment was discarded: %v",
					err,
				)
			}

			assertDiscardPendingPreserved(
				t, dir, pending,
			)

			actual, err := state.LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)

			if err != nil {
				t.Fatal(err)
			}

			if actual != binding {
				t.Fatal("failed discard modified identity binding")
			}
		})
	}
}

func TestCLIEnrollmentDiscardRejectIdentityChanges(
	t *testing.T,
) {
	tests := []struct {
		name   string
		mutate func(
			*rackosv1.EnrollmentStatusResponse,
		)
	}{
		{
			name: "different request",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.RequestId = strings.Repeat("f", 32)
			},
		},
		{
			name: "different installation",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.InstallationId = "other-appliance"
			},
		},
		{
			name: "different expiration",
			mutate: func(
				r *rackosv1.EnrollmentStatusResponse,
			) {
				r.ExpiresAt = timestamppb.New(
					r.ExpiresAt.AsTime().
						Add(time.Hour),
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending := prepareBindingRecovery(t)

			binding := saveDiscardTestBinding(
				t, dir, pending,
			)

			err := discardEnrollmentWithStatus(
				context.Background(),
				dir,
				pending.RequestID,
				func(
					context.Context,
					state.PendingState,
				) (*rackosv1.EnrollmentStatusResponse, error) {
					response := testCLIEnrollmentStatus(
						pending,
						rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
					)

					test.mutate(response)

					return response, nil
				},
			)

			if !errors.Is(
				err,
				errEnrollmentIdentityChanged,
			) {
				t.Fatalf(
					"conflicting terminal state accepted: %v",
					err,
				)
			}

			assertDiscardPendingPreserved(
				t, dir, pending,
			)

			actual, err := state.LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)

			if err != nil {
				t.Fatal(err)
			}

			if actual != binding {
				t.Fatal("conflicting response replaced binding")
			}
		})
	}
}

func TestCLIEnrollmentDiscardRejectRPCFailure(
	t *testing.T,
) {
	for _, code := range []codes.Code{
		codes.Unauthenticated,
		codes.PermissionDenied,
		codes.Unavailable,
		codes.DeadlineExceeded,
		codes.DataLoss,
	} {
		t.Run(code.String(), func(t *testing.T) {
			dir, pending := prepareBindingRecovery(t)

			binding := saveDiscardTestBinding(
				t, dir, pending,
			)

			err := discardEnrollmentWithStatus(
				context.Background(),
				dir,
				pending.RequestID,
				func(
					context.Context,
					state.PendingState,
				) (*rackosv1.EnrollmentStatusResponse, error) {
					return nil, status.Error(
						code,
						pending.PendingToken,
					)
				},
			)

			if status.Code(err) != code {
				t.Fatalf(
					"unexpected RPC failure: %v",
					err,
				)
			}

			if strings.Contains(
				err.Error(),
				pending.PendingToken,
			) {
				t.Fatal("discard exposed enrollment credentials")
			}

			assertDiscardPendingPreserved(
				t, dir, pending,
			)

			actual, err := state.LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)

			if err != nil {
				t.Fatal(err)
			}

			if actual != binding {
				t.Fatal("RPC failure modified saved binding")
			}
		})
	}
}

func TestCLIEnrollmentDiscardProtectCompletedIdentity(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	binding := saveDiscardTestBinding(
		t, dir, pending,
	)

	completed := testCLICompletedState(pending)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	saveErr := state.Save(dir, completed)
	releaseErr := release()

	if saveErr != nil {
		t.Fatal(saveErr)
	}

	if releaseErr != nil {
		t.Fatal(releaseErr)
	}

	err = discardEnrollmentWithStatus(
		context.Background(),
		dir,
		pending.RequestID,
		func(
			context.Context,
			state.PendingState,
		) (*rackosv1.EnrollmentStatusResponse, error) {
			t.Fatal("completed identity permitted discard RPC")
			return nil, nil
		},
	)

	if !errors.Is(err, state.ErrAlreadyEnrolled) {
		t.Fatalf(
			"completed identity was not protected: %v",
			err,
		)
	}

	actual, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("discard modified completed identity")
	}

	assertDiscardPendingPreserved(
		t, dir, pending,
	)

	stored, err := state.LoadEnrollmentBinding(
		dir,
		pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != binding {
		t.Fatal("discard modified interrupted recovery binding")
	}
}

func TestCLIEnrollmentDiscardRequireConfirmation(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	for _, confirmed := range []string{
		"",
		"invalid",
		strings.Repeat("f", 32),
	} {
		err := discardEnrollmentWithStatus(
			context.Background(),
			dir,
			confirmed,
			func(
				context.Context,
				state.PendingState,
			) (*rackosv1.EnrollmentStatusResponse, error) {
				t.Fatal("incorrect confirmation permitted RPC")
				return nil, nil
			},
		)

		if !errors.Is(
			err,
			errDiscardConfirmationRequired,
		) {
			t.Fatalf(
				"incorrect confirmation accepted: %v",
				err,
			)
		}

		assertDiscardPendingPreserved(
			t, dir, pending,
		)
	}
}

func TestCLIEnrollmentDiscardRequireExclusiveLock(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	err = discardEnrollmentWithStatus(
		context.Background(),
		dir,
		pending.RequestID,
		func(
			context.Context,
			state.PendingState,
		) (*rackosv1.EnrollmentStatusResponse, error) {
			t.Fatal("concurrent enrollment permitted discard RPC")
			return nil, nil
		},
	)

	if !errors.Is(err, state.ErrEnrollmentBusy) {
		t.Fatalf(
			"exclusive enrollment lock was bypassed: %v",
			err,
		)
	}

	assertDiscardPendingPreserved(
		t, dir, pending,
	)
}

func TestCLIEnrollmentDiscardRejectCorruptBinding(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	path := filepath.Join(
		dir,
		state.EnrollmentBindingFilename,
	)

	if err := os.WriteFile(
		path,
		[]byte("invalid binding"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err := discardEnrollmentWithStatus(
		context.Background(),
		dir,
		pending.RequestID,
		func(
			context.Context,
			state.PendingState,
		) (*rackosv1.EnrollmentStatusResponse, error) {
			t.Fatal("corrupt binding permitted discard RPC")
			return nil, nil
		},
	)

	if !errors.Is(
		err,
		state.ErrInvalidEnrollmentBinding,
	) {
		t.Fatalf(
			"corrupt binding accepted: %v",
			err,
		)
	}

	assertDiscardPendingPreserved(
		t, dir, pending,
	)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != "invalid binding" {
		t.Fatal("discard modified corrupt binding")
	}
}

func TestCLIEnrollmentDiscardRejectOverrides(
	t *testing.T,
) {
	for _, args := range [][]string{
		{"--address", "127.0.0.1:50051"},
		{"--ca", "other-ca.crt"},
		{"--force"},
		{"--resume"},
		{"unexpected"},
	} {
		command := append(
			[]string{"enroll-discard"},
			args...,
		)

		err := run(
			context.Background(),
			command,
			strings.NewReader(""),
			io.Discard,
			enrollmentTestLogger(),
		)

		if err == nil {
			t.Fatal("unsupported discard argument accepted")
		}
	}
}
