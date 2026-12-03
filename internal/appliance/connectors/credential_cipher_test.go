package connectors

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
)

func testCredentialBinding() CredentialBinding {
	return CredentialBinding{
		ConnectorID: "00000000-0000-4000-8000-000000000001",

		Type: TypeProxmox,

		Address: netip.MustParseAddr(
			"192.168.1.20",
		),

		Port:       8006,
		ServerName: "pve01.home.arpa",

		TrustDigest: sha256.Sum256(
			[]byte("synthetic test trust configuration"),
		),

		Generation: 1,
	}
}

// Synthetic deterministic keys are used only
// for controlled regression tests.
func testCredentialCipher(
	t *testing.T,
) *CredentialCipher {
	t.Helper()

	key := bytes.Repeat(
		[]byte{0x42},
		CredentialKeyBytes,
	)

	credentials, err := NewCredentialCipher(key)

	clear(key)

	if err != nil {
		t.Fatal(err)
	}

	return credentials
}

func TestCredentialCipherInvalidKeyLength(
	t *testing.T,
) {
	for _, length := range []int{
		0,
		1,
		16,
		24,
		31,
		33,
		64,
	} {
		credentials, err := NewCredentialCipher(
			make([]byte, length),
		)

		if credentials != nil ||
			!errors.Is(err, ErrInvalidCredentialKey) {
			t.Fatalf(
				"invalid key length %d accepted",
				length,
			)
		}
	}
}

func TestCredentialCipherZeroValue(t *testing.T) {
	var zero CredentialCipher

	for _, credentials := range []*CredentialCipher{
		nil,
		&zero,
	} {
		binding := testCredentialBinding()

		envelope, err := credentials.Seal(
			binding,
			[]byte("synthetic credential"),
		)

		if envelope != nil ||
			!errors.Is(
				err,
				ErrCredentialCipherUnavailable,
			) {
			t.Fatal(
				"uninitialized cipher accepted encryption",
			)
		}

		plaintext, err := credentials.Open(
			binding,
			[]byte("synthetic envelope"),
		)

		if plaintext != nil ||
			!errors.Is(
				err,
				ErrCredentialCipherUnavailable,
			) {
			t.Fatal(
				"uninitialized cipher accepted decryption",
			)
		}
	}
}

func TestCredentialCipherRoundTrip(t *testing.T) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	plaintext := []byte(
		"synthetic-proxmox-token-secret",
	)

	envelope, err := credentials.Seal(
		binding,
		plaintext,
	)

	if err != nil {
		t.Fatal(err)
	}

	if envelope[0] != credentialEnvelopeVersion {
		t.Fatal("incorrect envelope version")
	}

	if len(envelope) !=
		len(plaintext)+credentialEnvelopeOverhead {
		t.Fatal("incorrect encrypted envelope length")
	}

	if bytes.Contains(envelope, plaintext) {
		t.Fatal("plaintext exposed in encrypted envelope")
	}

	decrypted, err := credentials.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(decrypted)

	if !bytes.Equal(decrypted, plaintext) {
		t.Fatal("decrypted credential differs")
	}
}

func TestCredentialCipherIndependentInstances(
	t *testing.T,
) {
	first := testCredentialCipher(t)

	second := testCredentialCipher(t)

	binding := testCredentialBinding()

	plaintext := []byte("synthetic credential")

	envelope, err := first.Seal(
		binding,
		plaintext,
	)

	if err != nil {
		t.Fatal(err)
	}

	decrypted, err := second.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(decrypted)

	if !bytes.Equal(decrypted, plaintext) {
		t.Fatal(
			"credential could not be decrypted after cipher reconstruction",
		)
	}
}

