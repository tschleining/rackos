package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"
)

func TestCLIEnrollmentCleanupBeforeMonitoring(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	saveDiscardTestBinding(
		t, dir, pending,
	)

	completed := testCLICompletedState(pending)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := state.Save(dir, completed); err != nil {
		_ = release()
		t.Fatal(err)
	}

	// Simulate completed publication followed
	// by interruption during recovery cleanup.
	if err := os.Remove(
		filepath.Join(
			dir, state.PendingFilename,
		),
	); err != nil {
		_ = release()
		t.Fatal(err)
	}

	if err := release(); err != nil {
		t.Fatal(err)
	}

	actual, err := loadMonitoringState(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("monitoring recovery changed completed identity")
	}

	_, err = os.Lstat(
		filepath.Join(
			dir,
			state.EnrollmentBindingFilename,
		),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("monitoring retained orphaned binding")
	}
}

func TestCLIEnrollmentCleanupBeforeNewEnrollment(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	saveDiscardTestBinding(
		t, dir, pending,
	)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate interruption after terminal
	// pending-state removal.
	if err := os.Remove(
		filepath.Join(
			dir, state.PendingFilename,
		),
	); err != nil {
		_ = release()
		t.Fatal(err)
	}

	if err := release(); err != nil {
		t.Fatal(err)
	}

	caPath := filepath.Join(
		t.TempDir(), "ca.crt",
	)

	if err := os.WriteFile(
		caPath,
		[]byte(pending.CAPEM),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	// Use an invalid invitation so the test
	// cannot initiate a real network operation.
	err = enroll(
		context.Background(),
		dir,
		pending.ApplianceAddress,
		caPath,
		false,
		strings.NewReader("invalid-token"),
		enrollmentTestLogger(),
	)

	if err == nil ||
		!strings.Contains(
			err.Error(),
			"invalid enrollment token format",
		) {
		t.Fatalf(
			"new enrollment did not reach invitation validation: %v",
			err,
		)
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
}

func TestCLIEnrollmentDiscardCleansTemporaryCredentials(
	t *testing.T,
) {
	dir, pending := prepareBindingRecovery(t)

	saveDiscardTestBinding(
		t, dir, pending,
	)

	temporary := filepath.Join(
		dir, ".pending-enrollment-123",
	)

	release, err := state.LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	linkErr := os.Link(
		filepath.Join(
			dir, state.PendingFilename,
		),
		temporary,
	)

	releaseErr := release()

	if linkErr != nil {
		t.Fatal(linkErr)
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
			return testCLIEnrollmentStatus(
				pending,
				rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
			), nil
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 ||
		entries[0].Name() != state.EnrollmentLockFilename {
		t.Fatal("terminal discard retained credential artifacts")
	}
}
