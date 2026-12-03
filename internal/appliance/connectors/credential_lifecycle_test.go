package connectors

import (
	"crypto/sha256"
	"errors"
	"math"
	"testing"
)

func testCredentialKeyMetadata(
	t *testing.T,
) CredentialKeyMetadata {
	t.Helper()

	key := testLoadedCredentialKey(t, 0x42)

	metadata, err := NewCredentialKeyMetadata(key)
	if err != nil {
		t.Fatal(err)
	}

	return metadata
}

func TestCredentialKeyMetadataInitialization(t *testing.T) {
	key := testLoadedCredentialKey(t, 0x42)

	metadata, err := NewCredentialKeyMetadata(key)
	if err != nil {
		t.Fatal(err)
	}

	if metadata.Fingerprint != key.Fingerprint {
		t.Fatal("key fingerprint was not preserved")
	}

	if metadata.EncryptionReservations != 0 {
		t.Fatal("new key has nonzero usage accounting")
	}

	if err := metadata.Validate(); err != nil {
		t.Fatal(err)
	}

	remaining, err :=
		metadata.RemainingEncryptionReservations()

	if err != nil ||
		remaining != MaxCredentialEncryptionReservations {
		t.Fatal("incorrect initial encryption budget")
	}
}

func TestCredentialKeyMetadataRejectsInvalidKey(t *testing.T) {
	key := testLoadedCredentialKey(t, 0x42)

	tests := []LoadedCredentialKey{
		{},
		{
			Fingerprint: key.Fingerprint,
		},
		{
			Cipher: key.Cipher,
		},
		{
			Cipher:      &CredentialCipher{},
			Fingerprint: key.Fingerprint,
		},
	}

	for _, invalid := range tests {
		metadata, err :=
			NewCredentialKeyMetadata(invalid)

		if err == nil ||
			metadata != (CredentialKeyMetadata{}) {
			t.Fatal("invalid key returned persistent metadata")
		}
	}
}

func TestCredentialKeyMetadataValidation(t *testing.T) {
	metadata := testCredentialKeyMetadata(t)

	for _, reservations := range []int64{
		0,
		1,
		MaxCredentialEncryptionReservations - 1,
		MaxCredentialEncryptionReservations,
	} {
		modified := metadata

		modified.EncryptionReservations = reservations

		if err := modified.Validate(); err != nil {
			t.Fatalf(
				"valid reservation count %d rejected",
				reservations,
			)
		}
	}
}

func TestCredentialKeyMetadataRejectsInvalidState(t *testing.T) {
	valid := testCredentialKeyMetadata(t)

	tests := []CredentialKeyMetadata{
		{},
		{
			Fingerprint: valid.Fingerprint,

			EncryptionReservations: -1,
		},
		{
			Fingerprint: valid.Fingerprint,

			EncryptionReservations: MaxCredentialEncryptionReservations + 1,
		},
		{
			Fingerprint: valid.Fingerprint,

			EncryptionReservations: math.MaxInt64,
		},
	}

	for index, metadata := range tests {
		if err := metadata.Validate(); !errors.Is(
			err,
			ErrInvalidCredentialKeyMetadata,
		) {
			t.Fatalf(
				"invalid metadata fixture %d accepted",
				index,
			)
		}

		reserved, err := metadata.ReserveEncryption()

		if reserved != (CredentialKeyMetadata{}) ||
			!errors.Is(err, ErrInvalidCredentialKeyMetadata) {
			t.Fatal("invalid metadata permitted encryption reservation")
		}

		remaining, err :=
			metadata.RemainingEncryptionReservations()

		if remaining != 0 ||
			!errors.Is(err, ErrInvalidCredentialKeyMetadata) {
			t.Fatal("invalid metadata returned encryption budget")
		}
	}
}

func TestCredentialKeyMetadataAssociation(t *testing.T) {
	first := testLoadedCredentialKey(t, 0x42)
	second := testLoadedCredentialKey(t, 0x24)

	metadata, err := NewCredentialKeyMetadata(first)
	if err != nil {
		t.Fatal(err)
	}

	protector, err := metadata.Protector(first)

	if err != nil || protector == nil {
		t.Fatal("matching appliance key rejected")
	}

	protector, err = metadata.Protector(second)

	if protector != nil ||
		!errors.Is(err, ErrCredentialKeyMismatch) {
		t.Fatal("mismatched appliance key accepted")
	}
}

func TestCredentialEncryptionReservation(t *testing.T) {
	metadata := testCredentialKeyMetadata(t)

	for expected := int64(1); expected <= 128; expected++ {
		before := metadata

		reserved, err := metadata.ReserveEncryption()

		if err != nil {
			t.Fatal(err)
		}

		if reserved.EncryptionReservations != expected {
			t.Fatal("reservation count did not advance")
		}

		if reserved.Fingerprint != before.Fingerprint {
			t.Fatal("reservation changed key fingerprint")
		}

		if metadata != before {
			t.Fatal("reservation modified input metadata")
		}

		metadata = reserved

		remaining, err :=
			metadata.RemainingEncryptionReservations()

		if err != nil ||
			remaining != MaxCredentialEncryptionReservations-expected {
			t.Fatal("incorrect remaining encryption budget")
		}
	}
}

