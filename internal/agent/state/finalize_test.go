package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEnrollmentLockExclusion(t *testing.T) {
	if err := supportedPlatform(); err != nil {
		t.Skip("secure enrollment locking not supported")
	}

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	release, err := LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		_ = release()
	}()

	secondRelease, err := LockEnrollment(dir)

	if secondRelease != nil {
		_ = secondRelease()
	}

	if !errors.Is(err, ErrEnrollmentBusy) {
		t.Fatalf("expected enrollment lock rejection: %v", err)
	}

	// Separate state directories must remain independent.
	otherDir := filepath.Join(
		t.TempDir(), "other-agent",
	)

	otherRelease, err := LockEnrollment(otherDir)
	if err != nil {
		t.Fatal(err)
	}

	if err := otherRelease(); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(
		dir, EnrollmentLockFilename,
	)

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 {
		t.Fatal("incorrect enrollment lock permissions")
	}

	if info.Size() != 0 {
		t.Fatal("enrollment lock contains unexpected data")
	}

	if err := release(); err != nil {
		t.Fatal(err)
	}

	// Releasing the lock must not remove its file.
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("enrollment lock file was removed")
	}

	reacquired, err := LockEnrollment(dir)

	if err != nil {
		t.Fatalf("enrollment lock was not released: %v", err)
	}

	if err := reacquired(); err != nil {
		t.Fatal(err)
	}
}

func TestEnrollmentLockRejectUnsafeFiles(t *testing.T) {
	if err := supportedPlatform(); err != nil {
		t.Skip("secure enrollment locking not supported")
	}

	t.Run("insecure permissions", func(t *testing.T) {
		dir := filepath.Join(
			t.TempDir(), "agent",
		)

		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}

		path := filepath.Join(
			dir, EnrollmentLockFilename,
		)

		if err := os.WriteFile(
			path, nil, 0600,
		); err != nil {
			t.Fatal(err)
		}

		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}

		release, err := LockEnrollment(dir)

		if release != nil {
			_ = release()
		}

		if err == nil {
			t.Fatal("insecure enrollment lock accepted")
		}
	})

	t.Run("symbolic link", func(t *testing.T) {
		dir := filepath.Join(
			t.TempDir(), "agent",
		)

		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}

		target := filepath.Join(
			dir, "protected-file",
		)

		if err := os.WriteFile(
			target,
			[]byte("protected"),
			0600,
		); err != nil {
			t.Fatal(err)
		}

		path := filepath.Join(
			dir, EnrollmentLockFilename,
		)

		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}

		release, err := LockEnrollment(dir)

		if release != nil {
			_ = release()
		}

		if err == nil {
			t.Fatal("symbolic link enrollment lock accepted")
		}

		content, err := os.ReadFile(target)

		if err != nil {
			t.Fatal(err)
		}

		if string(content) != "protected" {
			t.Fatal("symbolic link target was modified")
		}
	})

	t.Run("insecure directory", func(t *testing.T) {
		dir := filepath.Join(
			t.TempDir(), "agent",
		)

		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}

		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}

		release, err := LockEnrollment(dir)

		if release != nil {
			_ = release()
		}

		if err == nil {
			t.Fatal("insecure state directory accepted")
		}
	})
}

func prepareFinalizationTest(
	t *testing.T,
) (string, PendingState, State) {
	t.Helper()

	pending := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	release, err := LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})

	if err := SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	completed := State{
		ApplianceAddress:         pending.ApplianceAddress,
		CAPEM:                    pending.CAPEM,
		InstallationID:           "test-installation",
		DeviceID:                 "00000000-0000-4000-8000-000000000001",
		AgentToken:               pending.AgentToken,
		HeartbeatIntervalSeconds: 30,
	}

	return dir, pending, completed
}

func assertPendingStatePreserved(
	t *testing.T,
	dir string,
	expected PendingState,
) {
	t.Helper()

	actual, err := LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != expected {
		t.Fatal("pending enrollment state was modified")
	}
}

