package connectors

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testLoadedCredentialKey(
	t *testing.T,
	value byte,
) LoadedCredentialKey {
	t.Helper()

	key := bytes.Repeat(
		[]byte{value},
		CredentialKeyBytes,
	)

	defer clear(key)

	loaded, err := loadCredentialKeyMaterial(
		key,
	)

	if err != nil {
		t.Fatal(err)
	}

	return loaded
}

func testCredentialProtector(
	t *testing.T,
) *CredentialProtector {
	t.Helper()

	key := testLoadedCredentialKey(
		t,
		0x42,
	)

	protector, err :=
		NewCredentialProtector(
			key,
			key.Fingerprint,
		)

	if err != nil {
		t.Fatal(err)
	}

	return protector
}

func testProtectedCredentialRecord(
	t *testing.T,
	protector *CredentialProtector,
	connector Connector,
	generation int64,
) ProtectedCredentialRecord {
	t.Helper()

	record, err := protector.Protect(
		connector,
		generation,

		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},

		[]byte("synthetic protected credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	return record
}

func assertOpenedCredentialUnavailable(
	t *testing.T,
	opened OpenedCredential,
) {
	t.Helper()

	if opened.Plaintext != nil {
		t.Fatal(
			"failed operation returned plaintext",
		)
	}

	roots, err := opened.Trust.tlsRoots()

	if roots != nil ||
		!errors.Is(
			err,
			ErrCertificateTrustUnavailable,
		) {
		t.Fatal(
			"failed operation returned usable certificate trust",
		)
	}
}

func TestCredentialProtectorKeyAssociation(
	t *testing.T,
) {
	first := testLoadedCredentialKey(
		t,
		0x42,
	)

	second := testLoadedCredentialKey(
		t,
		0x24,
	)

	protector, err := NewCredentialProtector(
		first,
		first.Fingerprint,
	)

	if err != nil || protector == nil {
		t.Fatal("correct key association rejected")
	}

	protector, err = NewCredentialProtector(
		second,
		first.Fingerprint,
	)

	if protector != nil ||
		!errors.Is(err, ErrCredentialKeyMismatch) {
		t.Fatal("incorrect key association accepted")
	}

	protector, err = NewCredentialProtector(
		first,
		[sha256.Size]byte{},
	)

	if protector != nil ||
		!errors.Is(err, ErrCredentialKeyMismatch) {
		t.Fatal("missing expected fingerprint accepted")
	}
}

func TestCredentialProtectorInvalidKey(
	t *testing.T,
) {
	key := testLoadedCredentialKey(
		t,
		0x42,
	)

	tests := []LoadedCredentialKey{
		{},
		{
			Cipher:      &CredentialCipher{},
			Fingerprint: key.Fingerprint,
		},
		{
			Cipher: key.Cipher,
		},
	}

	for _, loaded := range tests {
		protector, err := NewCredentialProtector(
			loaded,
			key.Fingerprint,
		)

		if protector != nil || err == nil {
			t.Fatal("invalid loaded key accepted")
		}
	}
}

func TestCredentialProtectorZeroValue(
	t *testing.T,
) {
	connector := validConnector()

	var zero CredentialProtector

	for _, protector := range []*CredentialProtector{
		nil,
		&zero,
	} {
		record, err := protector.Protect(
			connector,
			1,

			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},

			[]byte("synthetic credential"),
		)

		if record.Envelope != nil ||
			!errors.Is(
				err,
				ErrCredentialCipherUnavailable,
			) {
			t.Fatal("uninitialized protector accepted encryption")
		}

		opened, err := protector.Open(
			connector,
			1,
			record,
		)

		if !errors.Is(
			err,
			ErrCredentialCipherUnavailable,
		) {
			t.Fatal("uninitialized protector accepted decryption")
		}

		assertOpenedCredentialUnavailable(
			t,
			opened,
		)
	}
}

