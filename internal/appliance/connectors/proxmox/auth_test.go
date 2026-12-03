package proxmox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

// Synthetic test credentials.
//
// These values do not authenticate against
// an actual Proxmox installation.
const (
	testTokenID = "rackos@pve!monitoring"

	testTokenSecret = "01234567-89ab-4def-8123-456789abcdef"
)

func testCredential(t *testing.T) Credential {
	t.Helper()

	credential, err := NewCredential(
		testTokenID,
		testTokenSecret,
	)

	if err != nil {
		t.Fatal(err)
	}

	return credential
}

func TestCredentialValid(t *testing.T) {
	tests := []string{
		"rackos@pve!monitoring",
		"rackos@pam!monitoring",
		"RackOS@Lab-Realm!Read_Only",
		"rackos.monitor@pve!monitoring-01",

		strings.Repeat("a", MaxUsernameBytes) +
			"@" +
			strings.Repeat("b", MaxRealmBytes) +
			"!" +
			strings.Repeat("c", MaxTokenNameBytes),
	}

	for index, tokenID := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			credential, err := NewCredential(
				tokenID,
				testTokenSecret,
			)

			if err != nil {
				t.Fatal("valid credential rejected")
			}

			if err := credential.Validate(); err != nil {
				t.Fatal(err)
			}

			if credential.tokenID != tokenID ||
				credential.secret != testTokenSecret {
				t.Fatal("credential input was modified")
			}
		})
	}
}

func TestCredentialRejectsInvalidTokenID(t *testing.T) {
	tests := []string{
		"",
		"rackos",
		"rackos@pve",
		"rackos!monitoring",
		"@pve!monitoring",
		"rackos@!monitoring",
		"rackos@pve!",
		"rackos@@pve!monitoring",
		"rackos@pve!!monitoring",
		"rackos@pve!monitoring!extra",
		"rackos@pve!monitoring=secret",
		" rackos@pve!monitoring",
		"rackos@pve!monitoring ",
		"rack os@pve!monitoring",
		"rackos@pve!monitoring\r\n",
		"rackos@pve!monitoring\x00",
		"rackos@pve!monitoring\x7f",
		"rackos@pve!monitoring/path",
		"rackos@pve!monitoring\\path",
		"rackos@pve!monitoring%20",
		"rackos@pve!monitoring:secret",
		"rackos@pve!monitoring;extra",
		"rackos@pve!monitoring,extra",
		"rackos@pve!monitoring\"",
		"rackos@pve!monitoring'é",
		"PVEAPIToken=rackos@pve!monitoring",

		strings.Repeat(
			"a",
			MaxUsernameBytes+1,
		) + "@pve!monitoring",

		"rackos@" +
			strings.Repeat(
				"a",
				MaxRealmBytes+1,
			) + "!monitoring",

		"rackos@pve!" +
			strings.Repeat(
				"a",
				MaxTokenNameBytes+1,
			),
	}

	for index, tokenID := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			credential, err := NewCredential(
				tokenID,
				testTokenSecret,
			)

			if credential != (Credential{}) ||
				!errors.Is(err, ErrInvalidCredential) {
				t.Fatal("invalid token ID accepted")
			}
		})
	}
}

func TestCredentialRejectsInvalidTokenSecret(t *testing.T) {
	tests := []string{
		"",
		" ",
		"password",
		"synthetic-token",
		"00000000-0000-0000-0000-000000000000",
		strings.ToUpper(testTokenSecret),
		" " + testTokenSecret,
		testTokenSecret + " ",
		testTokenSecret + "\r\n",
		testTokenSecret + "\x00",
		testTokenSecret + "=",
		testTokenSecret[:35],

		strings.Replace(
			testTokenSecret,
			"-",
			"",
			1,
		),

		strings.Replace(
			testTokenSecret,
			"a",
			"g",
			1,
		),

		strings.Replace(
			testTokenSecret,
			"-",
			"_",
			1,
		),
	}

	for index, secret := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			credential, err := NewCredential(
				testTokenID,
				secret,
			)

			if credential != (Credential{}) ||
				!errors.Is(err, ErrInvalidCredential) {
				t.Fatal("invalid token secret accepted")
			}
		})
	}
}