func assertCompletedStateMissing(
	t *testing.T,
	dir string,
) {
	t.Helper()

	_, err := os.Lstat(
		filepath.Join(dir, Filename),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected completed agent state")
	}
}

func TestFinalizePending(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	if err := FinalizePending(
		dir, pending, completed,
	); err != nil {
		t.Fatal(err)
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("incorrect completed enrollment state")
	}

	_, err = LoadPending(dir)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pending enrollment was not removed")
	}

	info, err := os.Lstat(
		filepath.Join(dir, Filename),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 {
		t.Fatal("incorrect completed state permissions")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatal("unexpected temporary enrollment files remain")
	}

	for _, entry := range entries {
		switch entry.Name() {
		case Filename, EnrollmentLockFilename:
		default:
			t.Fatal("unexpected enrollment state artifact")
		}
	}
}

func TestFinalizePendingRecoverInterruptedPublication(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	// Simulate interruption after agent.json was
	// published but before pending state was removed.
	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	before, err := os.Lstat(
		filepath.Join(dir, Filename),
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := FinalizePending(
		dir, pending, completed,
	); err != nil {
		t.Fatal(err)
	}

	after, err := os.Lstat(
		filepath.Join(dir, Filename),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(before, after) {
		t.Fatal("completed identity file was replaced")
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("completed agent identity changed")
	}

	_, err = LoadPending(dir)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pending recovery state was not removed")
	}
}

func TestFinalizePendingRejectConflictingIdentity(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	conflict := completed

	conflict.DeviceID =
		"00000000-0000-4000-8000-000000000002"

	if err := Save(dir, conflict); err != nil {
		t.Fatal(err)
	}

	err := FinalizePending(
		dir, pending, completed,
	)

	if !errors.Is(err, ErrCompletedStateConflict) {
		t.Fatalf(
			"conflicting identity was not rejected: %v",
			err,
		)
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != conflict {
		t.Fatal("conflicting completed identity was modified")
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)
}

func TestFinalizePendingRejectDifferentPendingState(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	different := pending

	different.Device.Hostname =
		"different-host"

	err := FinalizePending(
		dir,
		different,
		completed,
	)

	if !errors.Is(err, ErrPendingStateMismatch) {
		t.Fatalf(
			"different pending state accepted: %v",
			err,
		)
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	assertCompletedStateMissing(t, dir)
}

func TestFinalizePendingRejectMismatchedCompletion(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*State)
	}{
		{
			"appliance address",
			func(s *State) {
				s.ApplianceAddress =
					"127.0.0.2:50051"
			},
		},
		{
			"monitoring credential",
			func(s *State) {
				s.AgentToken = "rackos_agent_" +
					"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
			},
		},
		{
			"trusted CA",
			func(s *State) {
				s.CAPEM += "\n"
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending, completed :=
				prepareFinalizationTest(t)

			test.mutate(&completed)

			err := FinalizePending(
				dir,
				pending,
				completed,
			)

			if !errors.Is(
				err, ErrPendingStateMismatch,
			) {
				t.Fatalf(
					"mismatched completion accepted: %v",
					err,
				)
			}

			assertPendingStatePreserved(
				t, dir, pending,
			)

			assertCompletedStateMissing(
				t, dir,
			)
		})
	}
}

func TestFinalizePendingRejectInvalidCompletion(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	completed.HeartbeatIntervalSeconds = 0

	err := FinalizePending(
		dir, pending, completed,
	)

	if err == nil {
		t.Fatal("invalid completed identity accepted")
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	assertCompletedStateMissing(t, dir)
}

func TestFinalizePendingPreserveCorruptCompletedFile(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	path := filepath.Join(dir, Filename)

	const corruptState = "invalid completed JSON"

	if err := os.WriteFile(
		path,
		[]byte(corruptState),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err := FinalizePending(
		dir, pending, completed,
	)

	if err == nil {
		t.Fatal("corrupt completed state accepted")
	}

	content, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	if string(content) != corruptState {
		t.Fatal("corrupt completed state was overwritten")
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)
}
