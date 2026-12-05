package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCertificateCleanupPreservesState(
	t *testing.T,
) {
	enrolled, dir, _ :=
		certificateStateFixture(t)

	pending, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	saved := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pending,
	}

	if err := SaveCertificateState(
		dir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	canonical := filepath.Join(
		dir,
		CertificateFilename,
	)

	before, err := os.ReadFile(canonical)

	if err != nil {
		t.Fatal(err)
	}

	temporary := filepath.Join(
		dir,
		".agent-tls-123456",
	)

	unrelated := filepath.Join(
		dir,
		".agent-tls-backup",
	)

	if err := os.WriteFile(
		temporary,
		[]byte("interrupted write"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		unrelated,
		[]byte("preserve"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := CleanupCertificateArtifacts(
		dir,
		enrolled,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(temporary); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary credential was not removed")
	}

	after, err := os.ReadFile(canonical)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("authoritative credential state changed")
	}

	content, err := os.ReadFile(unrelated)

	if err != nil {
		t.Fatal(err)
	}

	if string(content) != "preserve" {
		t.Fatal("unrelated file was modified")
	}

	// Cleanup must remain safe when repeated.
	if err := CleanupCertificateArtifacts(
		dir,
		enrolled,
	); err != nil {
		t.Fatal(err)
	}
}

func TestCertificateCleanupInterruptedFirstWrite(
	t *testing.T,
) {
	enrolled, dir, _ :=
		certificateStateFixture(t)

	path := filepath.Join(
		dir,
		".agent-tls-123",
	)

	if err := os.WriteFile(
		path,
		[]byte("partial initial credential"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := CleanupCertificateArtifacts(
		dir,
		enrolled,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted first write was not removed")
	}

	if _, err := LoadCertificateState(
		dir,
		enrolled,
	); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cleanup unexpectedly created certificate state")
	}
}

func TestCertificateCleanupRejectsUnsafeArtifacts(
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
					[]byte("unsafe"),
					0600,
				); err != nil {
					return err
				}

				return os.Chmod(path, 0644)
			},
		},
		{
			name: "symbolic link",
			prepare: func(path string) error {
				return os.Symlink(
					filepath.Join(
						filepath.Dir(path),
						Filename,
					),
					path,
				)
			},
		},
		{
			name: "directory",
			prepare: func(path string) error {
				return os.Mkdir(path, 0700)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enrolled, dir, _ :=
				certificateStateFixture(t)

			safe := filepath.Join(
				dir,
				".agent-tls-111",
			)

			unsafe := filepath.Join(
				dir,
				".agent-tls-222",
			)

			if err := os.WriteFile(
				safe,
				[]byte("temporary"),
				0600,
			); err != nil {
				t.Fatal(err)
			}

			if err := tt.prepare(unsafe); err != nil {
				t.Fatal(err)
			}

			err := CleanupCertificateArtifacts(
				dir,
				enrolled,
			)

			if !errors.Is(
				err,
				ErrUnsafeCertificateCleanup,
			) {
				t.Fatalf(
					"unsafe cleanup accepted: %v",
					err,
				)
			}

			for _, path := range []string{
				safe,
				unsafe,
			} {
				if _, err := os.Lstat(path); err != nil {
					t.Fatal("artifact removed before validation")
				}
			}
		})
	}
}

func TestCertificateCleanupPreservesCorruptState(
	t *testing.T,
) {
	enrolled, dir, _ :=
		certificateStateFixture(t)

	canonical := filepath.Join(
		dir,
		CertificateFilename,
	)

	temporary := filepath.Join(
		dir,
		".agent-tls-123",
	)

	if err := os.WriteFile(
		canonical,
		[]byte("invalid JSON"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		temporary,
		[]byte("potential recovery data"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	err := CleanupCertificateArtifacts(
		dir,
		enrolled,
	)

	if !errors.Is(
		err,
		ErrInvalidCertificateState,
	) {
		t.Fatalf(
			"corrupt certificate state accepted: %v",
			err,
		)
	}

	if _, err := os.Lstat(temporary); err != nil {
		t.Fatal("potential recovery artifact was removed")
	}
}
