//go:build darwin || linux

package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPrivateStateFileRejectsInvalidFiles(
	t *testing.T,
) {
	invalid := errors.New("invalid private state")

	tests := []struct {
		name    string
		prepare func(string) error
	}{
		{
			name: "empty file",
			prepare: func(path string) error {
				return os.WriteFile(
					path, nil, 0600,
				)
			},
		},
		{
			name: "oversized file",
			prepare: func(path string) error {
				return os.WriteFile(
					path,
					bytes.Repeat([]byte{'a'}, 65),
					0600,
				)
			},
		},
		{
			name: "insecure permissions",
			prepare: func(path string) error {
				return os.WriteFile(
					path,
					[]byte("private"),
					0644,
				)
			},
		},
		{
			name: "directory",
			prepare: func(path string) error {
				return os.Mkdir(path, 0700)
			},
		},
		{
			name: "FIFO",
			prepare: func(path string) error {
				return unix.Mkfifo(path, 0600)
			},
		},
		{
			name: "symbolic link",
			prepare: func(path string) error {
				target := path + ".target"

				if err := os.WriteFile(
					target,
					[]byte("private"),
					0600,
				); err != nil {
					return err
				}

				return os.Symlink(
					target, path,
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(
				t.TempDir(),
				"state.json",
			)

			if err := test.prepare(path); err != nil {
				t.Fatal(err)
			}

			data, err := readPrivateStateFile(
				path,
				64,
				true,
				invalid,
			)

			if !errors.Is(err, invalid) {
				t.Fatalf(
					"expected invalid file rejection: %v",
					err,
				)
			}

			if data != nil {
				t.Fatal("invalid file returned state data")
			}
		})
	}
}

func TestPrivateStateFilePermissionCompatibility(
	t *testing.T,
) {
	path := filepath.Join(
		t.TempDir(), "state.json",
	)

	expected := []byte("private state")

	if err := os.WriteFile(
		path, expected, 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}

	invalid := errors.New("invalid private state")

	data, err := readPrivateStateFile(
		path,
		64,
		false,
		invalid,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(data, expected) {
		t.Fatal("private read-only state changed")
	}

	_, err = readPrivateStateFile(
		path,
		64,
		true,
		invalid,
	)

	if !errors.Is(err, invalid) {
		t.Fatal("exact permission policy accepted read-only file")
	}
}

func TestPrivateStateFileMissing(
	t *testing.T,
) {
	path := filepath.Join(
		t.TempDir(), "missing.json",
	)

	data, err := readPrivateStateFile(
		path,
		64,
		true,
		errors.New("invalid private state"),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"missing file error was not preserved: %v",
			err,
		)
	}

	if data != nil {
		t.Fatal("missing file returned data")
	}
}

func TestCompletedStateRejectOversizedFile(
	t *testing.T,
) {
	saved := testState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := Save(dir, saved); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, Filename)

	if err := os.WriteFile(
		path,
		bytes.Repeat(
			[]byte{'a'},
			maxAgentStateBytes+1,
		),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(dir); err == nil {
		t.Fatal("oversized completed state accepted")
	}
}

func TestCompletedStateRejectSymlink(
	t *testing.T,
) {
	saved := testState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := Save(dir, saved); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, Filename)
	target := path + ".target"

	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(dir); err == nil {
		t.Fatal("symbolic link completed state accepted")
	}
}
