package pki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net/url"
	"testing"
	"time"
)

const (
	agentTestInstallationID = "00000000-0000-4000-8000-000000000001"

	agentTestDeviceID = "00000000-0000-4000-8000-000000000002"
)

func testAgentIssuer(t *testing.T) *AgentIssuer {
	t.Helper()

	dir := t.TempDir()

	if _, err := LoadOrCreate(
		dir,
		agentTestInstallationID,
	); err != nil {
		t.Fatal(err)
	}

	issuer, err := LoadAgentIssuer(
		dir,
		agentTestInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	return issuer
}

func testAgentCSR(
	t *testing.T,
	curve elliptic.Curve,
	template *x509.CertificateRequest,
) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(
		curve,
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	der, err := x509.CreateCertificateRequest(
		rand.Reader,
		template,
		key,
	)

	if err != nil {
		t.Fatal(err)
	}

	return der, key
}

func TestAgentCertificateIssuance(t *testing.T) {
	issuer := testAgentIssuer(t)

	now := time.Now().UTC().
		Truncate(time.Second)

	issuer.clock = func() time.Time {
		return now
	}

	csr, key := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	certificate, err := issuer.Issue(
		agentTestDeviceID,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	publicKey, ok :=
		certificate.PublicKey.(*ecdsa.PublicKey)

	if !ok || !publicKey.Equal(&key.PublicKey) {
		t.Fatal(
			"certificate public key does not match CSR",
		)
	}

	if certificate.IsCA {
		t.Fatal("agent certificate must not be a CA")
	}

	if certificate.SerialNumber.Sign() <= 0 {
		t.Fatal("invalid serial number")
	}

	if certificate.KeyUsage !=
		x509.KeyUsageDigitalSignature {
		t.Fatal("unexpected certificate key usage")
	}

	if len(certificate.ExtKeyUsage) != 1 ||
		certificate.ExtKeyUsage[0] !=
			x509.ExtKeyUsageClientAuth {
		t.Fatal("expected client authentication usage")
	}

	if !certificate.NotAfter.Equal(
		now.Add(AgentCertificateLifetime),
	) {
		t.Fatal("incorrect certificate lifetime")
	}

	identity, err := issuer.Verify(
		certificate,
	)

	if err != nil {
		t.Fatal(err)
	}

	if identity.InstallationID !=
		agentTestInstallationID ||
		identity.DeviceID != agentTestDeviceID {
		t.Fatal("incorrect certificate identity")
	}

	roots := x509.NewCertPool()
	roots.AddCert(issuer.ca)

	// A client certificate must not be usable
	// as an appliance server certificate.
	_, err = certificate.Verify(
		x509.VerifyOptions{
			Roots:       roots,
			CurrentTime: now,

			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageServerAuth,
			},
		},
	)

	if err == nil {
		t.Fatal("agent certificate accepted for server TLS")
	}
}

func TestAgentCertificateRejectsInvalidCSR(
	t *testing.T,
) {
	issuer := testAgentIssuer(t)

	valid, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-1] ^= 0xff

	wrongCurve, _ := testAgentCSR(
		t,
		elliptic.P384(),
		&x509.CertificateRequest{},
	)

	subject, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{
			Subject: pkix.Name{
				CommonName: "unexpected identity",
			},
		},
	)

	dns, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{
			DNSNames: []string{
				"unexpected.example",
			},
		},
	)

	tests := []struct {
		name string
		csr  []byte
	}{
		{"empty", nil},
		{"malformed", []byte("invalid")},
		{"invalid signature", corrupt},
		{"unsupported curve", wrongCurve},
		{"requested subject", subject},
		{"requested DNS identity", dns},
		{
			"oversized",
			make([]byte, MaxAgentCSRBytes+1),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := issuer.Issue(
				agentTestDeviceID,
				tt.csr,
			)

			if !errors.Is(
				err,
				ErrInvalidAgentCSR,
			) {
				t.Fatalf(
					"expected invalid CSR, got %v",
					err,
				)
			}
		})
	}
}