func TestCredentialZeroValue(t *testing.T) {
	var credential Credential

	if !errors.Is(
		credential.Validate(),
		ErrInvalidCredential,
	) {
		t.Fatal("zero-value credential accepted")
	}

	authorization, err :=
		credential.authorizationValue()

	if authorization != "" ||
		!errors.Is(err, ErrInvalidCredential) {
		t.Fatal("zero-value credential produced authorization")
	}

	encoded, err := EncodeCredential(credential)

	if encoded != nil ||
		!errors.Is(err, ErrInvalidCredential) {
		t.Fatal("zero-value credential was serialized")
	}
}

func TestCredentialAuthorizationValue(t *testing.T) {
	credential := testCredential(t)

	value, err :=
		credential.authorizationValue()

	if err != nil {
		t.Fatal(err)
	}

	expected :=
		"PVEAPIToken=" +
			testTokenID +
			"=" +
			testTokenSecret

	if value != expected {
		t.Fatal("incorrect Proxmox authorization value")
	}
}

func TestCredentialEncodingRoundTrip(t *testing.T) {
	credential := testCredential(t)

	encoded, err := EncodeCredential(
		credential,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	if encoded[0] != credentialVersion {
		t.Fatal("incorrect credential format version")
	}

	decoded, err := DecodeCredential(encoded)

	if err != nil {
		t.Fatal(err)
	}

	if decoded != credential {
		t.Fatal("credential encoding round trip failed")
	}
}

// The fixture below protects the persistent
// credential representation from accidental
// incompatible changes.
func TestCredentialEncodingVersionOne(t *testing.T) {
	credential := testCredential(t)

	encoded, err := EncodeCredential(
		credential,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	expected := append(
		[]byte{1},
		[]byte(
			testTokenID+"="+testTokenSecret,
		)...,
	)

	defer clear(expected)

	if !bytes.Equal(encoded, expected) {
		t.Fatal("version-one credential encoding changed")
	}
}

func TestCredentialEncodingMaximumLength(t *testing.T) {
	tokenID :=
		strings.Repeat("a", MaxUsernameBytes) +
			"@" +
			strings.Repeat("b", MaxRealmBytes) +
			"!" +
			strings.Repeat("c", MaxTokenNameBytes)

	credential, err := NewCredential(
		tokenID,
		testTokenSecret,
	)

	if err != nil {
		t.Fatal(err)
	}

	encoded, err := EncodeCredential(
		credential,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	if len(encoded) != MaxEncodedCredentialBytes {
		t.Fatal("incorrect maximum credential size")
	}

	decoded, err := DecodeCredential(encoded)

	if err != nil || decoded != credential {
		t.Fatal("maximum credential failed round trip")
	}
}

func TestCredentialFitsSharedSecurityLimits(t *testing.T) {
	if MaxEncodedCredentialBytes >
		connectors.MaxCredentialPlaintextBytes {
		t.Fatal("Proxmox credential exceeds encryption limit")
	}

	maxAuthorizationBytes :=
		len(authorizationPrefix) +
			MaxTokenIDBytes +
			1 +
			TokenSecretBytes

	if maxAuthorizationBytes >
		connectors.MaxAuthorizationValueBytes {
		t.Fatal("Proxmox authorization exceeds transport limit")
	}
}

func TestCredentialDecodeRejectsInvalidEncoding(t *testing.T) {
	valid, err := EncodeCredential(
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(valid)

	unsupported := bytes.Clone(valid)
	unsupported[0] = 255

	appended := append(
		bytes.Clone(valid),
		'a',
	)

	tests := [][]byte{
		nil,
		{},
		{credentialVersion},
		unsupported,
		appended,

		[]byte(
			testTokenID + "=" + testTokenSecret,
		),

		append(
			[]byte{credentialVersion},
			[]byte(testTokenID)...,
		),

		append(
			[]byte{credentialVersion},
			[]byte("="+testTokenSecret)...,
		),

		append(
			[]byte{credentialVersion},
			[]byte(testTokenID+"=")...,
		),

		make(
			[]byte,
			MaxEncodedCredentialBytes+1,
		),
	}

	for index, encoded := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			credential, err :=
				DecodeCredential(encoded)

			if credential != (Credential{}) ||
				!errors.Is(
					err,
					ErrInvalidCredentialEncoding,
				) {
				t.Fatal("invalid credential encoding accepted")
			}
		})
	}
}

func TestCredentialDecodeRejectsTruncation(t *testing.T) {
	encoded, err := EncodeCredential(
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	for length := 0; length < len(encoded); length++ {
		credential, err :=
			DecodeCredential(encoded[:length])

		if credential != (Credential{}) ||
			!errors.Is(
				err,
				ErrInvalidCredentialEncoding,
			) {
			t.Fatal("truncated credential encoding accepted")
		}
	}
}

func TestCredentialEncodingInputOwnership(t *testing.T) {
	original := testCredential(t)

	encoded, err := EncodeCredential(original)

	if err != nil {
		t.Fatal(err)
	}

	decoded, err := DecodeCredential(encoded)

	if err != nil {
		t.Fatal(err)
	}

	clear(encoded)

	if decoded != original {
		t.Fatal("input mutation modified decoded credential")
	}

	first, err := EncodeCredential(original)

	if err != nil {
		t.Fatal(err)
	}

	second, err := EncodeCredential(original)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(second)

	clear(first)

	decoded, err = DecodeCredential(second)

	if err != nil || decoded != original {
		t.Fatal("encoded credentials share mutable storage")
	}
}

func TestCredentialDiagnosticRedaction(t *testing.T) {
	credential := testCredential(t)

	for _, format := range []string{
		"%v",
		"%+v",
		"%#v",
		"%s",
		"%q",
		"%x",
	} {
		for _, value := range []any{
			credential,
			&credential,
		} {
			formatted := fmt.Sprintf(
				format,
				value,
			)

			if strings.Contains(
				formatted,
				testTokenID,
			) || strings.Contains(
				formatted,
				testTokenSecret,
			) {
				t.Fatal("credential exposed through formatting")
			}

			if formatted !=
				"[REDACTED PROXMOX CREDENTIAL]" {
				t.Fatal("incorrect credential redaction")
			}
		}
	}
}

func TestCredentialRejectsJSONSerialization(t *testing.T) {
	credential := testCredential(t)

	for _, value := range []any{
		credential,
		&credential,
		Credential{},
	} {
		encoded, err := json.Marshal(value)

		if encoded != nil ||
			!errors.Is(
				err,
				ErrCredentialSerializationProhibited,
			) {
			t.Fatal("credential JSON serialization permitted")
		}
	}
}

func TestCredentialErrorSanitization(t *testing.T) {
	const marker = "synthetic-sensitive-credential"

	_, err := NewCredential(
		marker,
		testTokenSecret,
	)

	if !errors.Is(err, ErrInvalidCredential) ||
		strings.Contains(err.Error(), marker) {
		t.Fatal("token ID validation exposed input")
	}

	_, err = NewCredential(
		testTokenID,
		marker,
	)

	if !errors.Is(err, ErrInvalidCredential) ||
		strings.Contains(err.Error(), marker) {
		t.Fatal("token secret validation exposed input")
	}

	_, err = DecodeCredential(
		[]byte(marker),
	)

	if !errors.Is(
		err,
		ErrInvalidCredentialEncoding,
	) || strings.Contains(
		err.Error(),
		marker,
	) {
		t.Fatal("credential decoding exposed input")
	}
}
