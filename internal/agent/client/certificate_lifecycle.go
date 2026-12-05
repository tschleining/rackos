package client

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/tschleining/rackos/internal/agent/state"

	"google.golang.org/grpc/status"
)

const certificateCheckInterval = time.Minute

// RunWithCertificates owns the agent certificate
// lifecycle and the active monitoring connection.
//
// The caller must hold the enrollment directory lock
// for the entire execution of this function.
func RunWithCertificates(
	ctx context.Context,
	dir string,
	address string,
	enrolled state.State,
	logger *slog.Logger,
) error {
	if err := state.CleanupCertificateArtifacts(
		dir,
		enrolled,
	); err != nil {
		return err
	}
	saved, err := state.LoadCertificateState(
		dir,
		enrolled,
	)

	switch {
	case err == nil:

	case errors.Is(err, os.ErrNotExist):
		pending, err :=
			state.NewCertificateRequest()

		if err != nil {
			return err
		}

		saved = state.CertificateState{
			InstallationID: enrolled.InstallationID,
			DeviceID:       enrolled.DeviceID,
			Pending:        pending,
		}

		if err := state.SaveCertificateState(
			dir,
			enrolled,
			saved,
		); err != nil {
			return err
		}

	default:
		return err
	}

	backoff := initialBackoff

	for ctx.Err() == nil {
		if saved.Current == nil ||
			saved.Pending != nil {
			err := acquireCertificate(
				ctx,
				dir,
				address,
				enrolled,
				&saved,
			)

			if ctx.Err() != nil {
				return nil
			}

			if err != nil {
				if !retryableCertificateError(err) {
					return err
				}

				logger.Warn(
					"Certificate request temporarily failed",
					"code", status.Code(err).String(),
					"retry_in", backoff,
				)

				if !wait(ctx, backoff) {
					return nil
				}

				backoff = nextBackoff(backoff)

				continue
			}

			backoff = initialBackoff

			logger.Info(
				"Agent certificate registered",
				"generation",
				saved.Current.Generation,
			)
		}

		pair, err :=
			saved.Current.TLSCertificate(
				enrolled,
				time.Now(),
			)

		if err != nil {
			return errors.New(
				"agent certificate unavailable or expired; administrator intervention required",
			)
		}

		renewAt := pair.Leaf.NotAfter.Add(
			-state.CertificateRenewBefore,
		)

		if !time.Now().Before(renewAt) {
			pending, err :=
				state.NewCertificateRequest()

			if err != nil {
				return err
			}

			next := saved
			next.Pending = pending

			// Persist the exact CSR before making
			// any request to rotate the certificate.
			if err := state.SaveCertificateState(
				dir,
				enrolled,
				next,
			); err != nil {
				return err
			}

			saved = next

			continue
		}

		connection, err :=
			NewWithCertificate(
				address,
				[]byte(enrolled.CAPEM),
				pair,
			)

		if err != nil {
			return err
		}

		renewalDue, err :=
			runUntilCertificateRenewal(
				ctx,
				renewAt,
				func(ctx context.Context) error {
					return connection.RunWithMonitoring(
						ctx,
						enrolled.DeviceID,
						enrolled.AgentToken,
						logger,
					)
				},
			)

		_ = connection.Close()

		if ctx.Err() != nil {
			return nil
		}

		if err != nil {
			return err
		}

		if !renewalDue {
			return nil
		}

		// All monitoring workers have exited.
		// The next iteration prepares renewal.
	}

	return nil
}

func acquireCertificate(
	ctx context.Context,
	dir string,
	address string,
	enrolled state.State,
	saved *state.CertificateState,
) error {
	if saved.Pending == nil {
		return state.ErrInvalidCertificateState
	}

	var (
		connection *Client
		err        error
	)

	if saved.Current == nil {
		connection, err = New(
			address,
			[]byte(enrolled.CAPEM),
		)
	} else {
		pair, pairErr :=
			saved.Current.TLSCertificate(
				enrolled,
				time.Now(),
			)

		if pairErr != nil {
			return errors.New(
				"agent certificate expired before renewal completed; administrator intervention required",
			)
		}

		connection, err = NewWithCertificate(
			address,
			[]byte(enrolled.CAPEM),
			pair,
		)
	}

	if err != nil {
		return err
	}
	defer connection.Close()

	replacement, err :=
		connection.RequestCertificate(
			ctx,
			enrolled,
			*saved,
		)

	if err != nil {
		// Retain the original pending private key
		// and CSR for a safe retry.
		return err
	}

	next := *saved

	next.Current = replacement
	next.Pending = nil

	// Certificate activation and pending-state
	// removal are published as one atomic update.
	if err := state.SaveCertificateState(
		dir,
		enrolled,
		next,
	); err != nil {
		return err
	}

	if saved.Current != nil {
		clear(saved.Current.PrivateKeyDER)
	}

	clear(saved.Pending.PrivateKeyDER)

	*saved = next

	return nil
}

// runUntilCertificateRenewal supervises the existing
// monitoring lifecycle until renewal becomes due.
//
// Workers are always joined before returning.
func runUntilCertificateRenewal(
	ctx context.Context,
	renewAt time.Time,
	run func(context.Context) error,
) (bool, error) {
	if ctx.Err() != nil {
		return false, nil
	}

	if !time.Now().Before(renewAt) {
		return true, nil
	}

	workerCtx, cancel :=
		context.WithCancel(ctx)

	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- run(workerCtx)
	}()

	ticker := time.NewTicker(
		certificateCheckInterval,
	)
	defer ticker.Stop()

	for {
		select {
		case err := <-done:
			return false, err

		case <-ctx.Done():
			cancel()
			<-done

			return false, nil

		case <-ticker.C:
			if time.Now().Before(renewAt) {
				continue
			}

			cancel()

			if err := <-done; err != nil {
				return false, err
			}

			return true, nil
		}
	}
}