func TestCredentialCipherRandomNonces(t *testing.T) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	plaintext := []byte("synthetic credential")

	seen := make(
		map[[credentialNonceBytes]byte]struct{},
	)

	for index := 0; index < 128; index++ {
		envelope, err := credentials.Seal(
			binding,
			plaintext,
		)

		if err != nil {
			t.Fatal(err)
		}

		var nonce [credentialNonceBytes]byte

		copy(
			nonce[:],
			envelope[1:1+credentialNonceBytes],
		)

		if _, exists := seen[nonce]; exists {
			t.Fatal("duplicate credential nonce")
		}

		seen[nonce] = struct{}{}

		decrypted, err := credentials.Open(
			binding,
			envelope,
		)

		if err != nil {
			t.Fatal(err)
		}

		equal := bytes.Equal(
			decrypted,
			plaintext,
		)

		clear(decrypted)

		if !equal {
			t.Fatal("incorrect decrypted credential")
		}
	}
}

func TestCredentialCipherRejectsWrongKey(t *testing.T) {
	credentials := testCredentialCipher(t)

	otherKey := bytes.Repeat(
		[]byte{0x24},
		CredentialKeyBytes,
	)

	other, err := NewCredentialCipher(otherKey)

	clear(otherKey)

	if err != nil {
		t.Fatal(err)
	}

	binding := testCredentialBinding()

	envelope, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	plaintext, err := other.Open(
		binding,
		envelope,
	)

	if plaintext != nil ||
		!errors.Is(
			err,
			ErrCredentialDecryptionFailed,
		) {
		t.Fatal("incorrect encryption key accepted")
	}
}

func TestCredentialCipherRejectsTampering(
	t *testing.T,
) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	envelope, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	// Modify each envelope byte individually,
	// including the version, nonce, ciphertext,
	// and authentication tag.
	for index := range envelope {
		modified := bytes.Clone(envelope)

		modified[index] ^= 0x01

		plaintext, err := credentials.Open(
			binding,
			modified,
		)

		if plaintext != nil ||
			!errors.Is(
				err,
				ErrCredentialDecryptionFailed,
			) {
			t.Fatalf(
				"modified envelope byte %d accepted",
				index,
			)
		}
	}
}

func TestCredentialCipherRejectsTruncation(
	t *testing.T,
) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	envelope, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	for length := 0; length < len(envelope); length++ {
		plaintext, err := credentials.Open(
			binding,
			envelope[:length],
		)

		if plaintext != nil ||
			!errors.Is(
				err,
				ErrCredentialDecryptionFailed,
			) {
			t.Fatalf(
				"truncated envelope length %d accepted",
				length,
			)
		}
	}
}

func TestCredentialCipherRejectsAppendedData(
	t *testing.T,
) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	envelope, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	envelope = append(envelope, 0x01)

	plaintext, err := credentials.Open(
		binding,
		envelope,
	)

	if plaintext != nil ||
		!errors.Is(
			err,
			ErrCredentialDecryptionFailed,
		) {
		t.Fatal("envelope with appended data accepted")
	}
}

func TestCredentialCipherBindingIsolation(t *testing.T) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	envelope, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		mutate func(*CredentialBinding)
	}{
		{
			"different connector identity",
			func(b *CredentialBinding) {
				b.ConnectorID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"different destination address",
			func(b *CredentialBinding) {
				b.Address = netip.MustParseAddr(
					"192.168.1.21",
				)
			},
		},
		{
			"different destination port",
			func(b *CredentialBinding) {
				b.Port = 8443
			},
		},
		{
			"different TLS identity",
			func(b *CredentialBinding) {
				b.ServerName = "pve02.home.arpa"
			},
		},
		{
			"IP TLS identity",
			func(b *CredentialBinding) {
				b.ServerName = ""
			},
		},
		{
			"different certificate trust",
			func(b *CredentialBinding) {
				b.TrustDigest = sha256.Sum256(
					[]byte("different synthetic trust"),
				)
			},
		},
		{
			"different credential generation",
			func(b *CredentialBinding) {
				b.Generation++
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modified := binding

			tt.mutate(&modified)

			if err := modified.Validate(); err != nil {
				t.Fatal(
					"invalid binding isolation fixture",
				)
			}

			plaintext, err := credentials.Open(
				modified,
				envelope,
			)

			if plaintext != nil ||
				!errors.Is(
					err,
					ErrCredentialDecryptionFailed,
				) {
				t.Fatal(
					"credential accepted under different binding",
				)
			}
		})
	}

	// Failed attempts with alternate bindings
	// must not alter the original envelope.
	plaintext, err := credentials.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(plaintext)

	if string(plaintext) != "synthetic credential" {
		t.Fatal("original encrypted credential changed")
	}
}

