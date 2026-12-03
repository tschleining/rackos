package connectors

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"
)

// newTestCertificate generates controlled
// certificate fixtures.
//
// No production certificate material or
// external network access is required.
func newTestCertificate(
	t *testing.T,
	name string,
	isCA bool,
	usage x509.KeyUsage,
) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),

		Subject: pkix.Name{
			CommonName: name,
		},

		NotBefore: now.Add(-time.Hour),
		NotAfter:  now.Add(time.Hour),

		IsCA: isCA,

		BasicConstraintsValid: true,

		KeyUsage: usage,
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		template,
		&key.PublicKey,
		key,
	)

	if err != nil {
		t.Fatal(err)
	}

	certificate, err :=
		x509.ParseCertificate(der)

	if err != nil {
		t.Fatal(err)
	}

	encoded := pem.EncodeToMemory(
		&pem.Block{
			Type:  "CERTIFICATE",
			Bytes: der,
		},
	)

	return certificate, key, encoded
}

func newTestCA(
	t *testing.T,
	name string,
) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()

	return newTestCertificate(
		t,
		name,
		true,
		x509.KeyUsageCertSign|
			x509.KeyUsageCRLSign,
	)
}

func verifyTestCertificate(
	certificate *x509.Certificate,
	roots *x509.CertPool,
) error {
	_, err := certificate.Verify(
		x509.VerifyOptions{
			Roots: roots,

			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageAny,
			},
		},
	)

	return err
}

func TestCertificateTrustSystem(t *testing.T) {
	trust := NewSystemCertificateTrust()

	roots, err := trust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if roots != nil {
		t.Fatal(
			"system trust unexpectedly replaced system roots",
		)
	}
}

func TestCertificateTrustZeroValue(t *testing.T) {
	var trust CertificateTrust

	roots, err := trust.tlsRoots()

	if roots != nil ||
		!errors.Is(
			err,
			ErrCertificateTrustUnavailable,
		) {
		t.Fatal(
			"uninitialized certificate trust did not fail closed",
		)
	}
}

func TestCertificateTrustCustomCA(t *testing.T) {
	certificate, _, bundle := newTestCA(
		t,
		"RackOS Connector Test CA",
	)

	trust, err := NewCustomCertificateTrust(
		bundle,
	)

	if err != nil {
		t.Fatal(err)
	}

	roots, err := trust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if roots == nil {
		t.Fatal(
			"custom trust fell back to system roots",
		)
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal(
			"configured CA was not trusted",
		)
	}

	other, _, _ := newTestCA(
		t,
		"Unrelated Test CA",
	)

	if err := verifyTestCertificate(
		other,
		roots,
	); err == nil {
		t.Fatal(
			"unconfigured CA was trusted",
		)
	}
}

func TestCertificateTrustMultipleCAs(t *testing.T) {
	first, _, firstPEM := newTestCA(
		t,
		"First Test CA",
	)

	second, _, secondPEM := newTestCA(
		t,
		"Second Test CA",
	)

	bundle := bytes.Join(
		[][]byte{
			firstPEM,
			secondPEM,
		},
		[]byte("\n"),
	)

	trust, err := NewCustomCertificateTrust(
		bundle,
	)

	if err != nil {
		t.Fatal(err)
	}

	roots, err := trust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	for _, certificate := range []*x509.Certificate{
		first,
		second,
	} {
		if err := verifyTestCertificate(
			certificate,
			roots,
		); err != nil {
			t.Fatal(
				"configured certificate authority rejected",
			)
		}
	}
}

func TestCertificateTrustPEMWhitespace(t *testing.T) {
	_, _, bundle := newTestCA(
		t,
		"Whitespace Test CA",
	)

	tests := [][]byte{
		bundle,

		bytes.TrimSuffix(
			bundle,
			[]byte("\n"),
		),

		bytes.ReplaceAll(
			bundle,
			[]byte("\n"),
			[]byte("\r\n"),
		),

		bytes.Join(
			[][]byte{
				[]byte(" \t\r\n"),
				bundle,
				[]byte("\r\n\t "),
			},
			nil,
		),
	}

	for index, value := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			_, err := NewCustomCertificateTrust(
				value,
			)

			if err != nil {
				t.Fatal(
					"valid certificate bundle rejected",
				)
			}
		})
	}
}

