package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEnrollmentBinding(
	t *testing.T,
	pending PendingState,
) EnrollmentBinding {
	t.Helper()

	binding, err := NewEnrollmentBinding(
		pending.RequestID,
		"test-installation",
		1800000000000,
	)

	if err != nil {
		t.Fatal(err)
	}

	return binding
}

func TestEnrollmentBindingSaveAndLoad(t *testing.T) {
	dir, pending, _ := prepareFinalizationTest(t)

	expected := testEnrollmentBinding(
		t, pending,
	)

	if err := SaveEnrollmentBinding(
		dir, expected,
	); err != nil {
		t.Fatal(err)
	}

	actual, err := LoadEnrollmentBinding(
		dir,
		pending.RequestID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if actual != expected {
		t.Fatal("enrollment binding changed after reload")
	}

	path := filepath.Join(
		dir,
		EnrollmentBindingFilename,
	)

	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 {
		t.Fatal("incorrect enrollment binding permissions")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, credential := range []string{
		pending.InvitationToken,
		pending.PendingToken,
		pending.AgentToken,
	} {
		if strings.Contains(
			string(data),
			credential,
		) {
			t.Fatal("binding contains enrollment credentials")
		}
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	assertCompletedStateMissing(t, dir)
}

func TestEnrollmentBindingRejectOverwrite(t *testing.T) {
	dir, pending, _ := prepareFinalizationTest(t)

	original := testEnrollmentBinding(
		t, pending,
	)

	if err := SaveEnrollmentBinding(
		dir, original,
	); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(
		dir,
		EnrollmentBindingFilename,
	)

	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	// Identical publication is idempotent.
	if err := SaveEnrollmentBinding(
		dir, original,
	); err != nil {
		t.Fatal(err)
	}

	changedInstallation := original
	changedInstallation.InstallationID =
		"different-installation"

	changedDeadline := original
	changedDeadline.ExpiresAtMillis++

	changedRequest := original
	changedRequest.RequestID =
		strings.Repeat("f", 32)

	for _, replacement := range []EnrollmentBinding{
		changedInstallation,
		changedDeadline,
		changedRequest,
	} {
		err := SaveEnrollmentBinding(
			dir, replacement,
		)

		if !errors.Is(
			err,
			ErrEnrollmentBindingConflict,
		) {
			t.Fatalf(
				"conflicting binding was accepted: %v",
				err,
			)
		}
	}

	after, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(before, after) {
		t.Fatal("original binding file was replaced")
	}

	actual, err := LoadEnrollmentBinding(
		dir,
		pending.RequestID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if actual != original {
		t.Fatal("original enrollment binding was modified")
	}
}

func TestEnrollmentBindingRequiresPendingState(t *testing.T) {
	pending := testPendingState(t)

	dir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	release, err := LockEnrollment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	binding := testEnrollmentBinding(
		t, pending,
	)

	err = SaveEnrollmentBinding(
		dir, binding,
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"binding created without pending enrollment: %v",
			err,
		)
	}

	_, err = os.Lstat(
		filepath.Join(
			dir,
			EnrollmentBindingFilename,
		),
	)

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected enrollment binding file")
	}
}

func TestEnrollmentBindingValidation(t *testing.T) {
	original := testEnrollmentBinding(
		t,
		testPendingState(t),
	)

	tests := []struct {
		name   string
		mutate func(*EnrollmentBinding)
	}{
		{
			"unsupported version",
			func(b *EnrollmentBinding) {
				b.Version = 2
			},
		},
		{
			"invalid request ID",
			func(b *EnrollmentBinding) {
				b.RequestID = "invalid"
			},
		},
		{
			"missing installation ID",
			func(b *EnrollmentBinding) {
				b.InstallationID = ""
			},
		},
		{
			"oversized installation ID",
			func(b *EnrollmentBinding) {
				b.InstallationID =
					strings.Repeat("a", 129)
			},
		},
		{
			"untrimmed installation ID",
			func(b *EnrollmentBinding) {
				b.InstallationID = " installation"
			},
		},
		{
			"installation control character",
			func(b *EnrollmentBinding) {
				b.InstallationID = "test\ninstallation"
			},
		},
		{
			"invalid expiration timestamp",
			func(b *EnrollmentBinding) {
				b.ExpiresAtMillis = 0
			},
		},
		{
			"out of range expiration",
			func(b *EnrollmentBinding) {
				b.ExpiresAtMillis = 253402300800000
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invalid := original
			test.mutate(&invalid)

			if !errors.Is(
				invalid.Validate(),
				ErrInvalidEnrollmentBinding,
			) {
				t.Fatal("invalid enrollment binding accepted")
			}
		})
	}
}

func TestEnrollmentBindingRejectCorruptFile(t *testing.T) {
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
			"trailing JSON",
			func(data []byte) []byte {
				return append(data, []byte("{}")...)
			},
		},
		{
			"unknown field",
			func(data []byte) []byte {
				return []byte(
					strings.Replace(
						string(data),
						`"version":`,
						`"unexpected": true, "version":`,
						1,
					),
				)
			},
		},
		{
			"oversized file",
			func(_ []byte) []byte {
				return []byte(
					strings.Repeat(
						"a",
						maxEnrollmentBindingBytes+1,
					),
				)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, pending, _ :=
				prepareFinalizationTest(t)

			binding := testEnrollmentBinding(
				t, pending,
			)

			if err := SaveEnrollmentBinding(
				dir, binding,
			); err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(
				dir,
				EnrollmentBindingFilename,
			)

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			corrupt := test.mutate(data)

			if err := os.WriteFile(
				path,
				corrupt,
				0600,
			); err != nil {
				t.Fatal(err)
			}

			_, err = LoadEnrollmentBinding(
				dir,
				pending.RequestID,
			)

			if !errors.Is(
				err,
				ErrInvalidEnrollmentBinding,
			) {
				t.Fatalf(
					"corrupt binding accepted: %v",
					err,
				)
			}

			// Corruption must not silently permit
			// rebinding to another installation.
			err = SaveEnrollmentBinding(
				dir, binding,
			)

			if !errors.Is(
				err,
				ErrInvalidEnrollmentBinding,
			) {
				t.Fatal("corrupt binding was replaced")
			}

			current, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			if string(current) != string(corrupt) {
				t.Fatal("corrupt binding was modified")
			}

			assertPendingStatePreserved(
				t, dir, pending,
			)
		})
	}
}