func TestCredentialEncryptionBudgetExhaustion(t *testing.T) {
	metadata := testCredentialKeyMetadata(t)

	metadata.EncryptionReservations =
		MaxCredentialEncryptionReservations - 1

	final, err := metadata.ReserveEncryption()

	if err != nil {
		t.Fatal("final encryption reservation rejected")
	}

	if final.EncryptionReservations !=
		MaxCredentialEncryptionReservations {
		t.Fatal("incorrect final reservation count")
	}

	remaining, err :=
		final.RemainingEncryptionReservations()

	if err != nil || remaining != 0 {
		t.Fatal("exhausted encryption budget is not zero")
	}

	next, err := final.ReserveEncryption()

	if next != (CredentialKeyMetadata{}) ||
		!errors.Is(err, ErrCredentialEncryptionBudgetExhausted) {
		t.Fatal("exhausted key permitted another reservation")
	}

	if final.EncryptionReservations !=
		MaxCredentialEncryptionReservations {
		t.Fatal("exhausted usage accounting changed")
	}
}

func TestCredentialEncryptionBudgetPreservesDecryption(t *testing.T) {
	key := testLoadedCredentialKey(t, 0x42)

	metadata, err := NewCredentialKeyMetadata(key)
	if err != nil {
		t.Fatal(err)
	}

	protector, err := metadata.Protector(key)
	if err != nil {
		t.Fatal(err)
	}

	connector := validConnector()

	// Construct an existing synthetic credential.
	metadata, err = metadata.ReserveEncryption()
	if err != nil {
		t.Fatal(err)
	}

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	metadata.EncryptionReservations =
		MaxCredentialEncryptionReservations

	protector, err = metadata.Protector(key)

	if err != nil {
		t.Fatal("exhausted budget blocked protector construction")
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal("exhausted budget blocked existing credential")
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("incorrect existing credential")
	}
}

func TestCredentialKeyStartupPlanning(t *testing.T) {
	fresh := testCredentialKeyMetadata(t)

	used := fresh
	used.EncryptionReservations = 5

	exhausted := fresh
	exhausted.EncryptionReservations =
		MaxCredentialEncryptionReservations

	invalid := fresh
	invalid.Fingerprint = [sha256.Size]byte{}

	tests := []struct {
		name     string
		metadata *CredentialKeyMetadata
		history  int64
		storage  CredentialKeyStorageState
		action   CredentialKeyAction
		want     error
	}{
		{
			"uninitialized appliance",
			nil,
			0,
			CredentialKeyStorageAbsent,
			CredentialKeyActionInitializationEligible,
			nil,
		},
		{
			"unassociated key directory",
			nil,
			0,
			CredentialKeyStoragePresent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent,
		},
		{
			"credential history without metadata or key",
			nil,
			1,
			CredentialKeyStorageAbsent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent,
		},
		{
			"credential history without metadata",
			nil,
			1,
			CredentialKeyStoragePresent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent,
		},
		{
			"initialized appliance",
			&fresh,
			0,
			CredentialKeyStoragePresent,
			CredentialKeyActionLoadRequired,
			nil,
		},
		{
			"existing credentials",
			&used,
			2,
			CredentialKeyStoragePresent,
			CredentialKeyActionLoadRequired,
			nil,
		},
		{
			"credentials removed but key retained",
			&used,
			0,
			CredentialKeyStoragePresent,
			CredentialKeyActionLoadRequired,
			nil,
		},
		{
			"exhausted encryption budget",
			&exhausted,
			2,
			CredentialKeyStoragePresent,
			CredentialKeyActionLoadRequired,
			nil,
		},
		{
			"missing initialized key directory",
			&fresh,
			0,
			CredentialKeyStorageAbsent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable,
		},
		{
			"missing key with existing credentials",
			&used,
			2,
			CredentialKeyStorageAbsent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable,
		},
		{
			"invalid persistent metadata",
			&invalid,
			0,
			CredentialKeyStoragePresent,
			CredentialKeyActionBlocked,
			ErrInvalidCredentialKeyMetadata,
		},
		{
			"inconsistent usage accounting",
			&used,
			6,
			CredentialKeyStoragePresent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent,
		},
		{
			"negative credential history",
			nil,
			-1,
			CredentialKeyStorageAbsent,
			CredentialKeyActionBlocked,
			ErrCredentialKeyStateInconsistent,
		},
		{
			"unknown filesystem state",
			nil,
			0,
			CredentialKeyStorageUnknown,
			CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable,
		},
		{
			"unsupported filesystem state",
			nil,
			0,
			CredentialKeyStorageState(255),
			CredentialKeyActionBlocked,
			ErrCredentialKeyUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			action, err := PlanCredentialKeyStartup(
				tt.metadata,
				tt.history,
				tt.storage,
			)

			if action != tt.action {
				t.Fatalf(
					"expected action %d, got %d",
					tt.action,
					action,
				)
			}

			if !errors.Is(err, tt.want) {
				t.Fatalf(
					"expected %v, got %v",
					tt.want,
					err,
				)
			}
		})
	}
}

func TestNextCredentialGeneration(t *testing.T) {
	tests := []struct {
		current int64
		want    int64
	}{
		{0, 1},
		{1, 2},
		{2, 3},
		{100, 101},
		{math.MaxInt64 - 1, math.MaxInt64},
	}

	for _, tt := range tests {
		next, err := NextCredentialGeneration(tt.current)

		if err != nil || next != tt.want {
			t.Fatalf(
				"generation %d: expected %d, got %d",
				tt.current,
				tt.want,
				next,
			)
		}
	}
}

func TestNextCredentialGenerationRejectsInvalidState(t *testing.T) {
	for _, current := range []int64{
		-1,
		math.MinInt64,
	} {
		next, err := NextCredentialGeneration(current)

		if next != 0 ||
			!errors.Is(err, ErrInvalidCredentialGeneration) {
			t.Fatal("invalid credential generation accepted")
		}
	}
}

func TestNextCredentialGenerationExhaustion(t *testing.T) {
	next, err := NextCredentialGeneration(math.MaxInt64)

	if next != 0 ||
		!errors.Is(err, ErrCredentialGenerationExhausted) {
		t.Fatal("credential generation overflow was not prevented")
	}
}
