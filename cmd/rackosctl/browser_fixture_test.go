package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/discovery"
)

// TestPrepareConsoleBrowserFixture initializes
// a disposable appliance for browser testing.
//
// This helper is available only in the Go test
// executable. It is not a production CLI command.
func TestPrepareConsoleBrowserFixture(
	t *testing.T,
) {
	root, enabled := os.LookupEnv(
		"RACKOS_E2E_FIXTURE_ROOT",
	)

	if !enabled {
		t.Skip("browser fixture initialization not requested")
	}

	if !filepath.IsAbs(root) {
		t.Fatal("fixture root must be an absolute path")
	}

	info, err := os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}

	if !info.IsDir() ||
		info.Mode().Perm()&0077 != 0 {
		t.Fatal(
			"fixture root must be a private directory",
		)
	}

	applianceDir := filepath.Join(
		root,
		"appliance",
	)

	// Refuse to initialize an existing directory.
	// This prevents accidentally modifying an
	// existing appliance installation.
	if err := os.Mkdir(
		applianceDir,
		0700,
	); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.Open(
		ctx,
		applianceDir,
	)
	if err != nil {
		t.Fatal(err)
	}

	if os.Getenv("RACKOS_E2E_SUITE") == "management" {
		repository := discovery.NewRepository(db)

		job, err := repository.Create(
			ctx,
			"192.168.254.10/31",
		)
		if err != nil {
			t.Fatal(err)
		}

		result := discovery.ScanResult{
			Network: netip.MustParsePrefix(job.Network),

			StartedAt:   job.StartedAt,
			CompletedAt: job.StartedAt,

			Hosts: []discovery.HostResult{
				{
					Address: netip.MustParseAddr(
						"192.168.254.10",
					),
					Observed: true,
					Ports: []discovery.PortResult{
						{Port: 22, State: discovery.ProbeRefused},
						{Port: 80, State: discovery.ProbeRefused},
						{Port: 443, State: discovery.ProbeOpen},
						{Port: 445, State: discovery.ProbeRefused},
						{Port: 3389, State: discovery.ProbeRefused},
						{Port: 8006, State: discovery.ProbeRefused},
					},
				},
				{
					Address: netip.MustParseAddr(
						"192.168.254.11",
					),
					Observed: false,
					Ports: []discovery.PortResult{
						{
							Port:  22,
							State: discovery.ProbePolicyDenied,
						},
					},
				},
			},
		}

		if err := repository.Finish(
			ctx,
			job.ID,
			discovery.JobCompleted,
			discovery.FailureNone,
			&result,
		); err != nil {
			t.Fatal(err)
		}

		// Simulate a job left behind by an
		// unexpected appliance process exit.
		if _, err := repository.Create(
			ctx,
			"192.168.254.20/32",
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Generate a unique synthetic password for
	// every isolated browser-test appliance.
	var entropy [24]byte

	if _, err := rand.Read(entropy[:]); err != nil {
		t.Fatal(err)
	}
	defer clear(entropy[:])

	password := make(
		[]byte,
		hex.EncodedLen(len(entropy)),
	)
	defer clear(password)

	hex.Encode(
		password,
		entropy[:],
	)

	const username = "admin"

	// Exercise the existing administrator CLI
	// implementation using its test prompt seam.
	//
	// Password policy, hashing, persistence and
	// administrative auditing remain unchanged.
	err = runAdminWithPrompt(
		ctx,
		[]string{
			"init",
			"--username", username,
			"--confirm-offline",
			"--data-dir", applianceDir,
		},
		io.Discard,
		io.Discard,
		func(
			_ io.Writer,
			_ string,
		) ([]byte, error) {
			return bytes.Clone(password), nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := runConnectors(
		ctx,
		[]string{
			"init-key",
			"--confirm-offline",
			"--data-dir", applianceDir,
		},
		io.Discard,
		io.Discard,
	); err != nil {
		t.Fatal(err)
	}

	// Transfer synthetic credentials through
	// a private file rather than environment
	// variables or command-line arguments.
	credentialsPath := filepath.Join(
		root,
		"credentials.json",
	)

	file, err := os.OpenFile(
		credentialsPath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	credentials := struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{
		Username: username,
		Password: string(password),
	}

	encodeErr := json.NewEncoder(file).
		Encode(credentials)

	closeErr := file.Close()

	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	if closeErr != nil {
		t.Fatal(closeErr)
	}
}
