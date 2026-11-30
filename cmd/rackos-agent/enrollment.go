package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/client"
	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	enrollmentPollInterval = 5 * time.Second
	enrollmentInitialDelay = time.Second
	enrollmentMaxDelay     = 30 * time.Second
	enrollmentMaxAttempts  = 6

	maxEnrollmentCABytes = 128 * 1024
)

var (
	errEnrollmentRejected = errors.New(
		"enrollment rejected; administrator intervention required",
	)

	errEnrollmentExpired = errors.New(
		"enrollment expired; a new invitation is required",
	)

	errEnrollmentIdentityChanged = errors.New(
		"appliance enrollment identity or deadline changed",
	)

	errEnrollmentIncomplete = errors.New(
		"enrollment is incomplete; use enroll --resume",
	)
)

type enrollmentRPCClient interface {
	SubmitEnrollment(
		context.Context,
	) (*rackosv1.EnrollmentStatusResponse, error)

	GetEnrollmentStatus(
		context.Context,
	) (*rackosv1.EnrollmentStatusResponse, error)

	CompleteEnrollment(
		context.Context,
		string,
	) (*rackosv1.CompleteEnrollmentResponse, error)
}

type enrollmentWaitFunc func(
	context.Context,
	time.Duration,
) bool

func enroll(
	ctx context.Context,
	stateDir string,
	address string,
	caPath string,
	resume bool,
	stdin io.Reader,
	logger *slog.Logger,
) error {
	if !resume && caPath == "" {
		return errors.New("trusted CA file is required")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	release, err := state.LockEnrollment(stateDir)
	if err != nil {
		return err
	}
	defer func() {
		_ = release()
	}()

	// Reconcile artifacts from an interrupted
	// publication or recovery-file removal.
	if err := state.CleanupEnrollmentArtifacts(
		stateDir,
	); err != nil {
		return err
	}

	var pending state.PendingState

	var existing *state.State

	if resume {
		pending, err = state.LoadPending(stateDir)

		if errors.Is(err, os.ErrNotExist) {
			return errors.New(
				"no pending enrollment to resume",
			)
		}

		if err != nil {
			return err
		}

		// Completed and pending state may coexist if
		// local finalization was interrupted.
		completed, loadErr := state.Load(stateDir)

		switch {
		case loadErr == nil:
			if completed.ApplianceAddress !=
				pending.ApplianceAddress ||
				completed.CAPEM != pending.CAPEM ||
				completed.AgentToken != pending.AgentToken {
				return state.ErrCompletedStateConflict
			}

			existing = &completed

		case errors.Is(loadErr, os.ErrNotExist):
			// Normal pending enrollment recovery.

		default:
			return loadErr
		}

		logger.Info(
			"Resuming agent enrollment",
			"request_id", pending.RequestID,
		)
	} else {
		pending, err = createPendingEnrollment(
			ctx,
			stateDir,
			address,
			caPath,
			stdin,
			logger,
		)

		if err != nil {
			return err
		}

		logger.Info(
			"Agent enrollment state created",
			"request_id", pending.RequestID,
		)
	}

	connection, err := client.NewEnrollmentClient(
		pending,
	)

	if err != nil {
		return err
	}
	defer connection.Close()

	completed, err := executeEnrollment(
		ctx,
		stateDir,
		connection,
		pending,
		resume,
		existing,
		logger,
		waitEnrollment,
	)

	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf(
				"enrollment interrupted; pending state retained; use enroll --resume: %w",
				ctx.Err(),
			)
		}

		return err
	}

	if err := state.FinalizePending(
		stateDir,
		pending,
		completed,
	); err != nil {
		return fmt.Errorf(
			"local enrollment finalization failed: %w",
			err,
		)
	}

	logger.Info(
		"Agent enrollment successful",
		"request_id", pending.RequestID,
		"device_id", completed.DeviceID,
		"heartbeat_interval_seconds",
		completed.HeartbeatIntervalSeconds,
	)

	return nil
}

