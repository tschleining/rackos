package state

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPendingState(t *testing.T) PendingState {
	t.Helper()

	completed := testState(t)

	invitation := "rackos_enroll_" +
		base64.RawURLEncoding.EncodeToString(
			bytes.Repeat([]byte{1}, 32),
		)

	result, err := NewPending(
		completed.ApplianceAddress,
		completed.CAPEM,
		invitation,
		PendingDeviceInfo{
			Hostname:     "test-host",
			OS:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	return result
}

func TestPendingStateGeneration(t *testing.T) {
	first := testPendingState(t)

	second, err := NewPending(
		first.ApplianceAddress,
		first.CAPEM,
		first.InvitationToken,
		first.Device,
	)

	if err != nil {
		t.Fatal(err)
	}

	if first.RequestID == second.RequestID {
		t.Fatal("duplicate enrollment request identity")
	}

	if first.PendingToken == second.PendingToken {
		t.Fatal("duplicate pending credential")
	}

	if first.AgentToken == second.AgentToken {
		t.Fatal("duplicate monitoring credential")
	}

	pendingSecret := strings.TrimPrefix(
		first.PendingToken,
		"rackos_pending_",
	)

	agentSecret := strings.TrimPrefix(
		first.AgentToken,
		"rackos_agent_",
	)

	if pendingSecret == agentSecret {
		t.Fatal("enrollment credentials are not independent")
	}

	if err := first.Validate(); err != nil {
		t.Fatal(err)
	}

	if err := second.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPendingStateSaveAndLoad(t *testing.T) {
	expected := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := SavePending(dir, expected); err != nil {
		t.Fatal(err)
	}

	actual, err := LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != expected {
		t.Fatal("pending enrollment did not survive reload")
	}

	fileInfo, err := os.Lstat(
		filepath.Join(dir, PendingFilename),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !fileInfo.Mode().IsRegular() ||
		fileInfo.Mode().Perm() != 0600 {
		t.Fatal("incorrect pending state permissions")
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}

	if dirInfo.Mode().Perm() != 0700 {
		t.Fatal("incorrect state directory permissions")
	}

	_, err = os.Lstat(
		filepath.Join(dir, Filename),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pending enrollment created completed state")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 ||
		entries[0].Name() != PendingFilename {
		t.Fatal("unexpected temporary enrollment files remain")
	}
}

func TestPendingStateRejectOverwrite(t *testing.T) {
	original := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := SavePending(dir, original); err != nil {
		t.Fatal(err)
	}

	replacement := original
	replacement.Device.Hostname = "different-host"

	err := SavePending(dir, replacement)

	if !errors.Is(
		err, ErrPendingEnrollmentExists,
	) {
		t.Fatalf("expected overwrite rejection: %v", err)
	}

	actual, err := LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != original {
		t.Fatal("existing pending enrollment was modified")
	}
}

func TestPendingStateRejectCompletedIdentity(t *testing.T) {
	pending := testPendingState(t)
	completed := testState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	err := SavePending(dir, pending)

	if !errors.Is(err, ErrAlreadyEnrolled) {
		t.Fatalf("expected completed identity rejection: %v", err)
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("completed agent identity was modified")
	}

	_, err = os.Lstat(
		filepath.Join(dir, PendingFilename),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pending state created beside existing identity")
	}
}

func TestPendingStateRecoveryWithCompletedIdentity(t *testing.T) {
	pending := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	// Simulate interruption after publishing completed
	// state but before removing pending state.
	completed := State{
		ApplianceAddress:         pending.ApplianceAddress,
		CAPEM:                    pending.CAPEM,
		InstallationID:           "test-installation",
		DeviceID:                 "00000000-0000-4000-8000-000000000001",
		AgentToken:               pending.AgentToken,
		HeartbeatIntervalSeconds: 30,
	}

	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	actualPending, err := LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	actualCompleted, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actualPending != pending ||
		actualCompleted != completed {
		t.Fatal("interrupted publication lost enrollment state")
	}
}

func TestPendingStateValidation(t *testing.T) {
	original := testPendingState(t)

	tests := []struct {
		name   string
		mutate func(*PendingState)
	}{
		{
			"unsupported version",
			func(s *PendingState) {
				s.Version = 2
			},
		},
		{
			"missing appliance address",
			func(s *PendingState) {
				s.ApplianceAddress = ""
			},
		},
		{
			"invalid appliance port",
			func(s *PendingState) {
				s.ApplianceAddress = "127.0.0.1:65536"
			},
		},
		{
			"invalid appliance host",
			func(s *PendingState) {
				s.ApplianceAddress = "bad/host:50051"
			},
		},
		{
			"invalid CA",
			func(s *PendingState) {
				s.CAPEM = "invalid certificate"
			},
		},
		{
			"invalid request identity",
			func(s *PendingState) {
				s.RequestID = "invalid"
			},
		},
		{
			"noncanonical request identity",
			func(s *PendingState) {
				s.RequestID = strings.Repeat("A", 32)
			},
		},
		{
			"invalid invitation credential",
			func(s *PendingState) {
				s.InvitationToken = s.PendingToken
			},
		},
		{
			"invalid pending credential",
			func(s *PendingState) {
				s.PendingToken = s.AgentToken
			},
		},
		{
			"invalid monitoring credential",
			func(s *PendingState) {
				s.AgentToken = s.InvitationToken
			},
		},
		{
			"noncanonical credential encoding",
			func(s *PendingState) {
				s.PendingToken += "="
			},
		},
		{
			"missing hostname",
			func(s *PendingState) {
				s.Device.Hostname = ""
			},
		},
		{
			"control character in hostname",
			func(s *PendingState) {
				s.Device.Hostname = "host\nname"
			},
		},
		{
			"invalid UTF-8 metadata",
			func(s *PendingState) {
				s.Device.Hostname = string(
					[]byte{0xff},
				)
			},
		},
		{
			"oversized architecture",
			func(s *PendingState) {
				s.Device.Architecture =
					strings.Repeat("a", 65)
			},
		},
		{
			"untrimmed metadata",
			func(s *PendingState) {
				s.Device.OS = " linux"
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invalid := original

			test.mutate(&invalid)

			if !errors.Is(
				invalid.Validate(),
				ErrInvalidPendingState,
			) {
				t.Fatal("invalid enrollment state accepted")
			}

			dir := filepath.Join(
				t.TempDir(), "agent",
			)

			err := SavePending(dir, invalid)

			if !errors.Is(
				err, ErrInvalidPendingState,
			) {
				t.Fatalf("invalid state was saved: %v", err)
			}
		})
	}
}

func TestPendingStateRejectInsecurePermissions(t *testing.T) {
	pending := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, PendingFilename)

	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	_, err := LoadPending(dir)

	if !errors.Is(err, ErrInvalidPendingState) {
		t.Fatal("insecure pending state permissions accepted")
	}

	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadPending(dir); err == nil {
		t.Fatal("insecure state directory accepted")
	}

	if err := SavePending(dir, pending); err == nil {
		t.Fatal("state saved in insecure directory")
	}
}

func TestPendingStateRejectSymlink(t *testing.T) {
	pending := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := SavePending(dir, pending); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, PendingFilename)

	target := filepath.Join(
		dir, "original-pending.json",
	)

	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	_, err := LoadPending(dir)

	if !errors.Is(err, ErrInvalidPendingState) {
		t.Fatal("symlink pending state accepted")
	}

	err = SavePending(dir, pending)

	if !errors.Is(
		err, ErrPendingEnrollmentExists,
	) {
		t.Fatal("existing symlink was not protected")
	}
}

func TestPendingStateRejectCorruptFiles(t *testing.T) {
	original := testPendingState(t)

	tests := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{
			"malformed JSON",
			func(_ []byte) []byte {
				return []byte("invalid JSON")
			},
		},
		{
			"additional JSON value",
			func(data []byte) []byte {
				return append(data, []byte("{}")...)
			},
		},
		{
			"unknown field",
			func(data []byte) []byte {
				return bytes.Replace(
					data,
					[]byte(`"version":`),
					[]byte(`"unknown": true, "version":`),
					1,
				)
			},
		},
		{
			"unsupported schema version",
			func(data []byte) []byte {
				return bytes.Replace(
					data,
					[]byte(`"version": 1`),
					[]byte(`"version": 2`),
					1,
				)
			},
		},
		{
			"oversized state",
			func(_ []byte) []byte {
				return bytes.Repeat(
					[]byte{'a'},
					maxPendingStateBytes+1,
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := filepath.Join(
				t.TempDir(), "agent",
			)

			if err := SavePending(
				dir, original,
			); err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(
				dir, PendingFilename,
			)

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			err = os.WriteFile(
				path,
				test.mutate(data),
				0600,
			)

			if err != nil {
				t.Fatal(err)
			}

			_, err = LoadPending(dir)

			if !errors.Is(
				err, ErrInvalidPendingState,
			) {
				t.Fatal("corrupt pending state accepted")
			}

			err = SavePending(dir, original)

			if !errors.Is(
				err, ErrPendingEnrollmentExists,
			) {
				t.Fatal("corrupt pending state was overwritten")
			}
		})
	}
}

func TestPendingStateConcurrentPublication(t *testing.T) {
	first := testPendingState(t)

	second, err := NewPending(
		first.ApplianceAddress,
		first.CAPEM,
		first.InvitationToken,
		first.Device,
	)

	if err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(
		t.TempDir(), "agent",
	)

	type saveResult struct {
		state PendingState
		err   error
	}

	start := make(chan struct{})
	results := make(chan saveResult, 2)

	for _, candidate := range []PendingState{
		first,
		second,
	} {
		go func(candidate PendingState) {
			<-start

			results <- saveResult{
				state: candidate,
				err: SavePending(
					dir, candidate,
				),
			}
		}(candidate)
	}

	close(start)

	var winner PendingState
	var successes int
	var rejections int

	for i := 0; i < 2; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++
			winner = result.state

		case errors.Is(
			result.err,
			ErrPendingEnrollmentExists,
		):
			rejections++

		default:
			t.Fatalf(
				"unexpected publication error: %v",
				result.err,
			)
		}
	}

	if successes != 1 || rejections != 1 {
		t.Fatalf(
			"expected one success and one rejection, got %d and %d",
			successes,
			rejections,
		)
	}

	actual, err := LoadPending(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != winner {
		t.Fatal("concurrent publication replaced winning state")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 ||
		entries[0].Name() != PendingFilename {
		t.Fatal("temporary files remain after publication")
	}
}
