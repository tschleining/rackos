package auth

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/admin"
)

func TestPasswordPolicy(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  error
	}{
		{
			"valid passphrase",
			"purple clouds above the forest",
			nil,
		},
		{
			"minimum length",
			"r7m4v2q8k9z3t6n",
			nil,
		},
		{
			"maximum length",
			strings.Repeat("ab", 64),
			nil,
		},
		{
			"too short",
			strings.Repeat("a", 14),
			ErrPasswordTooShort,
		},
		{
			"too long",
			strings.Repeat("a", 129),
			ErrPasswordTooLong,
		},
		{
			"empty password",
			"",
			ErrPasswordTooShort,
		},
		{
			"spaces only",
			strings.Repeat(" ", 20),
			ErrInvalidPassword,
		},
		{
			"leading and trailing spaces",
			" a valid long passphrase ",
			nil,
		},
		{
			"unicode password",
			"café beneath the mountains",
			nil,
		},
		{
			"unicode character length",
			strings.Repeat("界", 15),
			nil,
		},
		{
			"emoji password",
			strings.Repeat("🌲", 15),
			nil,
		},
		{
			"embedded newline",
			"long password\nwith newline",
			ErrInvalidPassword,
		},
		{
			"embedded null",
			"long password\x00with null",
			ErrInvalidPassword,
		},
		{
			"embedded tab",
			"long password\twith tab",
			ErrInvalidPassword,
		},
		{
			"invalid UTF-8",
			"long password with \xff",
			ErrInvalidPassword,
		},
		{
			"common numeric password",
			"123456789012345",
			ErrCommonPassword,
		},
		{
			"common password case variation",
			"PASSWORDPASSWORD",
			ErrCommonPassword,
		},
		{
			"common password with spaces",
			" passwordpassword ",
			ErrCommonPassword,
		},
		{
			"common RackOS password",
			"rackosadministrator",
			ErrCommonPassword,
		},
		{
			"oversized raw input",
			strings.Repeat(
				"a",
				MaxPasswordInputBytes+1,
			),
			ErrPasswordTooLong,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateNewPassword(
				"admin",
				[]byte(tc.password),
			)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf(
					"got %v, want %v",
					err,
					tc.wantErr,
				)
			}
		})
	}
}

func TestPasswordRejectsUsername(t *testing.T) {
	err := ValidateNewPassword(
		"administrator-account",
		[]byte("ADMINISTRATOR-ACCOUNT"),
	)

	if !errors.Is(err, ErrCommonPassword) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPasswordRejectsInvalidUsername(t *testing.T) {
	err := ValidateNewPassword(
		"invalid username",
		[]byte("a sufficiently long passphrase"),
	)

	if !errors.Is(err, admin.ErrInvalidUsername) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPasswordUnicodeNormalization(t *testing.T) {
	composed := []byte(
		"café beneath the mountains",
	)

	decomposed := []byte(
		"cafe\u0301 beneath the mountains",
	)

	first, err := normalizePassword(composed)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(first)

	second, err := normalizePassword(decomposed)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(second)

	if string(first) != string(second) {
		t.Fatal("equivalent Unicode passwords differ")
	}
}

func TestPasswordNormalizationPreservesSpaces(
	t *testing.T,
) {
	password := []byte(
		" a sufficiently long password ",
	)

	normalized, err := normalizePassword(password)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(normalized)

	if string(normalized) != string(password) {
		t.Fatal("password whitespace was modified")
	}
}

func TestPasswordLengthAfterNormalization(
	t *testing.T,
) {
	password := []byte(
		strings.Repeat("e\u0301", 14),
	)

	err := ValidateNewPassword(
		"admin",
		password,
	)

	if !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("unexpected error: %v", err)
	}
}
func TestEmbeddedPasswordBlocklistCoverage(
	t *testing.T,
) {
	const expectedLineCount = 100_000

	actual := bytes.Count(
		bundledCommonPasswords,
		[]byte{'\n'},
	)

	if actual != expectedLineCount {
		t.Fatalf(
			"expected %d blocklist lines, got %d",
			expectedLineCount,
			actual,
		)
	}

	// Confirm representative entries from
	// the pinned upstream dataset.
	for _, candidate := range []string{
		"password",
		"123456789123456",
		"123456789987654321",
		"1qaz2wsx3edc4rfv",
	} {
		if !isBundledBlockedPassword(
			[]byte(candidate),
		) {
			t.Fatal(
				"expected bundled blocklist entry is missing",
			)
		}
	}
}

func TestExpandedPasswordBlocklist(
	t *testing.T,
) {
	tests := []struct {
		name     string
		password string
	}{
		{
			name:     "common long numeric password",
			password: "123456789123456",
		},
		{
			name:     "common keyboard sequence",
			password: "1qaz2wsx3edc4rfv",
		},
		{
			name:     "case-insensitive dataset comparison",
			password: "1QAZ2WSX3EDC4RFV",
		},
		{
			name:     "dataset entry with surrounding whitespace",
			password: "  123456789123456  ",
		},
		{
			name:     "common password padded to minimum length",
			password: "    password    ",
		},
		{
			name:     "alphabetic sequence",
			password: "abcdefghijklmno",
		},
		{
			name:     "famous passphrase without spaces",
			password: "correcthorsebatterystaple",
		},
		{
			name:     "application-specific password",
			password: "rackosadminpassword",
		},
		{
			name:     "application-specific case variation",
			password: "RACKOSADMINPASSWORD",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateNewPassword(
				"admin",
				[]byte(tc.password),
			)

			if !errors.Is(
				err,
				ErrCommonPassword,
			) {
				t.Fatalf(
					"expected common password rejection, got %v",
					err,
				)
			}
		})
	}
}