func createPendingEnrollment(
	ctx context.Context,
	dir string,
	address string,
	caPath string,
	stdin io.Reader,
	logger *slog.Logger,
) (state.PendingState, error) {
	if err := state.Prepare(dir); err != nil {
		return state.PendingState{}, err
	}

	exists, err := pendingEnrollmentExists(dir)

	if err != nil {
		return state.PendingState{}, err
	}

	if exists {
		return state.PendingState{}, fmt.Errorf(
			"%w; use enroll --resume",
			state.ErrPendingEnrollmentExists,
		)
	}

	_, err = os.Lstat(
		filepath.Join(
			dir,
			state.EnrollmentBindingFilename,
		),
	)

	switch {
	case err == nil:
		return state.PendingState{},
			state.ErrEnrollmentBindingConflict

	case errors.Is(err, os.ErrNotExist):
		// No previous binding remains.

	default:
		return state.PendingState{}, err
	}

	caPEM, err := readEnrollmentCA(caPath)
	if err != nil {
		return state.PendingState{}, err
	}

	logger.Info(
		"Reading enrollment token from standard input",
	)

	token, err := readEnrollmentInvitation(
		ctx,
		stdin,
	)

	if err != nil {
		return state.PendingState{}, err
	}

	info, err := client.LocalDeviceInfo(version)
	if err != nil {
		return state.PendingState{}, err
	}

	pending, err := state.NewPending(
		address,
		string(caPEM),
		token,
		state.PendingDeviceInfo{
			Hostname:     info.GetHostname(),
			OS:           info.GetOs(),
			Architecture: info.GetArchitecture(),
			AgentVersion: info.GetAgentVersion(),
		},
	)

	if err != nil {
		return state.PendingState{}, err
	}

	// Do not begin state publication if enrollment
	// was canceled while collecting local metadata.
	if err := ctx.Err(); err != nil {
		return state.PendingState{}, err
	}

	// No remote enrollment operation is permitted
	// before the pending state has been published.
	if err := state.SavePending(dir, pending); err != nil {
		return state.PendingState{}, fmt.Errorf(
			"persist pending enrollment: %w",
			err,
		)
	}

	return pending, nil
}

func readEnrollmentCA(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf(
			"open trusted CA: %w",
			err,
		)
	}
	defer file.Close()

	data, err := io.ReadAll(
		io.LimitReader(
			file,
			maxEnrollmentCABytes+1,
		),
	)

	if err != nil {
		return nil, errors.New(
			"read trusted CA",
		)
	}

	if len(data) == 0 ||
		len(data) > maxEnrollmentCABytes {
		return nil, errors.New(
			"invalid trusted CA file size",
		)
	}

	return data, nil
}

// executeEnrollment coordinates the enrollment protocol.
//
// The concrete RPC client validates all response fields.
// This function additionally enforces consistency across
// successive status responses.
func executeEnrollment(
	ctx context.Context,
	stateDir string,
	connection enrollmentRPCClient,
	pending state.PendingState,
	resume bool,
	existing *state.State,
	logger *slog.Logger,
	wait enrollmentWaitFunc,
) (state.State, error) {
	binding, err := state.LoadEnrollmentBinding(
		stateDir,
		pending.RequestID,
	)

	hasBinding := err == nil

	switch {
	case hasBinding:
		if !resume {
			return state.State{},
				state.ErrEnrollmentBindingConflict
		}

		if existing != nil &&
			existing.InstallationID != binding.InstallationID {
			return state.State{},
				state.ErrCompletedStateConflict
		}

	case errors.Is(err, os.ErrNotExist):
		// Legacy or not-yet-submitted pending enrollment.

	default:
		// Never contact the appliance using a
		// corrupt or conflicting local binding.
		return state.State{}, err
	}

	var response *rackosv1.EnrollmentStatusResponse

	if resume {
		// Recover an already submitted request without
		// requiring the invitation to remain unexpired.
		response, err = retryEnrollmentRPC(
			ctx,
			logger,
			wait,
			"retrieve enrollment status",
			connection.GetEnrollmentStatus,
		)

		if status.Code(err) == codes.Unauthenticated &&
			!hasBinding &&
			existing == nil &&
			ctx.Err() == nil {
			// The initial submission may not have
			// reached the appliance. Retry only the
			// original persisted submission.
			response, err = retryEnrollmentRPC(
				ctx,
				logger,
				wait,
				"submit enrollment",
				connection.SubmitEnrollment,
			)
		}
	} else {
		response, err = retryEnrollmentRPC(
			ctx,
			logger,
			wait,
			"submit enrollment",
			connection.SubmitEnrollment,
		)
	}

	if err != nil {
		return state.State{}, enrollmentOperationError(
			ctx,
			"initialize enrollment",
			err,
		)
	}

	observed, err := bindingFromStatus(
		pending,
		response,
	)

	if err != nil {
		return state.State{}, err
	}

	if hasBinding && observed != binding {
		return state.State{},
			errEnrollmentIdentityChanged
	}

	// An interrupted completed identity must still
	// agree with the appliance's recorded state.
	if existing != nil &&
		(observed.InstallationID != existing.InstallationID ||
			response.GetState() !=
				rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED) {
		return state.State{},
			state.ErrCompletedStateConflict
	}

	// No polling or completion may proceed until
	// the first accepted identity has been persisted.
	//
	// Identical binding publication also retries
	// directory synchronization during recovery.
	if err := state.SaveEnrollmentBinding(
		stateDir,
		observed,
	); err != nil {
		return state.State{}, fmt.Errorf(
			"persist enrollment identity binding: %w",
			err,
		)
	}

	binding = observed
	installationID := binding.InstallationID

	waitingLogged := false

	for {
		if err := ctx.Err(); err != nil {
			return state.State{}, err
		}

		observed, err := bindingFromStatus(
			pending,
			response,
		)

		if err != nil {
			return state.State{}, err
		}

		if observed != binding {
			return state.State{},
				errEnrollmentIdentityChanged
		}

		// A local completed identity must correspond to
		// an already completed remote enrollment.
		if existing != nil &&
			response.GetState() !=
				rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED {
			return state.State{}, state.ErrCompletedStateConflict
		}

		switch response.GetState() {
		case rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING:
			if !waitingLogged {
				logger.Info(
					"Awaiting administrator enrollment approval",
					"request_id", pending.RequestID,
				)

				waitingLogged = true
			}

			if !wait(ctx, enrollmentPollInterval) {
				if err := ctx.Err(); err != nil {
					return state.State{}, err
				}

				return state.State{}, context.Canceled
			}

			response, err = retryEnrollmentRPC(
				ctx,
				logger,
				wait,
				"retrieve enrollment status",
				connection.GetEnrollmentStatus,
			)

			if err != nil {
				return state.State{}, enrollmentOperationError(
					ctx,
					"retrieve enrollment status",
					err,
				)
			}

		case rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED:

			logger.Info(
				"Completing approved enrollment",
				"request_id", pending.RequestID,
			)

			result, err := retryEnrollmentRPC(
				ctx,
				logger,
				wait,
				"complete enrollment",
				func(ctx context.Context) (
					*rackosv1.CompleteEnrollmentResponse,
					error,
				) {
					return connection.CompleteEnrollment(
						ctx,
						installationID,
					)
				},
			)

			if err != nil {
				return state.State{}, enrollmentOperationError(
					ctx,
					"complete enrollment",
					err,
				)
			}

			if result == nil ||
				result.GetRequestId() != pending.RequestID ||
				result.GetInstallationId() != installationID {
				return state.State{}, status.Error(
					codes.DataLoss,
					"invalid enrollment completion",
				)
			}

			completed := state.State{
				ApplianceAddress: pending.ApplianceAddress,
				CAPEM:            pending.CAPEM,
				InstallationID:   installationID,
				DeviceID:         result.GetDeviceId(),
				AgentToken:       pending.AgentToken,
				HeartbeatIntervalSeconds: result.
					GetHeartbeatIntervalSeconds(),
			}

			if err := completed.Validate(); err != nil {
				return state.State{}, err
			}

			if existing != nil && completed != *existing {
				return state.State{}, state.ErrCompletedStateConflict
			}

			return completed, nil

		case rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED:
			return state.State{}, errEnrollmentRejected

		case rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED:
			return state.State{}, errEnrollmentExpired

		default:
			return state.State{}, status.Error(
				codes.DataLoss,
				"unknown enrollment state",
			)
		}
	}
}

