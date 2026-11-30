package state

import (
	"errors"
	"testing"
)

func TestDiscardPendingRejectMismatchedState(t *testing.T) {
	dir, pending, _ := prepareFinalizationTest(t)

	binding := testEnrollmentBinding(t, pending)

	if err := SaveEnrollmentBinding(
		dir, binding,
	); err != nil {
		t.Fatal(err)
	}

	different := pending
	different.Device.Hostname = "different-host"

	err := DiscardPending(
		dir, different, binding,
	)

	if !errors.Is(err, ErrPendingStateMismatch) {
		t.Fatalf("mismatched state accepted: %v", err)
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	changed := binding
	changed.ExpiresAtMillis++

	err = DiscardPending(
		dir, pending, changed,
	)

	if !errors.Is(err, ErrEnrollmentBindingConflict) {
		t.Fatalf("mismatched binding accepted: %v", err)
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	actual, err := LoadEnrollmentBinding(
		dir, pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if actual != binding {
		t.Fatal("failed discard modified identity binding")
	}
}

func TestDiscardPendingProtectCompletedIdentity(t *testing.T) {
	dir, pending, completed :=
		prepareFinalizationTest(t)

	binding := testEnrollmentBinding(t, pending)

	if err := SaveEnrollmentBinding(
		dir, binding,
	); err != nil {
		t.Fatal(err)
	}

	if err := Save(dir, completed); err != nil {
		t.Fatal(err)
	}

	err := DiscardPending(
		dir, pending, binding,
	)

	if !errors.Is(err, ErrAlreadyEnrolled) {
		t.Fatalf("completed identity not protected: %v", err)
	}

	actual, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if actual != completed {
		t.Fatal("discard modified completed identity")
	}

	assertPendingStatePreserved(
		t, dir, pending,
	)

	stored, err := LoadEnrollmentBinding(
		dir, pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if stored != binding {
		t.Fatal("discard modified recovery binding")
	}
}