func TestAgentCertificateRejectsInvalidIdentity(
	t *testing.T,
) {
	issuer := testAgentIssuer(t)

	csr, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	for _, id := range []string{
		"",
		"localhost",
		"../device",
		"00000000-0000-0000-0000-000000000000",
		"00000000-0000-4000-8000-00000000000A",
	} {
		_, err := issuer.Issue(id, csr)

		if !errors.Is(
			err,
			ErrInvalidAgentIdentity,
		) {
			t.Fatalf(
				"expected invalid identity for %q",
				id,
			)
		}
	}
}

func TestAgentCertificateIndependentAuthorities(
	t *testing.T,
) {
	first := testAgentIssuer(t)
	second := testAgentIssuer(t)

	csr, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	certificate, err := first.Issue(
		agentTestDeviceID,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := second.Verify(
		certificate,
	); err == nil {
		t.Fatal(
			"independent appliance accepted certificate",
		)
	}
}

func TestAgentCertificateExpiration(t *testing.T) {
	issuer := testAgentIssuer(t)

	now := time.Now().UTC().
		Truncate(time.Second)

	issuer.clock = func() time.Time {
		return now
	}

	csr, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	certificate, err := issuer.Issue(
		agentTestDeviceID,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	now = certificate.NotAfter.Add(
		time.Second,
	)

	if _, err := issuer.Verify(
		certificate,
	); !errors.Is(
		err,
		ErrInvalidAgentCertificate,
	) {
		t.Fatal("expired certificate accepted")
	}
}

func TestAgentCertificateAuthorityLifetime(
	t *testing.T,
) {
	issuer := testAgentIssuer(t)

	csr, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	issuer.clock = func() time.Time {
		return issuer.ca.NotAfter.Add(
			-14 * 24 * time.Hour,
		)
	}

	certificate, err := issuer.Issue(
		agentTestDeviceID,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !certificate.NotAfter.Equal(
		issuer.ca.NotAfter,
	) {
		t.Fatal("certificate outlives issuing authority")
	}

	issuer.clock = func() time.Time {
		return issuer.ca.NotAfter.Add(
			-time.Hour,
		)
	}

	_, err = issuer.Issue(
		agentTestDeviceID,
		csr,
	)

	if !errors.Is(
		err,
		ErrAgentCertificateIssuance,
	) {
		t.Fatal(
			"certificate issued inside renewal window",
		)
	}
}

func TestAgentCertificateNoncanonicalIdentity(
	t *testing.T,
) {
	issuer := testAgentIssuer(t)

	csr, _ := testAgentCSR(
		t,
		elliptic.P256(),
		&x509.CertificateRequest{},
	)

	certificate, err := issuer.Issue(
		agentTestDeviceID,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	expected := certificate.URIs[0].String()

	for _, value := range []string{
		expected + "?unexpected=true",
		expected + "#fragment",
		expected + "/",
		"spiffe://example.com/agent",
		"rackos://00000000-0000-4000-8000-000000000003/agents/" +
			agentTestDeviceID,
	} {
		t.Run(value, func(t *testing.T) {
			uri, err := url.Parse(value)

			if err != nil {
				t.Fatal(err)
			}

			modified := *certificate
			modified.URIs = []*url.URL{uri}

			if _, err := issuer.Identity(
				&modified,
			); err == nil {
				t.Fatal(
					"invalid certificate identity accepted",
				)
			}
		})
	}
}

func TestAgentIssuerDoesNotCreateAuthority(
	t *testing.T,
) {
	_, err := LoadAgentIssuer(
		t.TempDir(),
		agentTestInstallationID,
	)

	if !errors.Is(
		err,
		ErrAgentCertificateIssuance,
	) {
		t.Fatal(
			"expected missing authority rejection",
		)
	}
}
