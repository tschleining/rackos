package connectors

import (
	"errors"
	"testing"
)

func FuzzCustomCertificateTrust(f *testing.F) {
	f.Add([]byte{})

	f.Add([]byte("invalid certificate"))

	f.Add([]byte(
		"-----BEGIN CERTIFICATE-----\n" +
			"AAAA\n" +
			"-----END CERTIFICATE-----\n",
	))

	f.Add([]byte(
		"-----BEGIN PRIVATE KEY-----\n" +
			"AAAA\n" +
			"-----END PRIVATE KEY-----\n",
	))

	f.Fuzz(func(t *testing.T, bundle []byte) {
		trust, err :=
			NewCustomCertificateTrust(bundle)

		if err != nil {
			if !errors.Is(
				err,
				ErrInvalidCertificateTrust,
			) {
				t.Fatal(
					"unexpected trust error classification",
				)
			}

			roots, trustErr := trust.tlsRoots()

			if roots != nil ||
				!errors.Is(
					trustErr,
					ErrCertificateTrustUnavailable,
				) {
				t.Fatal(
					"invalid bundle returned usable trust",
				)
			}

			return
		}

		roots, err := trust.tlsRoots()

		if err != nil || roots == nil {
			t.Fatal(
				"valid custom trust did not return explicit roots",
			)
		}
	})
}
