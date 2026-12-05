package state

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/pki"
)

func certificateStateFixture(
	t *testing.T,
) (State, string, *pki.AgentIssuer) {
	t.Helper()

	enrolled := testState(t)

	enrolled.InstallationID =
		"00000000-0000-4000-8000-000000000001"

	enrolled.DeviceID =
		"00000000-0000-4000-8000-000000000002"

	applianceDir := t.TempDir()

	_, err := pki.LoadOrCreate(
		applianceDir,
		enrolled.InstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	issuer, err := pki.LoadAgentIssuer(
		applianceDir,
		enrolled.InstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	caPEM, err := os.ReadFile(
		filepath.Join(
			applianceDir,
			"pki",
			pki.CAFilename,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	enrolled.CAPEM = string(caPEM)

	dir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	if err := Save(dir, enrolled); err != nil {
		t.Fatal(err)
	}

	release, err := LockEnrollment(dir)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = release()
	})

	return enrolled, dir, issuer
}

func TestCertificateStatePendingRecovery(
	t *testing.T,
) {
	enrolled, dir, _ :=
		certificateStateFixture(t)

	pending, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	expected := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pending,
	}

	if err := SaveCertificateState(
		dir,
		enrolled,
		expected,
	); err != nil {
		t.Fatal(err)
	}

	actual, err := LoadCertificateState(
		dir,
		enrolled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if actual.Current != nil ||
		actual.Pending == nil ||
		!bytes.Equal(
			actual.Pending.CSRDER,
			pending.CSRDER,
		) ||
		!bytes.Equal(
			actual.Pending.PrivateKeyDER,
			pending.PrivateKeyDER,
		) {
		t.Fatal("pending credentials were changed")
	}

	info, err := os.Stat(
		filepath.Join(
			dir,
			CertificateFilename,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0600 {
		t.Fatal("insecure certificate file permissions")
	}
}

func TestCertificateStateActivation(
	t *testing.T,
) {
	enrolled, dir, issuer :=
		certificateStateFixture(t)

	pending, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	saved := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pending,
	}

	if err := SaveCertificateState(
		dir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	certificate, err := issuer.Issue(
		enrolled.DeviceID,
		pending.CSRDER,
	)

	if err != nil {
		t.Fatal(err)
	}

	saved.Current = &ClientCertificate{
		Generation:     1,
		PrivateKeyDER:  pending.PrivateKeyDER,
		CertificateDER: certificate.Raw,
	}

	saved.Pending = nil

	if err := SaveCertificateState(
		dir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	actual, err := LoadCertificateState(
		dir,
		enrolled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if actual.Current == nil ||
		actual.Current.Generation != 1 ||
		actual.Pending != nil {
		t.Fatal("incorrect activated state")
	}

	pair, err := actual.Current.TLSCertificate(
		enrolled,
		time.Now(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(
		pair.Leaf.Raw,
		certificate.Raw,
	) {
		t.Fatal("incorrect active certificate")
	}

	// An expired certificate must not be
	// accepted for a new TLS connection.
	_, err = actual.Current.TLSCertificate(
		enrolled,
		certificate.NotAfter.Add(time.Second),
	)

	if !errors.Is(
		err,
		ErrInvalidCertificateState,
	) {
		t.Fatal("expired certificate accepted")
	}
}

func TestCertificateStateRejectsMismatchedKey(
	t *testing.T,
) {
	enrolled, _, issuer :=
		certificateStateFixture(t)

	first, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	second, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	certificate, err := issuer.Issue(
		enrolled.DeviceID,
		first.CSRDER,
	)

	if err != nil {
		t.Fatal(err)
	}

	saved := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,

		Current: &ClientCertificate{
			Generation:     1,
			PrivateKeyDER:  second.PrivateKeyDER,
			CertificateDER: certificate.Raw,
		},
	}

	if err := saved.Validate(enrolled); err == nil {
		t.Fatal("mismatched private key accepted")
	}

	saved.Current = nil

	saved.Pending = &CertificateRequest{
		PrivateKeyDER: first.PrivateKeyDER,
		CSRDER:        second.CSRDER,
	}

	if err := saved.Validate(enrolled); err == nil {
		t.Fatal("mismatched CSR accepted")
	}
}

func TestCertificateStateRejectsWrongIdentity(
	t *testing.T,
) {
	enrolled, _, issuer :=
		certificateStateFixture(t)

	pending, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	certificate, err := issuer.Issue(
		"00000000-0000-4000-8000-000000000003",
		pending.CSRDER,
	)

	if err != nil {
		t.Fatal(err)
	}

	saved := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,

		Current: &ClientCertificate{
			Generation:     1,
			PrivateKeyDER:  pending.PrivateKeyDER,
			CertificateDER: certificate.Raw,
		},
	}

	if err := saved.Validate(enrolled); err == nil {
		t.Fatal("wrong device certificate accepted")
	}
}

func TestCertificateStateRejectsInsecureFile(
	t *testing.T,
) {
	enrolled, dir, _ :=
		certificateStateFixture(t)

	pending, err := NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	saved := CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pending,
	}

	if err := SaveCertificateState(
		dir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(
		dir,
		CertificateFilename,
	)

	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadCertificateState(
		dir,
		enrolled,
	); err == nil {
		t.Fatal("insecure credential file accepted")
	}

	if err := SaveCertificateState(
		dir,
		enrolled,
		saved,
	); err == nil {
		t.Fatal("insecure credential state overwritten")
	}
}