func TestProtectedCredentialSystemTrust(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	if record.ConnectorID != connector.ID ||
		record.Generation != 1 ||
		record.Trust.Mode != TrustModeSystem {
		t.Fatal("incorrect protected credential metadata")
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("incorrect decrypted credential")
	}

	roots, err := opened.Trust.tlsRoots()

	if err != nil || roots != nil {
		t.Fatal("incorrect authenticated certificate trust")
	}
}

func TestProtectedCredentialCustomTrust(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	certificate, _, bundle := newTestCA(
		t,
		"Protected Credential CA",
	)

	record, err := protector.Protect(
		connector,
		1,

		CertificateTrustConfig{
			Mode:     TrustModeCustom,
			CABundle: bundle,
		},

		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic credential" {
		t.Fatal("incorrect decrypted credential")
	}

	roots, err := opened.Trust.tlsRoots()

	if err != nil || roots == nil {
		t.Fatal("authenticated custom trust unavailable")
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal("authenticated CA was not trusted")
	}
}

func TestProtectedCredentialReconstructedProtector(
	t *testing.T,
) {
	key := testLoadedCredentialKey(
		t,
		0x42,
	)

	first, err := NewCredentialProtector(
		key,
		key.Fingerprint,
	)

	if err != nil {
		t.Fatal(err)
	}

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		first,
		connector,
		1,
	)

	reloaded := testLoadedCredentialKey(
		t,
		0x42,
	)

	second, err := NewCredentialProtector(
		reloaded,
		key.Fingerprint,
	)

	if err != nil {
		t.Fatal(err)
	}

	opened, err := second.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("credential did not survive protector reconstruction")
	}
}

func TestProtectedCredentialOrdinaryConfigurationChanges(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	// Ordinary configuration changes must
	// preserve the existing credential binding.
	connector.Config.Name = "Renamed Proxmox"

	connector.Config.Interval = 120 * time.Second
	connector.Config.Timeout = 20 * time.Second

	connector.Config.Enabled = true

	connector.Revision++

	connector.UpdatedAt =
		connector.UpdatedAt.Add(time.Second)

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("ordinary configuration change invalidated credentials")
	}
}

func TestProtectedCredentialEndpointBinding(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	original := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		original,
		1,
	)

	tests := []struct {
		name   string
		mutate func(*Connector)
	}{
		{
			"different address",
			func(c *Connector) {
				c.Config.Address =
					netip.MustParseAddr(
						"192.168.1.21",
					)
			},
		},
		{
			"different port",
			func(c *Connector) {
				c.Config.Port = 8443
			},
		},
		{
			"different DNS identity",
			func(c *Connector) {
				c.Config.ServerName =
					"pve02.home.arpa"
			},
		},
		{
			"IP identity",
			func(c *Connector) {
				c.Config.ServerName = ""
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modified := original

			tt.mutate(&modified)

			modified.Revision++

			opened, err := protector.Open(
				modified,
				1,
				record,
			)

			if !errors.Is(
				err,
				ErrCredentialDecryptionFailed,
			) {
				t.Fatal(
					"changed endpoint accepted existing credentials",
				)
			}

			assertOpenedCredentialUnavailable(
				t,
				opened,
			)
		})
	}
}

