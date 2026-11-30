package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"
	"github.com/tschleining/rackos/internal/appliance/pki"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	cliTestInstallationID = "test-installation"

	cliTestDeviceID = "00000000-0000-4000-8000-000000000001"
)

type scriptedEnrollmentClient struct {
	submit func() (
		*rackosv1.EnrollmentStatusResponse,
		error,
	)

	getStatus func() (
		*rackosv1.EnrollmentStatusResponse,
		error,
	)

	complete func(string) (
		*rackosv1.CompleteEnrollmentResponse,
		error,
	)

	submitCalls   int
	statusCalls   int
	completeCalls int
}

func (c *scriptedEnrollmentClient) SubmitEnrollment(
	_ context.Context,
) (*rackosv1.EnrollmentStatusResponse, error) {
	c.submitCalls++

	if c.submit == nil {
		return nil, status.Error(
			codes.Unimplemented,
			"unexpected submission",
		)
	}

	return c.submit()
}

func (c *scriptedEnrollmentClient) GetEnrollmentStatus(
	_ context.Context,
) (*rackosv1.EnrollmentStatusResponse, error) {
	c.statusCalls++

	if c.getStatus == nil {
		return nil, status.Error(
			codes.Unimplemented,
			"unexpected status request",
		)
	}

	return c.getStatus()
}

func (c *scriptedEnrollmentClient) CompleteEnrollment(
	_ context.Context,
	installationID string,
) (*rackosv1.CompleteEnrollmentResponse, error) {
	c.completeCalls++

	if c.complete == nil {
		return nil, status.Error(
			codes.Unimplemented,
			"unexpected completion",
		)
	}

	return c.complete(installationID)
}

func enrollmentTestLogger() *slog.Logger {
	return slog.New(
		slog.NewTextHandler(io.Discard, nil),
	)
}

