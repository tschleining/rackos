package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/client"
	"github.com/tschleining/rackos/internal/agent/state"
)

var (
	errDiscardConfirmationRequired = errors.New(
		"discard requires the exact enrollment request ID",
	)

	errDiscardEnrollmentNotTerminal = errors.New(
		"only rejected or expired enrollments may be discarded",
	)
)

type discardStatusLookup func(
	context.Context,
	state.PendingState,
) (*rackosv1.EnrollmentStatusResponse, error)

func runEnrollmentDiscard(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	logger *slog.Logger,
) error {
	defaultDir, err := state.DefaultDir()
	if err != nil {
		return err
	}

	flags := flag.NewFlagSet(
		"enroll-discard",
		flag.ContinueOnError,
	)

	flags.SetOutput(stdout)

	dir := flags.String(
		"state-dir",
		defaultDir,
		"agent state directory",
	)

	confirmedID := flags.String(
		"confirm",
		"",
		"exact enrollment request ID",
	)

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}

		return err
	}

	if flags.NArg() != 0 {
		return errors.New(
			"unexpected positional arguments",
		)
	}

	return discardEnrollment(
		ctx,
		*dir,
		*confirmedID,
		logger,
	)
}

func discardEnrollment(
	ctx context.Context,
	dir string,
	confirmedID string,
	logger *slog.Logger,
) error {
	err := discardEnrollmentWithStatus(
		ctx,
		dir,
		confirmedID,
		func(
			ctx context.Context,
			pending state.PendingState,
		) (*rackosv1.EnrollmentStatusResponse, error) {
			connection, err := client.NewEnrollmentClient(
				pending,
			)
			if err != nil {
				return nil, err
			}

			defer connection.Close()

			// This recovery command performs only
			// a read-only enrollment status RPC.
			return retryEnrollmentRPC(
				ctx,
				logger,
				waitEnrollment,
				"verify terminal enrollment",
				connection.GetEnrollmentStatus,
			)
		},
	)

	if err != nil {
		return err
	}

	logger.Info(
		"Terminal enrollment discarded",
		"request_id", confirmedID,
	)

	return nil
}

func discardEnrollmentWithStatus(
	ctx context.Context,
	dir string,
	confirmedID string,
	lookup discardStatusLookup,
) error {
	if confirmedID == "" {
		return errDiscardConfirmationRequired
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	release, err := state.LockEnrollment(dir)
	if err != nil {
		return err
	}
	defer release()

	// Never discard pending recovery information
	// when a completed identity exists.
	if err := state.Prepare(dir); err != nil {
		return err
	}

	pending, err := state.LoadPending(dir)
	if err != nil {
		return err
	}

	if confirmedID != pending.RequestID {
		return errDiscardConfirmationRequired
	}

	saved, err := state.LoadEnrollmentBinding(
		dir,
		pending.RequestID,
	)

	hasBinding := err == nil

	switch {
	case hasBinding:
		// The appliance response must agree
		// with this persisted identity.

	case errors.Is(err, os.ErrNotExist):
		// Older pending state may not have
		// an identity binding yet.

	default:
		return err
	}

	response, err := lookup(ctx, pending)
	if err != nil {
		return enrollmentOperationError(
			ctx,
			"verify terminal enrollment",
			err,
		)
	}

	observed, err := bindingFromStatus(
		pending,
		response,
	)
	if err != nil {
		return err
	}

	if hasBinding && observed != saved {
		return errEnrollmentIdentityChanged
	}

	switch response.GetState() {
	case rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED:
		// Both states are terminal.

	default:
		return errDiscardEnrollmentNotTerminal
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	// Remove redundant temporary credential
	// files while authoritative pending state is
	// still present and recoverable.
	if err := state.CleanupEnrollmentArtifacts(
		dir,
	); err != nil {
		return err
	}

	// Persist or synchronize the verified binding
	// before beginning local credential removal.
	if err := state.SaveEnrollmentBinding(
		dir,
		observed,
	); err != nil {
		return fmt.Errorf(
			"persist terminal enrollment binding: %w",
			err,
		)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return state.DiscardPending(
		dir,
		pending,
		observed,
	)
}