func TestCertificateTrustRejectsInvalidBundles(
	t *testing.T,
) {
	_, _, valid := newTestCA(
		t,
		"Valid Test CA",
	)

	_, _, leaf := newTestCertificate(
		t,
		"Leaf Test Certificate",
		false,
		x509.KeyUsageDigitalSignature,
	)

	_, _, invalidUsage := newTestCertificate(
		t,
		"Invalid CA Usage",
		true,
		x509.KeyUsageDigitalSignature,
	)

	invalidDER := pem.EncodeToMemory(
		&pem.Block{
			Type: "CERTIFICATE",

			Bytes: []byte(
				"invalid certificate DER",
			),
		},
	)

	privateKey := pem.EncodeToMemory(
		&pem.Block{
			Type: "PRIVATE KEY",

			Bytes: []byte(
				"synthetic private key data",
			),
		},
	)

	malformed := []byte(
		"-----BEGIN CERTIFICATE-----\n" +
			"invalid-base64-data\n" +
			"-----END CERTIFICATE-----\n",
	)

	tests := []struct {
		name   string
		bundle []byte
	}{
		{"nil", nil},
		{"empty", []byte{}},
		{"whitespace", []byte(" \r\n\t")},
		{"non PEM data", []byte("invalid")},
		{"invalid DER", invalidDER},
		{"leaf certificate", leaf},
		{"invalid CA key usage", invalidUsage},
		{"private key", privateKey},
		{"malformed PEM", malformed},
		{
			"duplicate certificates",

			bytes.Join(
				[][]byte{valid, valid},
				nil,
			),
		},
		{
			"unexpected leading data",

			bytes.Join(
				[][]byte{
					[]byte("unexpected\n"),
					valid,
				},
				nil,
			),
		},
		{
			"unexpected trailing data",

			bytes.Join(
				[][]byte{
					valid,
					[]byte("unexpected"),
				},
				nil,
			),
		},
		{
			"valid certificate followed by private key",

			bytes.Join(
				[][]byte{valid, privateKey},
				nil,
			),
		},
		{
			"malformed certificate before valid certificate",

			bytes.Join(
				[][]byte{malformed, valid},
				nil,
			),
		},
		{
			"valid certificate before malformed certificate",

			bytes.Join(
				[][]byte{valid, malformed},
				nil,
			),
		},
		{
			"nested begin marker",

			bytes.Join(
				[][]byte{
					[]byte(
						"-----BEGIN CERTIFICATE-----\n",
					),

					valid,
				},
				nil,
			),
		},
		{
			"PEM headers",

			bytes.Replace(
				valid,
				[]byte(
					"-----BEGIN CERTIFICATE-----\n",
				),
				[]byte(
					"-----BEGIN CERTIFICATE-----\n"+
						"Comment: unexpected\n\n",
				),
				1,
			),
		},
		{
			"oversized trust bundle",

			bytes.Repeat(
				[]byte(" "),
				MaxTrustBundleBytes+1,
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			trust, err :=
				NewCustomCertificateTrust(
					tt.bundle,
				)

			if !errors.Is(
				err,
				ErrInvalidCertificateTrust,
			) {
				t.Fatal(
					"invalid certificate bundle accepted",
				)
			}

			roots, err := trust.tlsRoots()

			if roots != nil ||
				!errors.Is(
					err,
					ErrCertificateTrustUnavailable,
				) {
				t.Fatal(
					"invalid bundle returned usable trust",
				)
			}
		})
	}
}