func testCLIEnrollmentState(
	t *testing.T,
) state.PendingState {
	t.Helper()

	if runtime.GOOS != "linux" &&
		runtime.GOOS != "darwin" {
		t.Skip("secure agent enrollment not supported")
	}

	dir := t.TempDir()

	_, err := pki.LoadOrCreate(
		dir,
		cliTestInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	caPEM, err := os.ReadFile(
		filepath.Join(
			dir, "pki", pki.CAFilename,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	token := "rackos_enroll_" +
		base64.RawURLEncoding.EncodeToString(
			make([]byte, 32),
		)

	pending, err := state.NewPending(
		"127.0.0.1:50051",
		string(caPEM),
		token,
		state.PendingDeviceInfo{
			Hostname:     "test-host",
			OS:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	return pending
}

func testCLIEnrollmentStatus(
	pending state.PendingState,
	enrollmentState rackosv1.EnrollmentState,
) *rackosv1.EnrollmentStatusResponse {
	return &rackosv1.EnrollmentStatusResponse{
		RequestId:      pending.RequestID,
		InstallationId: cliTestInstallationID,
		State:          enrollmentState,
		ExpiresAt: timestamppb.New(
			time.UnixMilli(1800000000000),
		),
	}
}

func testCLIEnrollmentCompletion(
	pending state.PendingState,
) *rackosv1.CompleteEnrollmentResponse {
	return &rackosv1.CompleteEnrollmentResponse{
		RequestId:                pending.RequestID,
		InstallationId:           cliTestInstallationID,
		DeviceId:                 cliTestDeviceID,
		HeartbeatIntervalSeconds: 30,
	}
}

func testCLICompletedState(
	pending state.PendingState,
) state.State {
	return state.State{
		ApplianceAddress:         pending.ApplianceAddress,
		CAPEM:                    pending.CAPEM,
		InstallationID:           cliTestInstallationID,
		DeviceID:                 cliTestDeviceID,
		AgentToken:               pending.AgentToken,
		HeartbeatIntervalSeconds: 30,
	}
}

func TestCLIEnrollmentApprovalLifecycle(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	connection := &scriptedEnrollmentClient{
		submit: func() (
			*rackosv1.EnrollmentStatusResponse,
			error,
		) {
			return testCLIEnrollmentStatus(
				pending,
				rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
			), nil
		},

		getStatus: func() (
			*rackosv1.EnrollmentStatusResponse,
			error,
		) {
			return testCLIEnrollmentStatus(
				pending,
				rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
			), nil
		},

		complete: func(installationID string) (
			*rackosv1.CompleteEnrollmentResponse,
			error,
		) {
			if installationID != cliTestInstallationID {
				t.Fatal("incorrect completion appliance identity")
			}

			return testCLIEnrollmentCompletion(
				pending,
			), nil
		},
	}

	var delays []time.Duration

	completed, err := executeTestEnrollment(t,
		context.Background(),
		connection,
		pending,
		false,
		nil,
		enrollmentTestLogger(),
		func(
			_ context.Context,
			delay time.Duration,
		) bool {
			delays = append(delays, delay)
			return true
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if completed != testCLICompletedState(pending) {
		t.Fatal("incorrect completed agent state")
	}

	if connection.submitCalls != 1 ||
		connection.statusCalls != 1 ||
		connection.completeCalls != 1 {
		t.Fatal("unexpected enrollment RPC sequence")
	}

	if !reflect.DeepEqual(
		delays,
		[]time.Duration{enrollmentPollInterval},
	) {
		t.Fatal("incorrect approval polling interval")
	}
}

func TestCLIEnrollmentResume(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	tests := []struct {
		name         string
		unsubmitted  bool
		remoteState  rackosv1.EnrollmentState
		hasCompleted bool
	}{
		{
			name:        "recover unsubmitted enrollment",
			unsubmitted: true,
			remoteState: rackosv1.
				EnrollmentState_ENROLLMENT_STATE_APPROVED,
		},
		{
			name: "recover approved enrollment",
			remoteState: rackosv1.
				EnrollmentState_ENROLLMENT_STATE_APPROVED,
		},
		{
			name: "recover committed completion",
			remoteState: rackosv1.
				EnrollmentState_ENROLLMENT_STATE_COMPLETED,
		},
		{
			name: "reconcile published local identity",
			remoteState: rackosv1.
				EnrollmentState_ENROLLMENT_STATE_COMPLETED,
			hasCompleted: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			connection := &scriptedEnrollmentClient{
				getStatus: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					if test.unsubmitted {
						return nil, status.Error(
							codes.Unauthenticated,
							"unknown pending credential",
						)
					}

					return testCLIEnrollmentStatus(
						pending,
						test.remoteState,
					), nil
				},

				submit: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					return testCLIEnrollmentStatus(
						pending,
						test.remoteState,
					), nil
				},

				complete: func(_ string) (
					*rackosv1.CompleteEnrollmentResponse,
					error,
				) {
					return testCLIEnrollmentCompletion(
						pending,
					), nil
				},
			}

			var existing *state.State

			if test.hasCompleted {
				value := testCLICompletedState(pending)
				existing = &value
			}

			completed, err := executeTestEnrollment(t,
				context.Background(),
				connection,
				pending,
				true,
				existing,
				enrollmentTestLogger(),
				func(
					context.Context,
					time.Duration,
				) bool {
					t.Fatal("unexpected enrollment wait")
					return false
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			if completed != testCLICompletedState(pending) {
				t.Fatal("recovery changed completed identity")
			}

			expectedSubmissions := 0

			if test.unsubmitted {
				expectedSubmissions = 1
			}

			if connection.submitCalls != expectedSubmissions ||
				connection.statusCalls != 1 ||
				connection.completeCalls != 1 {
				t.Fatal("incorrect enrollment recovery sequence")
			}
		})
	}
}

func TestCLIEnrollmentTerminalStates(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	tests := []struct {
		name  string
		value rackosv1.EnrollmentState
		want  error
	}{
		{
			"rejected",
			rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
			errEnrollmentRejected,
		},
		{
			"expired",
			rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
			errEnrollmentExpired,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			connection := &scriptedEnrollmentClient{
				submit: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					return testCLIEnrollmentStatus(
						pending,
						test.value,
					), nil
				},
			}

			_, err := executeTestEnrollment(t,
				context.Background(),
				connection,
				pending,
				false,
				nil,
				enrollmentTestLogger(),
				func(
					context.Context,
					time.Duration,
				) bool {
					t.Fatal("terminal enrollment was retried")
					return false
				},
			)

			if !errors.Is(err, test.want) {
				t.Fatalf("unexpected terminal state error: %v", err)
			}

			if connection.submitCalls != 1 ||
				connection.statusCalls != 0 ||
				connection.completeCalls != 0 {
				t.Fatal("terminal enrollment continued")
			}
		})
	}
}

func TestCLIEnrollmentStatusConsistency(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	tests := []struct {
		name   string
		mutate func(*rackosv1.EnrollmentStatusResponse)
	}{
		{
			"request identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.RequestId = strings.Repeat("a", 32)
			},
		},
		{
			"installation identity",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.InstallationId = "different-appliance"
			},
		},
		{
			"expiration deadline",
			func(r *rackosv1.EnrollmentStatusResponse) {
				r.ExpiresAt = timestamppb.New(
					r.ExpiresAt.AsTime().Add(time.Hour),
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			connection := &scriptedEnrollmentClient{
				submit: func() (
					*rackosv1.EnrollmentStatusResponse,
					error,
				) {
					return testCLIEnrollmentStatus(
						pending,
						rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING,
					), nil
				},

				getStatus: func() (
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

			_, err := executeTestEnrollment(t,
				context.Background(),
				connection,
				pending,
				false,
				nil,
				enrollmentTestLogger(),
				func(
					context.Context,
					time.Duration,
				) bool {
					return true
				},
			)

			if !errors.Is(
				err, errEnrollmentIdentityChanged,
			) {
				t.Fatalf("inconsistent enrollment accepted: %v", err)
			}

			if connection.completeCalls != 0 {
				t.Fatal("inconsistent enrollment was completed")
			}
		})
	}
}

func TestCLIEnrollmentRejectConflictingCompletedState(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	existing := testCLICompletedState(pending)

	connection := &scriptedEnrollmentClient{
		getStatus: func() (
			*rackosv1.EnrollmentStatusResponse,
			error,
		) {
			return testCLIEnrollmentStatus(
				pending,
				rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
			), nil
		},
	}

	_, err := executeTestEnrollment(t,
		context.Background(),
		connection,
		pending,
		true,
		&existing,
		enrollmentTestLogger(),
		func(context.Context, time.Duration) bool {
			return true
		},
	)

	if !errors.Is(err, state.ErrCompletedStateConflict) {
		t.Fatalf("conflicting local identity accepted: %v", err)
	}

	if connection.submitCalls != 0 ||
		connection.completeCalls != 0 {
		t.Fatal("conflicting enrollment modified remote state")
	}
}

func TestCLIEnrollmentRetryLimit(t *testing.T) {
	var attempts int
	var delays []time.Duration

	_, err := retryEnrollmentRPC(
		context.Background(),
		enrollmentTestLogger(),
		func(
			_ context.Context,
			delay time.Duration,
		) bool {
			delays = append(delays, delay)
			return true
		},
		"test enrollment operation",
		func(context.Context) (string, error) {
			attempts++

			return "", status.Error(
				codes.Unavailable,
				"temporary failure",
			)
		},
	)

	if status.Code(err) != codes.Unavailable {
		t.Fatalf("unexpected retry result: %v", err)
	}

	if attempts != enrollmentMaxAttempts {
		t.Fatalf("unexpected retry count: %d", attempts)
	}

	expected := []time.Duration{
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
	}

	if !reflect.DeepEqual(delays, expected) {
		t.Fatal("incorrect enrollment retry backoff")
	}
}

func TestCLIEnrollmentRetryRecovery(t *testing.T) {
	var attempts int

	result, err := retryEnrollmentRPC(
		context.Background(),
		enrollmentTestLogger(),
		func(context.Context, time.Duration) bool {
			return true
		},
		"test enrollment operation",
		func(context.Context) (string, error) {
			attempts++

			if attempts < 3 {
				return "", status.Error(
					codes.Unavailable,
					"temporary failure",
				)
			}

			return "success", nil
		},
	)

	if err != nil ||
		result != "success" ||
		attempts != 3 {
		t.Fatal("transient enrollment failure was not recovered")
	}
}

func TestCLIEnrollmentNonRetryableErrors(t *testing.T) {
	for _, code := range []codes.Code{
		codes.Unauthenticated,
		codes.PermissionDenied,
		codes.InvalidArgument,
		codes.FailedPrecondition,
		codes.Unimplemented,
		codes.DataLoss,
		codes.Canceled,
	} {
		t.Run(code.String(), func(t *testing.T) {
			var attempts int

			_, err := retryEnrollmentRPC(
				context.Background(),
				enrollmentTestLogger(),
				func(
					context.Context,
					time.Duration,
				) bool {
					t.Fatal("non-retryable operation was retried")
					return false
				},
				"test enrollment operation",
				func(context.Context) (string, error) {
					attempts++

					return "", status.Error(
						code,
						"test failure",
					)
				},
			)

			if status.Code(err) != code || attempts != 1 {
				t.Fatal("non-retryable error was not preserved")
			}
		})
	}
}

func TestCLIEnrollmentPollingCancellation(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	connection := &scriptedEnrollmentClient{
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

	_, err := executeTestEnrollment(t,
		ctx,
		connection,
		pending,
		false,
		nil,
		enrollmentTestLogger(),
		func(
			ctx context.Context,
			delay time.Duration,
		) bool {
			cancel()

			return waitEnrollment(ctx, delay)
		},
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("enrollment cancellation was ignored: %v", err)
	}

	if connection.statusCalls != 0 ||
		connection.completeCalls != 0 {
		t.Fatal("canceled enrollment continued")
	}
}

func TestCLIEnrollmentRejectResumeOverrides(t *testing.T) {
	for _, args := range [][]string{
		{
			"enroll", "--resume",
			"--address", "127.0.0.1:50051",
		},
		{
			"enroll", "--resume",
			"--ca", "another-ca.crt",
		},
	} {
		err := run(
			context.Background(),
			args,
			strings.NewReader(""),
			io.Discard,
			enrollmentTestLogger(),
		)

		if err == nil ||
			!strings.Contains(
				err.Error(),
				"--resume cannot be combined",
			) {
			t.Fatalf("resume override was accepted: %v", err)
		}
	}
}

func TestCLIEnrollmentMonitoringReadiness(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := state.SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	_, err := loadMonitoringState(dir)

	if !errors.Is(err, errEnrollmentIncomplete) {
		t.Fatalf("pending enrollment permitted monitoring: %v", err)
	}

	completed := testCLICompletedState(pending)

	// Simulate an interrupted local finalization.
	if err := state.Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	_, err = loadMonitoringState(dir)

	if !errors.Is(err, errEnrollmentIncomplete) {
		t.Fatalf("unfinished finalization permitted monitoring: %v", err)
	}

	release, err := state.LockEnrollment(dir)

	if err != nil {
		t.Fatal(err)
	}

	finalizeErr := state.FinalizePending(
		dir,
		pending,
		completed,
	)

	releaseErr := release()

	if finalizeErr != nil {
		t.Fatal(finalizeErr)
	}

	if releaseErr != nil {
		t.Fatal(releaseErr)
	}

	actual, err := loadMonitoringState(dir)

	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("completed monitoring identity changed")
	}
}

func TestCLIEnrollmentPreserveExistingPendingState(t *testing.T) {
	pending := testCLIEnrollmentState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := state.SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	err := enroll(
		context.Background(),
		dir,
		pending.ApplianceAddress,
		"unused-ca-file.crt",
		false,
		strings.NewReader(""),
		enrollmentTestLogger(),
	)

	if !errors.Is(
		err, state.ErrPendingEnrollmentExists,
	) {
		t.Fatalf("existing enrollment was not protected: %v", err)
	}

	actual, err := state.LoadPending(dir)

	if err != nil {
		t.Fatal(err)
	}

	if actual != pending {
		t.Fatal("existing pending state was modified")
	}
}
