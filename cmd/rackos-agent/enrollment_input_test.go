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

	"github.com/tschleining/rackos/internal/agent/state"
)

const inputTestInvitation = "rackos_enroll_" +
	"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type enrollmentInputReaderFunc func([]byte) (int, error)

func (f enrollmentInputReaderFunc) Read(
	buffer []byte,
) (int, error) {
	return f(buffer)
}

func TestEnrollmentInvitationInput(t *testing.T) {
	padding := strings.Repeat(
		" ",
		maxEnrollmentInvitationBytes-
			len(inputTestInvitation),
	)

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{
			name:  "valid invitation",
			input: inputTestInvitation,
			want:  inputTestInvitation,
		},
		{
			name:  "piped invitation with newline",
			input: inputTestInvitation + "\n",
			want:  inputTestInvitation,
		},
		{
			name:  "surrounding whitespace",
			input: " \t" + inputTestInvitation + "\r\n",
			want:  inputTestInvitation,
		},
		{
			name:  "maximum input size",
			input: inputTestInvitation + padding,
			want:  inputTestInvitation,
		},
		{
			name:    "oversized input",
			input:   inputTestInvitation + padding + " ",
			wantErr: "enrollment token is too long",
		},
		{
			name:    "empty input",
			wantErr: "invalid enrollment token format",
		},
		{
			name:    "invalid invitation prefix",
			input:   "invalid-token",
			wantErr: "invalid enrollment token format",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			token, err := readEnrollmentInvitation(
				context.Background(),
				strings.NewReader(test.input),
			)

			if test.wantErr != "" {
				if err == nil ||
					err.Error() != test.wantErr {
					t.Fatal("unexpected input validation result")
				}

				if token != "" {
					t.Fatal("invalid input returned credentials")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if token != test.want {
				t.Fatal("invitation input changed")
			}
		})
	}
}

func TestEnrollmentInvitationInputBoundedRead(
	t *testing.T,
) {
	bytesRead := 0

	reader := enrollmentInputReaderFunc(
		func(buffer []byte) (int, error) {
			for i := range buffer {
				buffer[i] = 'a'
			}

			bytesRead += len(buffer)

			// Simulate an input stream that never
			// reaches EOF.
			return len(buffer), nil
		},
	)

	token, err := readEnrollmentInvitation(
		context.Background(),
		reader,
	)

	if err == nil ||
		err.Error() != "enrollment token is too long" {
		t.Fatal("unbounded input was not rejected")
	}

	if token != "" {
		t.Fatal("oversized input returned credentials")
	}

	if bytesRead != maxEnrollmentInvitationBytes+1 {
		t.Fatalf(
			"unexpected number of bytes read: %d",
			bytesRead,
		)
	}
}

func TestEnrollmentInvitationInputSanitizesReadErrors(
	t *testing.T,
) {
	reader := enrollmentInputReaderFunc(
		func(buffer []byte) (int, error) {
			n := copy(
				buffer,
				inputTestInvitation,
			)

			// Simulate an unsafe reader diagnostic
			// containing credential material.
			return n, errors.New(
				inputTestInvitation,
			)
		},
	)

	token, err := readEnrollmentInvitation(
		context.Background(),
		reader,
	)

	if err == nil ||
		err.Error() != "read enrollment token" {
		t.Fatal("reader error was not sanitized")
	}

	if token != "" {
		t.Fatal("failed input returned credentials")
	}
}

func TestEnrollmentInvitationInputAlreadyCanceled(
	t *testing.T,
) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	token, err := readEnrollmentInvitation(
		ctx,
		nil,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled context was not respected")
	}

	if token != "" {
		t.Fatal("canceled input returned credentials")
	}
}

func TestEnrollmentInvitationInputMissingReader(
	t *testing.T,
) {
	token, err := readEnrollmentInvitation(
		context.Background(),
		nil,
	)

	if err == nil ||
		err.Error() != "enrollment token input is required" {
		t.Fatal("missing reader was accepted")
	}

	if token != "" {
		t.Fatal("missing reader returned credentials")
	}
}

func TestCLIEnrollmentCancellationDuringInvitationInput(
	t *testing.T,
) {
	pending := testCLIEnrollmentState(t)

	dir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	caPath := filepath.Join(
		t.TempDir(),
		"ca.crt",
	)

	if err := os.WriteFile(
		caPath,
		[]byte(pending.CAPEM),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	started := make(chan struct{})
	releaseInput := make(chan struct{})
	inputFinished := make(chan struct{})

	// Ensure the test reader is released even
	// if an assertion fails.
	released := false

	defer func() {
		if !released {
			close(releaseInput)
		}
	}()

	reader := enrollmentInputReaderFunc(
		func(buffer []byte) (int, error) {
			close(started)

			// Deliberately ignore context cancellation
			// and block until the test releases input.
			<-releaseInput

			defer close(inputFinished)

			n := copy(
				buffer,
				inputTestInvitation,
			)

			return n, io.EOF
		},
	)

	result := make(chan error, 1)

	go func() {
		result <- enroll(
			ctx,
			dir,
			pending.ApplianceAddress,
			caPath,
			false,
			reader,
			enrollmentTestLogger(),
		)
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("enrollment did not begin reading stdin")
	}

	// Confirm enrollment owns the exclusive lock
	// while invitation input is still blocked.
	secondRelease, err := state.LockEnrollment(dir)

	if secondRelease != nil {
		_ = secondRelease()
	}

	if !errors.Is(err, state.ErrEnrollmentBusy) {
		t.Fatal("blocked enrollment did not retain its lock")
	}

	cancel()

	// Cancellation must return before the reader
	// has finished or provided its credentials.
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("unexpected cancellation result")
		}

	case <-time.After(5 * time.Second):
		t.Fatal("blocked invitation prevented cancellation")
	}

	// Returning from enroll must release its lock.
	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal("canceled enrollment retained its lock")
	}
	defer release()

	// Allow the original read to finish after
	// the enrollment operation has returned.
	close(releaseInput)
	released = true

	select {
	case <-inputFinished:
	case <-time.After(5 * time.Second):
		t.Fatal("test input did not finish")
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
			t.Fatal("canceled input created enrollment state")
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 ||
		entries[0].Name() !=
			state.EnrollmentLockFilename {
		t.Fatal("canceled input left unexpected state artifacts")
	}
}