func TestCertificateTrustCertificateLimit(
	t *testing.T,
) {
	var bundle bytes.Buffer

	for index := 0; index < MaxTrustCertificates; index++ {
		_, _, encoded := newTestCA(
			t,
			fmt.Sprintf(
				"Test CA %d",
				index,
			),
		)

		bundle.Write(encoded)
	}

	if _, err := NewCustomCertificateTrust(
		bundle.Bytes(),
	); err != nil {
		t.Fatal(
			"maximum certificate count rejected",
		)
	}

	_, _, extra := newTestCA(
		t,
		"Extra Test CA",
	)

	bundle.Write(extra)

	_, err := NewCustomCertificateTrust(
		bundle.Bytes(),
	)

	if !errors.Is(
		err,
		ErrInvalidCertificateTrust,
	) {
		t.Fatal(
			"certificate count limit was not enforced",
		)
	}
}

func TestCertificateTrustPoolIsolation(t *testing.T) {
	first, _, firstPEM := newTestCA(
		t,
		"Connector A CA",
	)

	second, _, secondPEM := newTestCA(
		t,
		"Connector B CA",
	)

	firstTrust, err :=
		NewCustomCertificateTrust(firstPEM)

	if err != nil {
		t.Fatal(err)
	}

	secondTrust, err :=
		NewCustomCertificateTrust(secondPEM)

	if err != nil {
		t.Fatal(err)
	}

	firstRoots, err := firstTrust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	secondRoots, err := secondTrust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if verifyTestCertificate(
		second,
		firstRoots,
	) == nil {
		t.Fatal(
			"connector A inherited connector B trust",
		)
	}

	if verifyTestCertificate(
		first,
		secondRoots,
	) == nil {
		t.Fatal(
			"connector B inherited connector A trust",
		)
	}

	// Mutating a returned clone must not
	// modify the original trust configuration.
	firstRoots.AddCert(second)

	if err := verifyTestCertificate(
		second,
		firstRoots,
	); err != nil {
		t.Fatal("test pool mutation failed")
	}

	freshRoots, err := firstTrust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if verifyTestCertificate(
		second,
		freshRoots,
	) == nil {
		t.Fatal(
			"returned pool mutated original trust",
		)
	}

	if err := verifyTestCertificate(
		first,
		freshRoots,
	); err != nil {
		t.Fatal(
			"original configured trust was lost",
		)
	}
}

func TestCertificateTrustCopiesInput(t *testing.T) {
	certificate, _, bundle := newTestCA(
		t,
		"Input Isolation Test CA",
	)

	trust, err := NewCustomCertificateTrust(
		bundle,
	)

	if err != nil {
		t.Fatal(err)
	}

	clear(bundle)

	roots, err := trust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal(
			"input mutation modified certificate trust",
		)
	}
}

func TestCertificateTrustInvalidInternalState(
	t *testing.T,
) {
	tests := []CertificateTrust{
		{
			mode: trustModeCustom,
		},
		{
			mode:  trustModeSystem,
			roots: x509.NewCertPool(),
		},
		{
			mode: trustMode(255),
		},
	}

	for index, trust := range tests {
		roots, err := trust.tlsRoots()

		if roots != nil ||
			!errors.Is(
				err,
				ErrCertificateTrustUnavailable,
			) {
			t.Fatalf(
				"invalid trust state %d accepted",
				index,
			)
		}
	}
}

func TestCertificateTrustErrorSanitization(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-value"

	bundle := []byte(
		"-----BEGIN CERTIFICATE-----\n" +
			marker + "\n" +
			"-----END CERTIFICATE-----\n",
	)

	_, err := NewCustomCertificateTrust(
		bundle,
	)

	if !errors.Is(
		err,
		ErrInvalidCertificateTrust,
	) {
		t.Fatal("invalid certificate accepted")
	}

	if strings.Contains(
		err.Error(),
		marker,
	) {
		t.Fatal(
			"certificate parsing exposed supplied data",
		)
	}
}
