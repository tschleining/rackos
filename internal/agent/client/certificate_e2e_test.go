package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/agent/state"
)

// shortenLifecycleCertificate creates a test-only
// certificate that is already inside its renewal
// window, without changing production lifetimes.
//
// The original agent key and generation are retained.
func shortenLifecycleCertificate(
	t *testing.T,
	ctx context.Context,
	appliance *performanceE2EAppliance,
	applianceDir string,
	enrolled state.State,
	current *state.ClientCertificate,
) *state.ClientCertificate {
	t.Helper()

	authorityPath := filepath.Join(
		applianceDir,
		"pki",
		"ca-private.pem",
	)

	authority, err := tls.LoadX509KeyPair(
		authorityPath,
		authorityPath,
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

	original, err := x509.ParseCertificate(
		current.CertificateDER,
	)

	if err != nil {
		t.Fatal(err)
	}

	template := *original

	template.SerialNumber = big.NewInt(
		1000 + current.Generation,
	)

	template.NotAfter = time.Now().UTC().
		Add(24 * time.Hour).
		Truncate(time.Second)

	der, err := x509.CreateCertificate(
		rand.Reader,
		&template,
		ca,
		original.PublicKey,
		authority.PrivateKey,
	)

	if err != nil {
		t.Fatal(err)
	}

	replacement := *current
	replacement.CertificateDER = der

	if _, err := replacement.TLSCertificate(
		enrolled,
		time.Now(),
	); err != nil {
		t.Fatal(err)
	}

	result, err := appliance.db.ExecContext(
		ctx,
		`UPDATE agent_certificates
		 SET current_certificate = ?
		 WHERE device_id = ?
		   AND generation = ?`,
		der,
		enrolled.DeviceID,
		current.Generation,
	)

	if err != nil {
		t.Fatal(err)
	}

	affected, err := result.RowsAffected()

	if err != nil {
		t.Fatal(err)
	}

	if affected != 1 {
		t.Fatal("test certificate registration was not updated")
	}

	return &replacement
}

func TestCertificateLifecycleEndToEnd(
	t *testing.T,
) {
	requirePerformanceE2EPlatform(t)

	ctx, cancel := context.WithTimeout(
		t.Context(),
		60*time.Second,
	)

	defer cancel()

	applianceDir := filepath.Join(
		t.TempDir(),
		"appliance",
	)

	agentDir := filepath.Join(
		t.TempDir(),
		"agent",
	)

	appliance := startPerformanceE2EAppliance(
		t,
		ctx,
		applianceDir,
		false,
	)

	bootstrap := newPerformanceE2EClient(
		t,
		appliance.address,
		appliance.caPEM,
	)

	enrolled := enrollPerformanceE2EAgent(
		t,
		ctx,
		appliance,
		bootstrap,
	)

	if err := state.Save(
		agentDir,
		enrolled,
	); err != nil {
		t.Fatal(err)
	}

	release, err := state.LockEnrollment(
		agentDir,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		_ = release()
	}()

	pending, err := state.NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	saved := state.CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pending,
	}

	if err := state.SaveCertificateState(
		agentDir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	// Commit provisioning on the appliance without
	// activating the returned credentials locally.
	// This simulates interruption after remote commit.
	issued, err := bootstrap.RequestCertificate(
		ctx,
		enrolled,
		saved,
	)

	if err != nil {
		t.Fatal(err)
	}

	if issued.Generation != 1 {
		t.Fatal("incorrect initial generation")
	}

	// Simulate a delayed recovery with only one day
	// remaining on the originally registered key.
	short := shortenLifecycleCertificate(
		t,
		ctx,
		appliance,
		applianceDir,
		enrolled,
		issued,
	)

	saved, err = state.LoadCertificateState(
		agentDir,
		enrolled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if saved.Current != nil ||
		saved.Pending == nil {
		t.Fatal("pending provisioning state was lost")
	}

	if err := acquireCertificate(
		ctx,
		agentDir,
		appliance.address,
		enrolled,
		&saved,
	); err != nil {
		t.Fatal(err)
	}

	if saved.Current == nil ||
		saved.Current.Generation != 1 ||
		saved.Pending != nil ||
		!bytes.Equal(
			saved.Current.CertificateDER,
			short.CertificateDER,
		) {
		t.Fatal("initial certificate recovery failed")
	}

	// Prepare and persist a renewal request.
	renewal, err := state.NewCertificateRequest()

	if err != nil {
		t.Fatal(err)
	}

	saved.Pending = renewal

	if err := state.SaveCertificateState(
		agentDir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	oldPair, err := saved.Current.TLSCertificate(
		enrolled,
		time.Now(),
	)

	if err != nil {
		t.Fatal(err)
	}

	oldConnection, err := NewWithCertificate(
		appliance.address,
		appliance.caPEM,
		oldPair,
	)

	if err != nil {
		t.Fatal(err)
	}

	// Commit renewal but deliberately do not save
	// the response. Disk retains generation one and
	// the exact pending generation-two CSR.
	renewed, err := oldConnection.RequestCertificate(
		ctx,
		enrolled,
		saved,
	)

	_ = oldConnection.Close()

	if err != nil {
		t.Fatal(err)
	}

	if renewed.Generation != 2 {
		t.Fatal("incorrect renewal generation")
	}

	expectedDER := bytes.Clone(
		renewed.CertificateDER,
	)

	saved, err = state.LoadCertificateState(
		agentDir,
		enrolled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if saved.Current == nil ||
		saved.Current.Generation != 1 ||
		saved.Pending == nil {
		t.Fatal("pending renewal state was lost")
	}

	// The previous registered certificate must
	// recover the original renewal response.
	if err := acquireCertificate(
		ctx,
		agentDir,
		appliance.address,
		enrolled,
		&saved,
	); err != nil {
		t.Fatal(err)
	}

	if saved.Current == nil ||
		saved.Current.Generation != 2 ||
		saved.Pending != nil ||
		!bytes.Equal(
			saved.Current.CertificateDER,
			expectedDER,
		) {
		t.Fatal("renewal recovery changed the issued certificate")
	}

	// Place generation two inside its renewal
	// window to exercise automatic renewal.
	saved.Current = shortenLifecycleCertificate(
		t,
		ctx,
		appliance,
		applianceDir,
		enrolled,
		saved.Current,
	)

	if err := state.SaveCertificateState(
		agentDir,
		enrolled,
		saved,
	); err != nil {
		t.Fatal(err)
	}

	previousPair, err := saved.Current.TLSCertificate(
		enrolled,
		time.Now(),
	)

	if err != nil {
		t.Fatal(err)
	}

	previousKey := bytes.Clone(
		previousPair.Leaf.RawSubjectPublicKeyInfo,
	)

	// Heartbeat must subsequently demonstrate that
	// monitoring resumed after automatic renewal.
	_, err = appliance.db.ExecContext(
		ctx,
		`UPDATE devices
		 SET last_seen_at = 0
		 WHERE id = ?`,
		enrolled.DeviceID,
	)

	if err != nil {
		t.Fatal(err)
	}

	logger := slog.New(
		slog.NewTextHandler(
			io.Discard,
			nil,
		),
	)

	runCtx, stop := context.WithCancel(ctx)

	done := make(chan struct{})

	var runErr error

	go func() {
		defer close(done)

		runErr = RunWithCertificates(
			runCtx,
			agentDir,
			appliance.address,
			enrolled,
			logger,
		)
	}()

	// Always stop and join the lifecycle worker
	// before releasing its state directory lock.
	defer func() {
		stop()
		<-done
	}()

	ticker := time.NewTicker(
		25 * time.Millisecond,
	)

	defer ticker.Stop()

	for {
		var generation int64
		var lastSeen int64

		err := appliance.db.QueryRowContext(
			ctx,
			`SELECT
			     ac.generation,
			     d.last_seen_at
			 FROM agent_certificates ac
			 JOIN devices d
			   ON d.id = ac.device_id
			 WHERE ac.device_id = ?`,
			enrolled.DeviceID,
		).Scan(
			&generation,
			&lastSeen,
		)

		if err != nil {
			t.Fatal(err)
		}

		if generation == 3 && lastSeen > 0 {
			break
		}

		if generation > 3 {
			t.Fatal("unexpected repeated certificate rotation")
		}

		select {
		case <-done:
			t.Fatalf(
				"certificate lifecycle exited early: %v",
				runErr,
			)

		case <-ctx.Done():
			t.Fatal("automatic renewal did not complete")

		case <-ticker.C:
		}
	}

	stop()
	<-done

	if runErr != nil {
		t.Fatal(runErr)
	}

	// Inspect durable credentials only after
	// the lifecycle worker has completely stopped.
	final, err := state.LoadCertificateState(
		agentDir,
		enrolled,
	)

	if err != nil {
		t.Fatal(err)
	}

	if final.Current == nil ||
		final.Current.Generation != 3 ||
		final.Pending != nil {
		t.Fatal("automatic renewal was not persisted")
	}

	pair, err := final.Current.TLSCertificate(
		enrolled,
		time.Now(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(
		previousKey,
		pair.Leaf.RawSubjectPublicKeyInfo,
	) {
		t.Fatal("automatic renewal reused its previous key")
	}

	if !pair.Leaf.NotAfter.After(
		time.Now().Add(
			state.CertificateRenewBefore,
		),
	) {
		t.Fatal("renewed certificate is already due for rotation")
	}

	// Reconnect independently using only the
	// newly persisted generation-three credentials.
	connection, err := NewWithCertificate(
		appliance.address,
		appliance.caPEM,
		pair,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer connection.Close()

	interval, err := connection.Heartbeat(
		ctx,
		enrolled.DeviceID,
		enrolled.AgentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if interval != 30 {
		t.Fatal("renewed certificate heartbeat failed")
	}

	original, err := state.Load(agentDir)

	if err != nil {
		t.Fatal(err)
	}

	if original != enrolled {
		t.Fatal("certificate lifecycle changed enrolled identity")
	}
}