func TestPasswordBlocklistUsesWholePasswordComparison(
	t *testing.T,
) {
	tests := []string{
		"violet-orbit-frost-lantern-72",
		"purple clouds above the forest",
		"silver rivers beneath the mountains",
		"café beneath the mountains",
		"mountains surround the rackosadministrator",
		"lantern-passwordpassword-river-83",
	}

	for index, candidate := range tests {
		err := ValidateNewPassword(
			"admin",
			[]byte(candidate),
		)

		if err != nil {
			t.Fatalf(
				"valid candidate %d rejected: %v",
				index,
				err,
			)
		}
	}
}

func TestPasswordBlocklistPreservesInput(
	t *testing.T,
) {
	password := []byte(
		"  1QAZ2WSX3EDC4RFV  ",
	)

	expected := bytes.Clone(password)

	defer clear(password)
	defer clear(expected)

	err := ValidateNewPassword(
		"admin",
		password,
	)

	if !errors.Is(
		err,
		ErrCommonPassword,
	) {
		t.Fatalf(
			"unexpected validation result: %v",
			err,
		)
	}

	if !bytes.Equal(
		password,
		expected,
	) {
		t.Fatal(
			"blocklist validation modified caller input",
		)
	}
}

func TestPasswordBlocklistDoesNotInvalidateExistingCredentials(
	t *testing.T,
) {
	ctx := context.Background()

	// This password is rejected by the new
	// embedded dataset but was not present
	// in the original local blocklist.
	password := []byte(
		"123456789123456",
	)

	defer clear(password)

	err := ValidateNewPassword(
		"admin",
		password,
	)

	if !errors.Is(
		err,
		ErrCommonPassword,
	) {
		t.Fatalf(
			"expected new-password rejection, got %v",
			err,
		)
	}

	_, err = HashPassword(
		ctx,
		"admin",
		password,
	)

	if !errors.Is(
		err,
		ErrCommonPassword,
	) {
		t.Fatalf(
			"hashing accepted a blocked new password: %v",
			err,
		)
	}

	// Construct a synthetic historical
	// credential using the stable hashing
	// scheme without the new-password policy.
	//
	// This models a password accepted before
	// the blocklist was expanded.
	digest := admin.PasswordDigest{
		Scheme: admin.PasswordScheme,
	}

	for i := range digest.Salt {
		digest.Salt[i] = byte(i)
	}

	hash, err := derivePasswordHash(
		ctx,
		password,
		digest.Salt,
	)
	if err != nil {
		t.Fatal(err)
	}

	defer clear(hash[:])

	digest.Hash = hash

	defer clear(digest.Hash[:])

	// Existing credentials must remain
	// verifiable after a blocklist update.
	valid, err := VerifyPassword(
		ctx,
		password,
		digest,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !valid {
		t.Fatal(
			"blocklist expansion invalidated an existing credential",
		)
	}
}

func BenchmarkEmbeddedPasswordBlocklist(
	b *testing.B,
) {
	// An absent candidate requires scanning
	// the entire embedded dataset.
	password := []byte(
		"violet-orbit-frost-lantern-72",
	)

	defer clear(password)

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if isBundledBlockedPassword(
			password,
		) {
			b.Fatal(
				"unexpected blocklist match",
			)
		}
	}
}