func TestFinalizePendingRejectBindingConflict(t *testing.T) {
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

	completed.InstallationID =
		"different-installation"

	err := FinalizePending(
		dir,
		pending,
		completed,
	)

	if !errors.Is(
		err,
		ErrEnrollmentBindingConflict,
	) {
		t.Fatalf(
			"conflicting completed identity accepted: %v",
			err,
		)
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	assertCompletedStateMissing(t, dir)

	actual, err := LoadEnrollmentBinding(
		dir,
		pending.RequestID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if actual != binding {
		t.Fatal("failed finalization modified binding")
	}
}

func TestFinalizePendingRecoverWithBinding(t *testing.T) {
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

	// Simulate interruption after agent.json was
	// published but before pending state removal.
	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, Filename)

	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := FinalizePending(
		dir,
		pending,
		completed,
	); err != nil {
		t.Fatal(err)
	}

	after, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}

	if !os.SameFile(before, after) {
		t.Fatal("completed identity was replaced")
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("completed identity changed during recovery")
	}

	for _, name := range []string{
		PendingFilename,
		EnrollmentBindingFilename,
	} {
		_, err := os.Lstat(
			filepath.Join(dir, name),
		)

		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("completed enrollment retained recovery artifact")
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 2 {
		t.Fatal("unexpected enrollment artifacts remain")
	}
}
