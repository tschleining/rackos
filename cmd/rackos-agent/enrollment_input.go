package main

import (
	"bytes"
	"context"
	"errors"
	"io"
)

const maxEnrollmentInvitationBytes = 256

type enrollmentInputResult struct {
	data []byte
	err  error
}

// readEnrollmentInvitation reads bounded credential
// input without blocking enrollment cancellation.
//
// An arbitrary io.Reader may not support cancellation.
// The reading goroutine therefore performs no state
// changes and transfers its result only while the
// caller is still waiting.
//
// The caller retains ownership of stdin.
func readEnrollmentInvitation(
	ctx context.Context,
	stdin io.Reader,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if stdin == nil {
		return "", errors.New(
			"enrollment token input is required",
		)
	}

	results := make(chan enrollmentInputResult)

	go func() {
		data, err := io.ReadAll(
			io.LimitReader(
				stdin,
				maxEnrollmentInvitationBytes+1,
			),
		)

		select {
		case results <- enrollmentInputResult{
			data: data,
			err:  err,
		}:
			// Buffer ownership has transferred
			// to the receiving goroutine.

		case <-ctx.Done():
			clear(data)
		}
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()

	case result := <-results:
		defer clear(result.data)

		// Cancellation may have occurred at the
		// same time the read completed.
		if err := ctx.Err(); err != nil {
			return "", err
		}

		// Never include underlying reader diagnostics
		// in errors that may be written to logs.
		if result.err != nil {
			return "", errors.New(
				"read enrollment token",
			)
		}

		if len(result.data) >
			maxEnrollmentInvitationBytes {
			return "", errors.New(
				"enrollment token is too long",
			)
		}

		token := bytes.TrimSpace(result.data)

		if !bytes.HasPrefix(
			token,
			[]byte("rackos_enroll_"),
		) {
			return "", errors.New(
				"invalid enrollment token format",
			)
		}

		return string(token), nil
	}
}