func TestProtectedCredentialConnectorIsolation(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	other := connector

	other.ID =
		"00000000-0000-4000-8000-000000000002"

	opened, err := protector.Open(
		other,
		1,
		record,
	)

	if !errors.Is(
		err,
		ErrInvalidProtectedCredential,
	) {
		t.Fatal("different connector accepted credential record")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)

	// Changing the record identity cannot
	// bypass authenticated connector binding.
	record.ConnectorID = other.ID

	opened, err = protector.Open(
		other,
		1,
		record,
	)

	if !errors.Is(
		err,
		ErrCredentialDecryptionFailed,
	) {
		t.Fatal("modified connector identity bypassed authentication")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}

func TestProtectedCredentialTrustReplacement(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	_, _, firstPEM := newTestCA(
		t,
		"Original Credential CA",
	)

	_, _, secondPEM := newTestCA(
		t,
		"Replacement Credential CA",
	)

	record, err := protector.Protect(
		connector,
		1,

		CertificateTrustConfig{
			Mode:     TrustModeCustom,
			CABundle: firstPEM,
		},

		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	tests := []CertificateTrustConfig{
		{
			Mode: TrustModeSystem,
		},
		{
			Mode:     TrustModeCustom,
			CABundle: secondPEM,
		},
		{
			Mode: TrustModeCustom,

			CABundle: bytes.Join(
				[][]byte{
					[]byte("\n"),
					firstPEM,
				},
				nil,
			),
		},
	}

	for index, trust := range tests {
		modified := record

		modified.Trust = trust

		opened, err := protector.Open(
			connector,
			1,
			modified,
		)

		if !errors.Is(
			err,
			ErrCredentialDecryptionFailed,
		) {
			t.Fatalf(
				"modified trust fixture %d bypassed credential binding",
				index,
			)
		}

		assertOpenedCredentialUnavailable(
			t,
			opened,
		)
	}
}

func TestProtectedCredentialRejectsMalformedTrust(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	record.Trust = CertificateTrustConfig{
		Mode: TrustModeCustom,

		CABundle: []byte(
			"invalid certificate material",
		),
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if !errors.Is(
		err,
		ErrInvalidCertificateTrust,
	) {
		t.Fatal("malformed trust configuration accepted")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}

func TestProtectedCredentialGenerationBinding(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	opened, err := protector.Open(
		connector,
		2,
		record,
	)

	if !errors.Is(
		err,
		ErrCredentialGenerationMismatch,
	) {
		t.Fatal("obsolete credential generation accepted")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)

	// Updating only the stored generation
	// cannot authenticate the old envelope.
	record.Generation = 2

	opened, err = protector.Open(
		connector,
		2,
		record,
	)

	if !errors.Is(
		err,
		ErrCredentialDecryptionFailed,
	) {
		t.Fatal("modified credential generation accepted")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}

func TestProtectedCredentialMaximumGeneration(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		math.MaxInt64,
	)

	opened, err := protector.Open(
		connector,
		math.MaxInt64,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if record.Generation != math.MaxInt64 {
		t.Fatal("credential generation lost precision")
	}
}

func TestProtectedCredentialRejectsInvalidGeneration(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	for _, generation := range []int64{
		0,
		-1,
	} {
		protected, err := protector.Protect(
			connector,
			generation,

			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},

			[]byte("synthetic credential"),
		)

		if protected.Envelope != nil ||
			!errors.Is(
				err,
				ErrCredentialGenerationMismatch,
			) {
			t.Fatal("invalid generation accepted for encryption")
		}

		opened, err := protector.Open(
			connector,
			generation,
			record,
		)

		if !errors.Is(
			err,
			ErrCredentialGenerationMismatch,
		) {
			t.Fatal("invalid generation accepted for decryption")
		}

		assertOpenedCredentialUnavailable(
			t,
			opened,
		)
	}
}

func TestProtectedCredentialRejectsInvalidConnector(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	connector.Config.Port = 0

	protected, err := protector.Protect(
		connector,
		1,

		CertificateTrustConfig{
			Mode: TrustModeSystem,
		},

		[]byte("synthetic credential"),
	)

	if protected.Envelope != nil ||
		!errors.Is(
			err,
			ErrInvalidProtectedCredential,
		) {
		t.Fatal("invalid connector accepted for encryption")
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if !errors.Is(
		err,
		ErrInvalidProtectedCredential,
	) {
		t.Fatal("invalid connector accepted for decryption")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}

func TestProtectedCredentialRejectsInvalidInputs(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	tests := []struct {
		name      string
		trust     CertificateTrustConfig
		plaintext []byte
		want      error
	}{
		{
			"missing plaintext",
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			nil,
			ErrInvalidCredentialPlaintext,
		},
		{
			"oversized plaintext",
			CertificateTrustConfig{
				Mode: TrustModeSystem,
			},
			make(
				[]byte,
				MaxCredentialPlaintextBytes+1,
			),
			ErrInvalidCredentialPlaintext,
		},
		{
			"invalid trust mode",
			CertificateTrustConfig{},
			[]byte("synthetic credential"),
			ErrInvalidCertificateTrust,
		},
		{
			"oversized trust bundle",
			CertificateTrustConfig{
				Mode: TrustModeCustom,

				CABundle: make(
					[]byte,
					MaxTrustBundleBytes+1,
				),
			},
			[]byte("synthetic credential"),
			ErrInvalidCertificateTrust,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record, err := protector.Protect(
				connector,
				1,
				tt.trust,
				tt.plaintext,
			)

			if record.Envelope != nil ||
				record.ConnectorID != "" ||
				!errors.Is(err, tt.want) {
				t.Fatal("invalid credential protection input accepted")
			}
		})
	}
}

func TestProtectedCredentialTamperedEnvelope(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	record.Envelope[len(record.Envelope)-1] ^= 0x01

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if !errors.Is(
		err,
		ErrCredentialDecryptionFailed,
	) {
		t.Fatal("tampered protected credential accepted")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}

func TestProtectedCredentialEnvelopeLimits(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	for _, envelope := range [][]byte{
		nil,
		{},
		make(
			[]byte,
			credentialEnvelopeOverhead,
		),
		make(
			[]byte,
			MaxCredentialEnvelopeBytes+1,
		),
	} {
		modified := record

		modified.Envelope = envelope

		opened, err := protector.Open(
			connector,
			1,
			modified,
		)

		if !errors.Is(
			err,
			ErrCredentialDecryptionFailed,
		) {
			t.Fatal("invalid envelope size accepted")
		}

		assertOpenedCredentialUnavailable(
			t,
			opened,
		)
	}
}

func TestProtectedCredentialInputOwnership(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	certificate, _, bundle := newTestCA(
		t,
		"Credential Ownership Test CA",
	)

	plaintext := []byte("synthetic credential")

	record, err := protector.Protect(
		connector,
		1,

		CertificateTrustConfig{
			Mode:     TrustModeCustom,
			CABundle: bundle,
		},

		plaintext,
	)

	if err != nil {
		t.Fatal(err)
	}

	clear(bundle)
	clear(plaintext)

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic credential" {
		t.Fatal("caller input mutation changed encrypted credentials")
	}

	roots, err := opened.Trust.tlsRoots()

	if err != nil {
		t.Fatal(err)
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal("caller input mutation changed stored certificate trust")
	}
}

func TestProtectedCredentialSerializationDefense(
	t *testing.T,
) {
	protector := testCredentialProtector(t)

	connector := validConnector()

	_, _, bundle := newTestCA(
		t,
		"Serialization Defense Test CA",
	)

	record, err := protector.Protect(
		connector,
		1,

		CertificateTrustConfig{
			Mode:     TrustModeCustom,
			CABundle: bundle,
		},

		[]byte("synthetic-sensitive-credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(record)

	if err != nil {
		t.Fatal(err)
	}

	for _, field := range []string{
		"Envelope",
		"CABundle",
	} {
		if strings.Contains(
			string(encoded),
			field,
		) {
			t.Fatal("protected storage field was serialized")
		}
	}

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	encoded, err = json.Marshal(opened)

	if err != nil {
		t.Fatal(err)
	}

	if string(encoded) != "{}" {
		t.Fatal("opened credential representation was serialized")
	}
}

func TestProtectedCredentialErrorSanitization(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-credential"

	protector := testCredentialProtector(t)

	connector := validConnector()

	record := testProtectedCredentialRecord(
		t,
		protector,
		connector,
		1,
	)

	record.Envelope = []byte(marker)

	opened, err := protector.Open(
		connector,
		1,
		record,
	)

	if err == nil ||
		strings.Contains(err.Error(), marker) {
		t.Fatal("credential error exposed protected data")
	}

	assertOpenedCredentialUnavailable(
		t,
		opened,
	)
}
func TestProtectedCredentialCurrentState(t *testing.T) {
	protector := testCredentialProtector(t)

	state := testProvisionedConnectorState()

	record := testProtectedCredentialRecord(
		t,
		protector,
		state.Connector,
		state.Generation,
	)

	opened, err := protector.OpenCurrent(
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic protected credential" {
		t.Fatal("incorrect current credential")
	}
}

func TestProtectedCredentialMissingRecord(t *testing.T) {
	protector := testCredentialProtector(t)

	state := testProvisionedConnectorState()

	opened, err := protector.OpenCurrent(
		state,
		nil,
	)

	if !errors.Is(
		err,
		ErrCredentialRecordInconsistent,
	) {
		t.Fatal("missing provisioned record was accepted")
	}

	assertOpenedCredentialUnavailable(t, opened)
}

func TestProtectedCredentialRemovedRecordReplay(t *testing.T) {
	protector := testCredentialProtector(t)

	state := testProvisionedConnectorState()

	record := testProtectedCredentialRecord(
		t,
		protector,
		state.Connector,
		state.Generation,
	)

	removed, err := PlanConnectorMutation(
		state,
		state.Connector.Revision,

		ConnectorMutation{
			Type: MutationRemoveCredentials,
		},

		testConnectorMutationTime(state),
	)

	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.OpenCurrent(
		removed.Next,
		&record,
	)

	if !errors.Is(
		err,
		ErrCredentialRecordInconsistent,
	) {
		t.Fatal("removed credential record was accepted")
	}

	assertOpenedCredentialUnavailable(t, opened)

	opened, err = protector.OpenCurrent(
		removed.Next,
		nil,
	)

	if !errors.Is(
		err,
		ErrConnectorCredentialRequired,
	) {
		t.Fatal("incorrect unprovisioned credential state")
	}

	assertOpenedCredentialUnavailable(t, opened)
}

func TestProtectedCredentialReplacementLifecycle(t *testing.T) {
	protector := testCredentialProtector(t)

	current := testProvisionedConnectorState()

	oldRecord := testProtectedCredentialRecord(
		t,
		protector,
		current.Connector,
		current.Generation,
	)

	cfg := current.Connector.Config

	cfg.Enabled = false

	cfg.Address = netip.MustParseAddr(
		"192.168.1.21",
	)

	cfg.ServerName = "pve02.home.arpa"

	plan, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},

		testConnectorMutationTime(current),
	)

	if err != nil {
		t.Fatal(err)
	}

	certificate, _, bundle := newTestCA(
		t,
		"Replacement Credential Lifecycle CA",
	)

	// Synthetic test encryption.
	//
	// Production calls require a separately
	// committed encryption reservation.
	newRecord, err := protector.Protect(
		plan.Next.Connector,
		plan.Next.Generation,

		CertificateTrustConfig{
			Mode:     TrustModeCustom,
			CABundle: bundle,
		},

		[]byte("synthetic replacement credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	opened, err := protector.OpenCurrent(
		plan.Next,
		&newRecord,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(opened.Plaintext)

	if string(opened.Plaintext) !=
		"synthetic replacement credential" {
		t.Fatal("replacement credential was not authenticated")
	}

	roots, err := opened.Trust.tlsRoots()

	if err != nil || roots == nil {
		t.Fatal("replacement trust unavailable")
	}

	if err := verifyTestCertificate(
		certificate,
		roots,
	); err != nil {
		t.Fatal("replacement CA was not authenticated")
	}

	// The old credential must no longer be
	// usable under the proposed replacement state.
	rejected, err := protector.OpenCurrent(
		plan.Next,
		&oldRecord,
	)

	if !errors.Is(
		err,
		ErrCredentialGenerationMismatch,
	) {
		t.Fatal("old credential accepted after replacement")
	}

	assertOpenedCredentialUnavailable(t, rejected)

	// The replacement credential must not
	// be usable under the original state.
	rejected, err = protector.OpenCurrent(
		current,
		&newRecord,
	)

	if !errors.Is(
		err,
		ErrCredentialGenerationMismatch,
	) {
		t.Fatal("replacement accepted under obsolete state")
	}

	assertOpenedCredentialUnavailable(t, rejected)
}