func retryEnrollmentRPC[T any](
	ctx context.Context,
	logger *slog.Logger,
	wait enrollmentWaitFunc,
	operation string,
	call func(context.Context) (T, error),
) (T, error) {
	var zero T

	delay := enrollmentInitialDelay

	for attempt := 1; attempt <= enrollmentMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}

		result, err := call(ctx)

		if err == nil {
			return result, nil
		}

		if ctx.Err() != nil {
			return zero, ctx.Err()
		}

		if !retryableEnrollmentError(err) ||
			attempt == enrollmentMaxAttempts {
			return zero, err
		}

		logger.Warn(
			"Enrollment operation failed; retrying",
			"operation", operation,
			"code", status.Code(err).String(),
			"attempt", attempt,
			"retry_in", delay.String(),
		)

		if !wait(ctx, delay) {
			if err := ctx.Err(); err != nil {
				return zero, err
			}

			return zero, context.Canceled
		}

		delay *= 2

		if delay > enrollmentMaxDelay {
			delay = enrollmentMaxDelay
		}
	}

	return zero, errors.New(
		"enrollment retry limit exceeded",
	)
}

func retryableEnrollmentError(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable,
		codes.DeadlineExceeded,
		codes.ResourceExhausted,
		codes.Aborted,
		codes.Internal:
		return true

	default:
		return false
	}
}

func enrollmentOperationError(
	ctx context.Context,
	operation string,
	err error,
) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Preserve the status code without including
	// remote diagnostics or request contents.
	return status.Error(
		status.Code(err),
		operation+" failed; pending state retained",
	)
}

func waitEnrollment(
	ctx context.Context,
	delay time.Duration,
) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false

	case <-timer.C:
		return true
	}
}

func pendingEnrollmentExists(
	dir string,
) (bool, error) {
	_, err := os.Lstat(
		filepath.Join(dir, state.PendingFilename),
	)

	if err == nil {
		return true, nil
	}

	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	return false, err
}

// loadMonitoringState prevents monitoring from
// starting while enrollment finalization is incomplete.
func loadMonitoringState(
	dir string,
) (state.State, error) {
	release, err := state.LockEnrollment(dir)
	if err != nil {
		return state.State{}, err
	}
	defer func() {
		_ = release()
	}()

	if err := state.CleanupEnrollmentArtifacts(
		dir,
	); err != nil {
		return state.State{}, err
	}

	exists, err := pendingEnrollmentExists(dir)

	if err != nil {
		return state.State{}, err
	}

	if exists {
		return state.State{}, errEnrollmentIncomplete
	}

	return state.Load(dir)
}
