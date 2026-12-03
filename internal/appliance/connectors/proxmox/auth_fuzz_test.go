package proxmox

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func FuzzNewCredential(f *testing.F) {
	f.Add(
		testTokenID,
		testTokenSecret,
	)

	f.Add("", "")

	f.Add(
		"rackos@pve!monitoring\r\n",
		testTokenSecret,
	)

	f.Add(
		testTokenID,
		"invalid",
	)

	f.Fuzz(func(
		t *testing.T,
		tokenID string,
		secret string,
	) {
		credential, err := NewCredential(
			tokenID,
			secret,
		)

		if err != nil {
			if credential != (Credential{}) ||
				!errors.Is(
					err,
					ErrInvalidCredential,
				) {
				t.Fatal("incorrect credential rejection")
			}

			return
		}

		if err := credential.Validate(); err != nil {
			t.Fatal("constructed credential failed validation")
		}

		authorization, err :=
			credential.authorizationValue()

		if err != nil {
			t.Fatal("validated credential rejected")
		}

		if !strings.HasPrefix(
			authorization,
			authorizationPrefix,
		) {
			t.Fatal("incorrect authorization scheme")
		}

		for index := 0; index < len(authorization); index++ {
			if authorization[index] < 0x21 ||
				authorization[index] > 0x7e {
				t.Fatal("unsafe authorization character accepted")
			}
		}

		encoded, err := EncodeCredential(
			credential,
		)

		if err != nil {
			t.Fatal(err)
		}

		defer clear(encoded)

		decoded, err :=
			DecodeCredential(encoded)

		if err != nil || decoded != credential {
			t.Fatal("credential failed encoding round trip")
		}
	})
}

func FuzzDecodeCredential(f *testing.F) {
	f.Add([]byte{})

	f.Add([]byte("invalid"))

	f.Add(
		append(
			[]byte{credentialVersion},
			[]byte(
				testTokenID+"="+testTokenSecret,
			)...,
		),
	)

	f.Fuzz(func(t *testing.T, encoded []byte) {
		credential, err :=
			DecodeCredential(encoded)

		if err != nil {
			if credential != (Credential{}) ||
				!errors.Is(
					err,
					ErrInvalidCredentialEncoding,
				) {
				t.Fatal("incorrect credential decoding rejection")
			}

			return
		}

		reencoded, err :=
			EncodeCredential(credential)

		if err != nil {
			t.Fatal(err)
		}

		defer clear(reencoded)

		if !bytes.Equal(
			encoded,
			reencoded,
		) {
			t.Fatal("noncanonical credential encoding accepted")
		}
	})
}
