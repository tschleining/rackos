package credentials

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/pki"
)

const certificateTestInstallationID = "00000000-0000-4000-8000-000000000001"

func testCertificateRegistry(
	t *testing.T,
) (*CertificateRegistry, string, string) {
	t.Helper()

	db := testDatabase(t)
	dir := t.TempDir()

	_, err := pki.LoadOrCreate(
		dir,
		certificateTestInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	issuer, err := pki.LoadAgentIssuer(
		dir,
		certificateTestInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	token, err := issueCredential(
		t.Context(),
		db,
		deviceID1,
	)

	if err != nil {
		t.Fatal(err)
	}

	return NewCertificateRegistry(
		db,
		issuer,
	), token, dir
}

func testCertificateCSR(
	t *testing.T,
) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		t.Fatal(err)
	}

	csr, err := x509.CreateCertificateRequest(
		rand.Reader,
		&x509.CertificateRequest{},
		key,
	)

	if err != nil {
		t.Fatal(err)
	}

	return csr
}

func authenticateTestCertificate(
	t *testing.T,
	registry *CertificateRegistry,
	deviceID string,
	token string,
	certificate *x509.Certificate,
) error {
	t.Helper()

	tx, err := registry.db.BeginTx(
		t.Context(),
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	return registry.Authenticate(
		t.Context(),
		tx,
		deviceID,
		token,
		certificate,
	)
}

func TestCertificateRegistryProvision(t *testing.T) {
	registry, token, _ :=
		testCertificateRegistry(t)

	csr := testCertificateCSR(t)

	created, err := registry.Provision(
		t.Context(),
		deviceID1,
		token,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	if created.Generation != 1 ||
		created.Certificate == nil {
		t.Fatal("invalid initial registration")
	}

	if err := authenticateTestCertificate(
		t,
		registry,
		deviceID1,
		token,
		created.Certificate,
	); err != nil {
		t.Fatal(err)
	}

	// Reconstruct the registry to ensure recovery
	// depends on persisted data, not process memory.
	registry = NewCertificateRegistry(
		registry.db,
		registry.issuer,
	)

	retried, err := registry.Provision(
		t.Context(),
		deviceID1,
		token,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	if retried.Generation != 1 ||
		!bytes.Equal(
			retried.Certificate.Raw,
			created.Certificate.Raw,
		) {
		t.Fatal("provisioning retry issued another certificate")
	}

	_, err = registry.Provision(
		t.Context(),
		deviceID1,
		token,
		testCertificateCSR(t),
	)

	if !errors.Is(
		err,
		ErrCertificateConflict,
	) {
		t.Fatalf(
			"bearer-only replacement accepted: %v",
			err,
		)
	}
}

func TestCertificateRegistryRejectsInvalidCredential(
	t *testing.T,
) {
	registry, _, _ :=
		testCertificateRegistry(t)

	_, err := registry.Provision(
		t.Context(),
		deviceID1,
		"invalid-token",
		testCertificateCSR(t),
	)

	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf(
			"expected authentication rejection: %v",
			err,
		)
	}

	var count int

	err = registry.db.QueryRowContext(
		t.Context(),
		"SELECT COUNT(*) FROM agent_certificates",
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("unauthorized certificate persisted")
	}
}

func TestCertificateRegistryRejectsUnregisteredCertificate(
	t *testing.T,
) {
	registry, token, _ :=
		testCertificateRegistry(t)

	created, err := registry.Provision(
		t.Context(),
		deviceID1,
		token,
		testCertificateCSR(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	// A correctly signed certificate for the same
	// device must still be rejected if unregistered.
	unregistered, err := registry.issuer.Issue(
		deviceID1,
		testCertificateCSR(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	for _, cert := range []*x509.Certificate{
		nil,
		unregistered,
	} {
		err := authenticateTestCertificate(
			t,
			registry,
			deviceID1,
			token,
			cert,
		)

		if !errors.Is(
			err,
			ErrUnauthenticated,
		) {
			t.Fatalf(
				"unregistered certificate accepted: %v",
				err,
			)
		}
	}

	otherToken, err := issueCredential(
		t.Context(),
		registry.db,
		deviceID2,
	)

	if err != nil {
		t.Fatal(err)
	}

	other, err := registry.Provision(
		t.Context(),
		deviceID2,
		otherToken,
		testCertificateCSR(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	err = authenticateTestCertificate(
		t,
		registry,
		deviceID2,
		otherToken,
		created.Certificate,
	)

	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("cross-device certificate accepted")
	}

	if err := authenticateTestCertificate(
		t,
		registry,
		deviceID2,
		otherToken,
		other.Certificate,
	); err != nil {
		t.Fatal(err)
	}
}
func certificateWithExpiration(
	t *testing.T,
	dir string,
	certificate *x509.Certificate,
	expires time.Time,
) *x509.Certificate {
	t.Helper()

	path := filepath.Join(
		dir,
		"pki",
		"ca-private.pem",
	)

	authority, err := tls.LoadX509KeyPair(
		path,
		path,
	)

	if err != nil {
		t.Fatal(err)
	}

	ca, err := x509.ParseCertificate(
		authority.Certificate[0],
	)

	if err != nil {
		t.Fatal(err)
	}

	template := *certificate

	template.NotAfter = expires.UTC().
		Truncate(time.Second)

	der, err := x509.CreateCertificate(
		rand.Reader,
		&template,
		ca,
		certificate.PublicKey,
		authority.PrivateKey,
	)

	if err != nil {
		t.Fatal(err)
	}

	replacement, err :=
		x509.ParseCertificate(der)

	if err != nil {
		t.Fatal(err)
	}

	return replacement
}

func TestCertificateRegistryRenewal(t *testing.T) {
	registry, token, dir :=
		testCertificateRegistry(t)

	initialCSR := testCertificateCSR(t)
	renewalCSR := testCertificateCSR(t)

	first, err := registry.Provision(
		t.Context(),
		deviceID1,
		token,
		initialCSR,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = registry.Renew(
		t.Context(),
		deviceID1,
		token,
		first.Certificate,
		renewalCSR,
	)

	if !errors.Is(
		err,
		ErrCertificateRenewalNotDue,
	) {
		t.Fatalf(
			"early renewal accepted: %v",
			err,
		)
	}

	// Simulate an existing certificate entering
	// its seven-day renewal window.
	old := certificateWithExpiration(
		t,
		dir,
		first.Certificate,
		time.Now().Add(
			6*24*time.Hour,
		),
	)

	_, err = registry.db.ExecContext(
		t.Context(),
		`UPDATE agent_certificates
         SET current_certificate = ?
         WHERE device_id = ?`,
		old.Raw,
		deviceID1,
	)

	if err != nil {
		t.Fatal(err)
	}

	renewed, err := registry.Renew(
		t.Context(),
		deviceID1,
		token,
		old,
		renewalCSR,
	)

	if err != nil {
		t.Fatal(err)
	}

	if renewed.Generation != 2 ||
		!renewed.Certificate.NotAfter.After(
			old.NotAfter,
		) {
		t.Fatal("incorrect renewed certificate")
	}

	if bytes.Equal(
		renewed.Certificate.RawSubjectPublicKeyInfo,
		old.RawSubjectPublicKeyInfo,
	) {
		t.Fatal("renewal reused the old key")
	}

	// Both registered certificates remain valid
	// during the predecessor's remaining lifetime.
	for _, certificate := range []*x509.Certificate{
		old,
		renewed.Certificate,
	} {
		if err := authenticateTestCertificate(
			t,
			registry,
			deviceID1,
			token,
			certificate,
		); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate losing the renewal response and
	// restarting before saving the replacement.
	registry = NewCertificateRegistry(
		registry.db,
		registry.issuer,
	)

	retried, err := registry.Renew(
		t.Context(),
		deviceID1,
		token,
		old,
		renewalCSR,
	)

	if err != nil {
		t.Fatal(err)
	}

	if retried.Generation != 2 ||
		!bytes.Equal(
			retried.Certificate.Raw,
			renewed.Certificate.Raw,
		) {
		t.Fatal("renewal retry issued another certificate")
	}

	// A predecessor cannot authorize a new rotation.
	_, err = registry.Renew(
		t.Context(),
		deviceID1,
		token,
		old,
		testCertificateCSR(t),
	)

	if !errors.Is(
		err,
		ErrCertificateConflict,
	) {
		t.Fatal("predecessor authorized a different renewal")
	}

	// Bearer-only provisioning cannot bypass
	// the established certificate lifecycle.
	_, err = registry.Provision(
		t.Context(),
		deviceID1,
		token,
		renewalCSR,
	)

	if !errors.Is(
		err,
		ErrCertificateConflict,
	) {
		t.Fatal("bearer-only provisioning accepted after renewal")
	}

	// Simulate expiration of the predecessor.
	expired := certificateWithExpiration(
		t,
		dir,
		old,
		time.Now().Add(-time.Minute),
	)

	_, err = registry.db.ExecContext(
		t.Context(),
		`UPDATE agent_certificates
         SET previous_certificate = ?
         WHERE device_id = ?`,
		expired.Raw,
		deviceID1,
	)

	if err != nil {
		t.Fatal(err)
	}

	err = authenticateTestCertificate(
		t,
		registry,
		deviceID1,
		token,
		expired,
	)

	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("expired predecessor accepted")
	}

	// Revoking the device invalidates the current
	// certificate and prevents further renewal.
	if err := Revoke(
		t.Context(),
		registry.db,
		deviceID1,
	); err != nil {
		t.Fatal(err)
	}

	err = authenticateTestCertificate(
		t,
		registry,
		deviceID1,
		token,
		renewed.Certificate,
	)

	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("revoked certificate accepted")
	}

	_, err = registry.Renew(
		t.Context(),
		deviceID1,
		token,
		renewed.Certificate,
		renewalCSR,
	)

	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("revoked device recovered certificate")
	}
}

func TestCertificateRegistryRejectsMissingRenewalPeer(
	t *testing.T,
) {
	registry, token, _ :=
		testCertificateRegistry(t)

	csr := testCertificateCSR(t)

	_, err := registry.Provision(
		t.Context(),
		deviceID1,
		token,
		csr,
	)

	if err != nil {
		t.Fatal(err)
	}

	_, err = registry.Renew(
		t.Context(),
		deviceID1,
		token,
		nil,
		csr,
	)

	if !errors.Is(
		err,
		ErrUnauthenticated,
	) {
		t.Fatal("certificate renewal accepted without TLS peer")
	}
}
