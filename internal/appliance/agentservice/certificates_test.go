package agentservice

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"

	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/grpcserver"
	"github.com/tschleining/rackos/internal/appliance/pki"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpccredentials "google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	certificateRPCInstallationID = "00000000-0000-4000-8000-000000000001"

	certificateRPCDeviceID = "00000000-0000-4000-8000-000000000002"
)

func certificateRPCCSR(
	t *testing.T,
) ([]byte, *ecdsa.PrivateKey) {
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

	return csr, key
}

func certificateRPCClient(
	t *testing.T,
	address string,
	roots *x509.CertPool,
	certificate *tls.Certificate,
) rackosv1.AgentServiceClient {
	t.Helper()

	config := &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    roots,
		ServerName: "127.0.0.1",
	}

	if certificate != nil {
		config.Certificates = []tls.Certificate{
			*certificate,
		}
	}

	conn, err := grpc.NewClient(
		"passthrough:///"+address,
		grpc.WithTransportCredentials(
			grpccredentials.NewTLS(config),
		),
		grpc.WithDisableRetry(),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = conn.Close()
	})

	return rackosv1.NewAgentServiceClient(conn)
}

func TestAgentCertificateRPCs(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		t.Context(),
		30*time.Second,
	)
	defer cancel()

	dir := t.TempDir()

	db, err := database.Open(ctx, dir)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = db.Close()
	})

	// Seed an already-enrolled device.
	_, err = devices.NewRepository(db).Create(
		ctx,
		certificateRPCDeviceID,
		devices.DeviceInfo{
			Hostname:     "certificate-test",
			OS:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	tx, err := db.BeginTx(ctx, nil)

	if err != nil {
		t.Fatal(err)
	}

	token, err := credentials.Issue(
		ctx,
		tx,
		certificateRPCDeviceID,
	)

	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	baseTLS, err := pki.LoadOrCreate(
		dir,
		certificateRPCInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	issuer, err := pki.LoadAgentIssuer(
		dir,
		certificateRPCInstallationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	registry := credentials.NewCertificateRegistry(
		db,
		issuer,
	)

	serverTLS, err :=
		issuer.ClientAuthenticationTLS(baseTLS)

	if err != nil {
		t.Fatal(err)
	}

	service := NewWithCertificateRegistry(
		db,
		certificateRPCInstallationID,
		registry,
	)

	server := grpcserver.New(
		serverTLS,
		service,
	)

	listener, err := grpcserver.Listen(
		"127.0.0.1:0",
	)

	if err != nil {
		t.Fatal(err)
	}

	go func() {
		_ = server.Serve(listener)
	}()

	t.Cleanup(func() {
		shutdownCtx, cancel :=
			context.WithTimeout(
				context.Background(),
				5*time.Second,
			)

		defer cancel()

		if err := server.Shutdown(
			shutdownCtx,
		); err != nil {
			t.Error(err)
		}

		_ = listener.Close()
	})

	caPEM, err := os.ReadFile(
		filepath.Join(
			dir,
			"pki",
			pki.CAFilename,
		),
	)

	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("invalid test CA")
	}

	address := listener.Addr().String()

	bootstrap := certificateRPCClient(
		t,
		address,
		roots,
		nil,
	)

	authenticated := metadata.AppendToOutgoingContext(
		ctx,
		"authorization",
		"Bearer "+token,
	)

	csr, key := certificateRPCCSR(t)

	request := &rackosv1.ProvisionCertificateRequest{
		DeviceId: certificateRPCDeviceID,
		CsrDer:   csr,
	}

	// TLS without a bearer credential is insufficient.
	_, err = bootstrap.ProvisionCertificate(
		ctx,
		request,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf(
			"expected missing credential rejection: %v",
			err,
		)
	}

	// Initial provisioning works without a client
	// certificate because enrollment precedes issuance.
	created, err := bootstrap.ProvisionCertificate(
		authenticated,
		request,
	)

	if err != nil {
		t.Fatal(err)
	}

	if created.GetGeneration() != 1 ||
		created.GetDeviceId() != certificateRPCDeviceID ||
		created.GetInstallationId() != certificateRPCInstallationID {
		t.Fatal("incorrect certificate registration")
	}

	certificate, err := x509.ParseCertificate(
		created.GetCertificateDer(),
	)

	if err != nil {
		t.Fatal(err)
	}

	publicKey, ok :=
		certificate.PublicKey.(*ecdsa.PublicKey)

	if !ok || !publicKey.Equal(&key.PublicKey) {
		t.Fatal("issued certificate has incorrect key")
	}

	// Repeating the exact provisioning request
	// must recover the original certificate.
	recovered, err := bootstrap.ProvisionCertificate(
		authenticated,
		request,
	)

	if err != nil {
		t.Fatal(err)
	}

	if recovered.GetGeneration() != 1 ||
		!bytes.Equal(
			created.GetCertificateDer(),
			recovered.GetCertificateDer(),
		) {
		t.Fatal("provisioning retry changed certificate")
	}

	// Bearer credentials cannot replace an
	// established certificate with another key.
	newCSR, _ := certificateRPCCSR(t)

	_, err = bootstrap.ProvisionCertificate(
		authenticated,
		&rackosv1.ProvisionCertificateRequest{
			DeviceId: certificateRPCDeviceID,
			CsrDer:   newCSR,
		},
	)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf(
			"unexpected replacement result: %v",
			err,
		)
	}

	renewal := &rackosv1.RenewCertificateRequest{
		DeviceId: certificateRPCDeviceID,
		CsrDer:   newCSR,
	}

	// Renewal cannot use bearer-only TLS.
	_, err = bootstrap.RenewCertificate(
		authenticated,
		renewal,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf(
			"expected missing certificate rejection: %v",
			err,
		)
	}

	pair := tls.Certificate{
		Certificate: [][]byte{
			certificate.Raw,
		},
		PrivateKey: key,
		Leaf:       certificate,
	}

	mutual := certificateRPCClient(
		t,
		address,
		roots,
		&pair,
	)

	// A valid TLS client certificate still
	// requires the existing bearer credential.
	_, err = mutual.RenewCertificate(
		ctx,
		renewal,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf(
			"expected missing bearer rejection: %v",
			err,
		)
	}

	// Presenting both credentials authorizes
	// the request, but early rotation is denied.
	_, err = mutual.RenewCertificate(
		authenticated,
		renewal,
	)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf(
			"expected early renewal rejection: %v",
			err,
		)
	}

	if status.Convert(err).Message() !=
		"certificate renewal is not due" {
		t.Fatal("unexpected renewal rejection")
	}

	// Recover an existing registration over
	// the verified mutual TLS connection.
	current, err := mutual.RenewCertificate(
		authenticated,
		&rackosv1.RenewCertificateRequest{
			DeviceId: certificateRPCDeviceID,
			CsrDer:   csr,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if current.GetGeneration() != 1 ||
		!bytes.Equal(
			current.GetCertificateDer(),
			certificate.Raw,
		) {
		t.Fatal("incorrect recovered registration")
	}

	assertTelemetryDenied := func(
		rpc rackosv1.AgentServiceClient,
		requestCtx context.Context,
	) {
		t.Helper()

		_, err := rpc.Heartbeat(
			requestCtx,
			&rackosv1.HeartbeatRequest{
				DeviceId: certificateRPCDeviceID,
			},
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf(
				"heartbeat authentication failed: %v",
				err,
			)
		}

		_, err = rpc.ReportInventory(
			requestCtx,
			&rackosv1.ReportInventoryRequest{
				DeviceId: certificateRPCDeviceID,
			},
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf(
				"inventory authentication failed: %v",
				err,
			)
		}

		_, err = rpc.ReportPerformance(
			requestCtx,
			&rackosv1.ReportPerformanceRequest{
				DeviceId: certificateRPCDeviceID,
			},
		)

		if status.Code(err) != codes.Unauthenticated {
			t.Fatalf(
				"performance authentication failed: %v",
				err,
			)
		}
	}

	// A valid bearer credential without a client
	// certificate must not authorize telemetry.
	assertTelemetryDenied(
		bootstrap,
		authenticated,
	)

	// A registered certificate without its bearer
	// credential must not authorize telemetry.
	assertTelemetryDenied(
		mutual,
		ctx,
	)

	// A correctly signed but unregistered certificate
	// must not authorize telemetry.
	unregisteredCSR, unregisteredKey :=
		certificateRPCCSR(t)

	unregistered, err := issuer.Issue(
		certificateRPCDeviceID,
		unregisteredCSR,
	)
	if err != nil {
		t.Fatal(err)
	}

	unregisteredPair := tls.Certificate{
		Certificate: [][]byte{
			unregistered.Raw,
		},
		PrivateKey: unregisteredKey,
		Leaf:       unregistered,
	}

	unregisteredClient := certificateRPCClient(
		t,
		address,
		roots,
		&unregisteredPair,
	)

	assertTelemetryDenied(
		unregisteredClient,
		authenticated,
	)

	// Both valid credentials authorize heartbeat.
	heartbeat, err := mutual.Heartbeat(
		authenticated,
		&rackosv1.HeartbeatRequest{
			DeviceId: certificateRPCDeviceID,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if heartbeat.GetHeartbeatIntervalSeconds() !=
		HeartbeatIntervalSeconds {
		t.Fatal("incorrect heartbeat acknowledgement")
	}

	// Revoke the credential while the mutual
	// TLS connection is still established.
	if err := credentials.Revoke(
		ctx,
		db,
		certificateRPCDeviceID,
	); err != nil {
		t.Fatal(err)
	}

	// Revocation must take effect without requiring
	// the existing TLS connection to be closed.
	assertTelemetryDenied(
		mutual,
		authenticated,
	)

	_, err = mutual.RenewCertificate(
		authenticated,
		renewal,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf(
			"revoked credential was accepted: %v",
			err,
		)
	}

	_, err = bootstrap.ProvisionCertificate(
		authenticated,
		request,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatal("revoked provisioning was accepted")
	}
}
