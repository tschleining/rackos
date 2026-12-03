package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/database"
)

func TestConnectorsCommandHelp(t *testing.T) {
	tests := [][]string{
		{"connectors"},
		{"connectors", "help"},
		{"connectors", "--help"},
		{"connectors", "init-key", "--help"},
	}

	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			if err := run(
				args,
				&stdout,
				&stderr,
			); err != nil {
				t.Fatal(err)
			}

			output := stdout.String()

			if !strings.Contains(output, "init-key") ||
				!strings.Contains(output, "--confirm-offline") {
				t.Fatal("connector help is incomplete")
			}
		})
	}
}

func TestConnectorsCommandInvalidArguments(t *testing.T) {
	tests := [][]string{
		{"connectors", "unknown"},
		{"connectors", "init-key", "--unknown"},
		{"connectors", "init-key", "unexpected"},
		{"connectors", "init-key", "--data-dir", ""},
		{"connectors", "init-key", "--data-dir", "   "},
		{"connectors", "init-key", "--confirm-offline=false"},
	}

	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout bytes.Buffer
			var stderr bytes.Buffer

			err := run(
				args,
				&stdout,
				&stderr,
			)

			if err == nil {
				t.Fatal("invalid connector arguments accepted")
			}

			if stdout.Len() != 0 {
				t.Fatal("invalid command reported success")
			}
		})
	}
}

func TestConnectorsCommandDoesNotEchoInvalidArguments(
	t *testing.T,
) {
	const synthetic = "synthetic-sensitive-argument"

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	err := run(
		[]string{
			"connectors",
			"init-key",
			"--unsupported=" + synthetic,
		},
		&stdout,
		&stderr,
	)

	if err == nil {
		t.Fatal("unsupported argument accepted")
	}

	if strings.Contains(err.Error(), synthetic) ||
		strings.Contains(stdout.String(), synthetic) ||
		strings.Contains(stderr.String(), synthetic) {
		t.Fatal("invalid argument was exposed")
	}
}

func TestConnectorsCommandRequiresOfflineConfirmation(
	t *testing.T,
) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	dir := filepath.Join(t.TempDir(), "data")

	err := run(
		[]string{
			"connectors",
			"init-key",
			"--data-dir", dir,
		},
		&stdout,
		&stderr,
	)

	if err == nil ||
		!strings.Contains(err.Error(), "--confirm-offline") {
		t.Fatal("offline confirmation was not required")
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("rejected command modified appliance storage")
	}
}

func TestConnectorsCommandRequiresExistingDatabase(
	t *testing.T,
) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	dir := filepath.Join(t.TempDir(), "data")

	err := run(
		[]string{
			"connectors",
			"init-key",
			"--confirm-offline",
			"--data-dir", dir,
		},
		&stdout,
		&stderr,
	)

	if err == nil {
		t.Fatal("missing appliance database was accepted")
	}

	path := filepath.Join(
		dir,
		database.Filename,
	)

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("connector command created a database")
	}

	if stdout.Len() != 0 {
		t.Fatal("missing database reported successful initialization")
	}
}