func TestCredentialBindingValidation(t *testing.T) {
	binding := testCredentialBinding()

	if err := binding.Validate(); err != nil {
		t.Fatal(err)
	}

	binding.Generation = math.MaxInt64
	binding.ServerName = ""

	if err := binding.Validate(); err != nil {
		t.Fatal(
			"valid boundary credential binding rejected",
		)
	}
}

func TestCredentialBindingRejectsInvalidValues(
	t *testing.T,
) {
	tests := []struct {
		name   string
		mutate func(*CredentialBinding)
	}{
		{
			"invalid connector identity",
			func(b *CredentialBinding) {
				b.ConnectorID = "invalid"
			},
		},
		{
			"unsupported connector type",
			func(b *CredentialBinding) {
				b.Type = "unsupported"
			},
		},
		{
			"unset destination",
			func(b *CredentialBinding) {
				b.Address = netip.Addr{}
			},
		},
		{
			"public destination",
			func(b *CredentialBinding) {
				b.Address = netip.MustParseAddr(
					"8.8.8.8",
				)
			},
		},
		{
			"loopback destination",
			func(b *CredentialBinding) {
				b.Address = netip.MustParseAddr(
					"127.0.0.1",
				)
			},
		},
		{
			"mapped IPv4 destination",
			func(b *CredentialBinding) {
				b.Address = netip.MustParseAddr(
					"::ffff:192.168.1.20",
				)
			},
		},
		{
			"zero destination port",
			func(b *CredentialBinding) {
				b.Port = 0
			},
		},
		{
			"invalid TLS identity",
			func(b *CredentialBinding) {
				b.ServerName = "PVE01.home.arpa"
			},
		},
		{
			"missing certificate trust digest",
			func(b *CredentialBinding) {
				b.TrustDigest = [sha256.Size]byte{}
			},
		},
		{
			"zero credential generation",
			func(b *CredentialBinding) {
				b.Generation = 0
			},
		},
		{
			"negative credential generation",
			func(b *CredentialBinding) {
				b.Generation = -1
			},
		},
	}

	credentials := testCredentialCipher(t)

	envelope, err := credentials.Seal(
		testCredentialBinding(),
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binding := testCredentialBinding()

			tt.mutate(&binding)

			if err := binding.Validate(); !errors.Is(
				err,
				ErrInvalidCredentialBinding,
			) {
				t.Fatal("invalid binding accepted")
			}

			sealed, err := credentials.Seal(
				binding,
				[]byte("synthetic credential"),
			)

			if sealed != nil ||
				!errors.Is(
					err,
					ErrInvalidCredentialBinding,
				) {
				t.Fatal(
					"encryption accepted invalid binding",
				)
			}

			plaintext, err := credentials.Open(
				binding,
				envelope,
			)

			if plaintext != nil ||
				!errors.Is(
					err,
					ErrInvalidCredentialBinding,
				) {
				t.Fatal(
					"decryption accepted invalid binding",
				)
			}
		})
	}
}

func TestCredentialCipherPlaintextLimits(
	t *testing.T,
) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	for _, plaintext := range [][]byte{
		nil,
		{},
		make([]byte, MaxCredentialPlaintextBytes+1),
	} {
		envelope, err := credentials.Seal(
			binding,
			plaintext,
		)

		if envelope != nil ||
			!errors.Is(
				err,
				ErrInvalidCredentialPlaintext,
			) {
			t.Fatal("invalid plaintext size accepted")
		}
	}

	maximum := bytes.Repeat(
		[]byte{0x42},
		MaxCredentialPlaintextBytes,
	)

	envelope, err := credentials.Seal(
		binding,
		maximum,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(envelope) != MaxCredentialEnvelopeBytes {
		t.Fatal("incorrect maximum envelope size")
	}

	plaintext, err := credentials.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(plaintext)

	if !bytes.Equal(plaintext, maximum) {
		t.Fatal("maximum plaintext failed round trip")
	}
}

