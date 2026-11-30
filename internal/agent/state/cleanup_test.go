package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func assertCleanupArtifactMissing(
	t *testing.T,
	dir string,
	name string,
) {
	t.Helper()

	_, err := os.Lstat(
		filepath.Join(dir, name),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"expected artifact removal: %s",
			name,
		)
	}
}

func TestEnrollmentCleanupRemovesRedundantFiles(
	t *testing.T,
) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	binding := testEnrollmentBinding(
		t, pending,
	)

	if err := SaveEnrollmentBinding(
		dir, binding,
	); err != nil {
		t.Fatal(err)
	}

	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	// Simulate interrupted cleanup of temporary
	// hard links to successfully published files.
	artifacts := map[string]string{
		".pending-enrollment-123": PendingFilename,
		".agent-456":              Filename,
		".enrollment-binding-789": EnrollmentBindingFilename,
	}

	for temporary, canonical := range artifacts {
		if err := os.Link(
			filepath.Join(dir, canonical),
			filepath.Join(dir, temporary),
		); err != nil {
			t.Fatal(err)
		}
	}

	// Prefix similarity alone is insufficient
	// to classify an arbitrary file as temporary.
	for _, name := range []string{
		".agent-backup",
		".pending-enrollment-notes",
		"notes.txt",
	} {
		if err := os.WriteFile(
			filepath.Join(dir, name),
			[]byte("preserve"),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := CleanupEnrollmentArtifacts(dir); err != nil {
		t.Fatal(err)
	}

	for name := range artifacts {
		assertCleanupArtifactMissing(
			t, dir, name,
		)
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("cleanup modified completed identity")
	}

	stored, err := LoadEnrollmentBinding(
		dir, pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != binding {
		t.Fatal("cleanup modified active identity binding")
	}

	for _, name := range []string{
		".agent-backup",
		".pending-enrollment-notes",
		"notes.txt",
	} {
		data, err := os.ReadFile(
			filepath.Join(dir, name),
		)

		if err != nil {
			t.Fatal(err)
		}

		if string(data) != "preserve" {
			t.Fatal("cleanup modified unrelated file")
		}
	}

	// Repeated cleanup must be harmless.
	if err := CleanupEnrollmentArtifacts(dir); err != nil {
		t.Fatal(err)
	}
}

func TestEnrollmentCleanupOrphanedBinding(t *testing.T) {
	for _, hasCompleted := range []bool{
		false, true,
	} {
		name := "interrupted discard"

		if hasCompleted {
			name = "interrupted finalization"
		}

		t.Run(name, func(t *testing.T) {
			dir, pending, completed :=
				prepareFinalizationTest(t)

			binding := testEnrollmentBinding(
				t, pending,
			)

			if err := SaveEnrollmentBinding(
				dir, binding,
			); err != nil {
				t.Fatal(err)
			}

			if hasCompleted {
				if err := Save(
					dir, completed,
				); err != nil {
					t.Fatal(err)
				}
			}

			// Simulate interruption after pending
			// removal but before binding removal.
			if err := os.Remove(
				filepath.Join(
					dir, PendingFilename,
				),
			); err != nil {
				t.Fatal(err)
			}

			if err := CleanupEnrollmentArtifacts(
				dir,
			); err != nil {
				t.Fatal(err)
			}

			assertCleanupArtifactMissing(
				t, dir, EnrollmentBindingFilename,
			)

			assertCleanupArtifactMissing(
				t, dir, PendingFilename,
			)

			if hasCompleted {
				actual, err := Load(dir)

				if err != nil {
					t.Fatal(err)
				}

				if actual != completed {
					t.Fatal("cleanup changed completed identity")
				}
			} else {
				assertCompletedStateMissing(
					t, dir,
				)

				// The directory is ready for
				// a fresh enrollment.
				replacement := testPendingState(t)

				if err := SavePending(
					dir, replacement,
				); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestEnrollmentCleanupRejectConflictingBinding(
	t *testing.T,
) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	binding := testEnrollmentBinding(
		t, pending,
	)

	binding.InstallationID =
		"different-installation"

	if err := SaveEnrollmentBinding(
		dir, binding,
	); err != nil {
		t.Fatal(err)
	}

	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(
		filepath.Join(dir, PendingFilename),
	); err != nil {
		t.Fatal(err)
	}

	err := CleanupEnrollmentArtifacts(dir)

	if !errors.Is(
		err,
		ErrEnrollmentBindingConflict,
	) {
		t.Fatalf(
			"conflicting binding cleanup accepted: %v",
			err,
		)
	}

	stored, err := LoadEnrollmentBinding(
		dir, pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != binding {
		t.Fatal("conflicting binding was removed")
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("completed identity was modified")
	}
}

func TestEnrollmentCleanupPreserveUnrecoverableCompletion(
	t *testing.T,
) {
	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	release, err := LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	path := filepath.Join(
		dir, ".agent-123",
	)

	const content = "potential recovery information"

	if err := os.WriteFile(
		path,
		[]byte(content),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err = CleanupEnrollmentArtifacts(dir)

	if !errors.Is(
		err,
		ErrUnsafeEnrollmentCleanup,
	) {
		t.Fatalf(
			"unrecoverable completion was discarded: %v",
			err,
		)
	}

	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(actual) != content {
		t.Fatal("potential recovery information was modified")
	}
}

func TestEnrollmentCleanupInterruptedInitialPublication(
	t *testing.T,
) {
	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	release, err := LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// A pending state write interrupted before
	// publication cannot have initiated an RPC.
	for _, name := range []string{
		".pending-enrollment-123",
		".enrollment-binding-456",
	} {
		if err := os.WriteFile(
			filepath.Join(dir, name),
			[]byte("partial write"),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := CleanupEnrollmentArtifacts(dir); err != nil {
		t.Fatal(err)
	}

	assertCleanupArtifactMissing(
		t, dir, ".pending-enrollment-123",
	)

	assertCleanupArtifactMissing(
		t, dir, ".enrollment-binding-456",
	)

	pending := testPendingState(t)

	if err := SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}
}

func TestEnrollmentCleanupRejectUnsafeArtifacts(
	t *testing.T,
) {
	tests := []struct {
		name    string
		prepare func(string) error
	}{
		{
			name: "insecure permissions",
			prepare: func(path string) error {
				if err := os.WriteFile(
					path,
					[]byte("unexpected"),
					0600,
				); err != nil {
					return err
				}

				return os.Chmod(path, 0644)
			},
		},
		{
			name: "directory",
			prepare: func(path string) error {
				return os.Mkdir(path, 0700)
			},
		},
		{
			name: "symbolic link",
			prepare: func(path string) error {
				return os.Symlink(
					filepath.Join(
						filepath.Dir(path),
						PendingFilename,
					),
					path,
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending, _ :=
				prepareFinalizationTest(t)

			path := filepath.Join(
				dir, ".pending-enrollment-123",
			)

			if err := test.prepare(path); err != nil {
				t.Fatal(err)
			}

			err := CleanupEnrollmentArtifacts(dir)

			if !errors.Is(
				err,
				ErrUnsafeEnrollmentCleanup,
			) {
				t.Fatalf(
					"unsafe artifact accepted: %v",
					err,
				)
			}

			if _, err := os.Lstat(path); err != nil {
				t.Fatal("unsafe artifact was removed")
			}

			assertPendingStatePreserved(
				t, dir, pending,
			)
		})
	}
}

func TestEnrollmentCleanupPreservesCorruptRecoveryState(
	t *testing.T,
) {
	dir, pending, _ :=
		prepareFinalizationTest(t)

	path := filepath.Join(
		dir, ".pending-enrollment-123",
	)

	// Retain a complete recovery copy before
	// corrupting the authoritative file.
	data, err := os.ReadFile(
		filepath.Join(dir, PendingFilename),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		path, data, 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(dir, PendingFilename),
		[]byte("invalid pending state"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err = CleanupEnrollmentArtifacts(dir)

	if !errors.Is(err, ErrInvalidPendingState) {
		t.Fatalf(
			"cleanup accepted corrupt pending state: %v",
			err,
		)
	}

	recovery, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(recovery) != string(data) {
		t.Fatal("cleanup destroyed recovery copy")
	}

	// Restore the test fixture and verify that
	// cleanup can safely proceed afterward.
	if err := os.WriteFile(
		filepath.Join(dir, PendingFilename),
		data,
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := CleanupEnrollmentArtifacts(dir); err != nil {
		t.Fatal(err)
	}

	assertCleanupArtifactMissing(
		t, dir, ".pending-enrollment-123",
	)

	assertPendingStatePreserved(
		t, dir, pending,
	)
}