func TestCredentialCipherEnvelopeLimits(t *testing.T) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	tests := [][]byte{
		nil,
		{},
		make([]byte, credentialEnvelopeOverhead),
		make([]byte, MaxCredentialEnvelopeBytes+1),
	}

	for index, envelope := range tests {
		plaintext, err := credentials.Open(
			binding,
			envelope,
		)

		if plaintext != nil ||
			!errors.Is(
				err,
				ErrCredentialDecryptionFailed,
			) {
			t.Fatalf(
				"invalid envelope fixture %d accepted",
				index,
			)
		}
	}
}

func TestCredentialCipherInputOwnership(t *testing.T) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	plaintext := []byte("synthetic credential")

	original := bytes.Clone(plaintext)

	envelope, err := credentials.Seal(
		binding,
		plaintext,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(plaintext, original) {
		t.Fatal("encryption modified caller plaintext")
	}

	clear(plaintext)

	savedEnvelope := bytes.Clone(envelope)

	decrypted, err := credentials.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(decrypted, original) {
		t.Fatal(
			"plaintext mutation affected encrypted credential",
		)
	}

	clear(decrypted)

	if !bytes.Equal(envelope, savedEnvelope) {
		t.Fatal(
			"decrypted plaintext shared envelope storage",
		)
	}

	clear(original)
}

func TestCredentialCipherConcurrentOperations(
	t *testing.T,
) {
	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	for index := 0; index < 16; index++ {
		t.Run("concurrent", func(t *testing.T) {
			t.Parallel()

			plaintext := []byte("synthetic credential")

			envelope, err := credentials.Seal(
				binding,
				plaintext,
			)

			if err != nil {
				t.Fatal(err)
			}

			decrypted, err := credentials.Open(
				binding,
				envelope,
			)

			if err != nil {
				t.Fatal(err)
			}

			defer clear(decrypted)

			if !bytes.Equal(decrypted, plaintext) {
				t.Fatal(
					"concurrent credential operation failed",
				)
			}
		})
	}
}

func TestCredentialCipherErrorSanitization(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-credential"

	credentials := testCredentialCipher(t)

	binding := testCredentialBinding()

	_, err := credentials.Open(
		binding,
		[]byte(marker),
	)

	if !errors.Is(
		err,
		ErrCredentialDecryptionFailed,
	) {
		t.Fatal("invalid envelope accepted")
	}

	if strings.Contains(err.Error(), marker) {
		t.Fatal("credential data exposed in error")
	}

	binding.ServerName = "https://" + marker

	_, err = credentials.Seal(
		binding,
		[]byte(marker),
	)

	if !errors.Is(
		err,
		ErrInvalidCredentialBinding,
	) {
		t.Fatal("invalid credential binding accepted")
	}

	if strings.Contains(err.Error(), marker) {
		t.Fatal("binding data exposed in error")
	}
}

func FuzzCredentialCipherOpen(f *testing.F) {
	key := bytes.Repeat(
		[]byte{0x42},
		CredentialKeyBytes,
	)

	credentials, err := NewCredentialCipher(key)

	clear(key)

	if err != nil {
		f.Fatal(err)
	}

	binding := testCredentialBinding()

	valid, err := credentials.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		f.Fatal(err)
	}

	f.Add([]byte{})
	f.Add([]byte("invalid envelope"))
	f.Add(valid)

	f.Fuzz(func(t *testing.T, envelope []byte) {
		plaintext, err := credentials.Open(
			binding,
			envelope,
		)

		if err != nil {
			if !errors.Is(
				err,
				ErrCredentialDecryptionFailed,
			) {
				t.Fatal(
					"unexpected decryption error classification",
				)
			}

			if plaintext != nil {
				t.Fatal(
					"failed decryption returned plaintext",
				)
			}

			return
		}

		defer clear(plaintext)

		if len(plaintext) == 0 ||
			len(plaintext) > MaxCredentialPlaintextBytes {
			t.Fatal(
				"decryption returned invalid plaintext length",
			)
		}
	})
}
