package grpcserver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/agentservice"
	agentcredentials "github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/pki"
	"github.com/tschleining/rackos/internal/testutil"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestLiveAgentEnrollment(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	dataDir := t.TempDir()
	installationID :=
		"00000000-0000-4000-8000-000000000001"

	db, err := database.Open(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tlsConfig, err := pki.LoadOrCreate(
		dataDir, installationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	caPEM, err := os.ReadFile(
		filepath.Join(dataDir, "pki", pki.CAFilename),
	)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("invalid trusted CA")
	}

	tlsConfig, registry := testutil.ConfigureAgentTLS(
		t,
		db,
		dataDir,
		installationID,
		tlsConfig,
	)

	service := agentservice.NewWithCertificateRegistry(
		db,
		installationID,
		registry,
	)
	server := New(tlsConfig, service)
	defer server.server.Stop()

	listener, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	go func() {
		_ = server.Serve(listener)
	}()

	conn, err := grpc.NewClient(
		"passthrough:///"+listener.Addr().String(),
		grpc.WithTransportCredentials(
			credentials.NewTLS(&tls.Config{
				MinVersion: tls.VersionTLS13,
				RootCAs:    roots,
				ServerName: "127.0.0.1",
			}),
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	client := rackosv1.NewAgentServiceClient(conn)
	repo := devices.NewRepository(db)

	healthClient := healthpb.NewHealthClient(conn)

	health, err := healthClient.Check(
		ctx,
		&healthpb.HealthCheckRequest{
			Service: rackosv1.AgentService_ServiceDesc.ServiceName,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if health.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatal("agent service is not serving")
	}

	request := &rackosv1.EnrollRequest{
		Device: &rackosv1.DeviceInfo{
			Hostname:     "integration-server",
			Os:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	}

	withToken := func(token string) context.Context {
		return metadata.AppendToOutgoingContext(
			ctx,
			"authorization",
			"Bearer "+token,
		)
	}

	// Legacy immediate enrollment must be disabled
	// even when no authorization is supplied.
	_, err = client.Enroll(ctx, request)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf(
			"legacy enrollment was not disabled: %v",
			err,
		)
	}

	invitation, err := enrollment.Issue(
		ctx, db, enrollment.DefaultTTL,
	)

	if err != nil {
		t.Fatal(err)
	}

	enrollCtx := withToken(invitation.Token)

	// A valid invitation must not bypass approval.
	for _, legacyRequest := range []*rackosv1.EnrollRequest{
		request,
		{},
	} {
		response, err := client.Enroll(
			enrollCtx,
			legacyRequest,
		)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatalf(
				"legacy enrollment bypass was not rejected: %v",
				err,
			)
		}

		if response != nil {
			t.Fatal("legacy enrollment returned credentials")
		}
	}

	// Rejected legacy requests must not consume the
	// invitation or modify enrollment-related tables.
	var count int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM enrollment_tokens
		 WHERE id = ?
		   AND used_at IS NULL
		   AND revoked_at IS NULL`,
		invitation.ID,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("legacy enrollment consumed invitation")
	}

	for _, table := range []string{
		"devices",
		"agent_credentials",
		"pending_enrollments",
	} {
		err := db.QueryRowContext(
			ctx,
			"SELECT COUNT(*) FROM "+table,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatalf(
				"legacy enrollment modified %s",
				table,
			)
		}
	}

	// The original invitation remains usable through
	// the legitimate approval-based enrollment flow.
	response := testutil.EnrollApprovedWithInvitation(
		t,
		ctx,
		db,
		client,
		request.GetDevice(),
		invitation.Token,
	)

	deviceID := response.GetDeviceId()
	agentToken := response.GetAgentToken()

	if deviceID == "" || agentToken == "" {
		t.Fatal("missing enrollment credentials")
	}

	if response.GetInstallationId() != installationID {
		t.Fatal("incorrect installation ID")
	}

	if response.GetHeartbeatIntervalSeconds() != 30 {
		t.Fatal("incorrect heartbeat interval")
	}

	device, err := repo.Get(ctx, deviceID)

	if err != nil {
		t.Fatal(err)
	}

	if device.Hostname != "integration-server" {
		t.Fatal("incorrect stored hostname")
	}

	// The legacy RPC remains disabled after legitimate
	// enrollment has consumed the invitation.
	_, err = client.Enroll(enrollCtx, request)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf(
			"legacy enrollment unexpectedly available: %v",
			err,
		)
	}

	list, err := repo.List(ctx)

	if err != nil {
		t.Fatal(err)
	}

	if len(list) != 1 {
		t.Fatal("unexpected registered device count")
	}

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM agent_credentials`,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatal("unexpected registered credential count")
	}

	heartbeat := &rackosv1.HeartbeatRequest{
		DeviceId: deviceID,
	}

	// Reject unauthenticated heartbeats.
	_, err = client.Heartbeat(ctx, heartbeat)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unauthenticated heartbeat accepted: %v", err)
	}

	// Enrollment tokens cannot authenticate heartbeats.
	_, err = client.Heartbeat(enrollCtx, heartbeat)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("enrollment token accepted as agent token: %v", err)
	}

	agentCtx := withToken(agentToken)

	// A valid bearer credential alone must no
	// longer authorize an enrolled agent heartbeat.
	_, err = client.Heartbeat(agentCtx, heartbeat)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf(
			"bearer-only heartbeat accepted: %v",
			err,
		)
	}

	certificate := testutil.ProvisionAgentCertificate(
		t,
		ctx,
		client,
		installationID,
		deviceID,
		agentToken,
	)

	mutualConnection := testutil.AgentCertificateConnection(
		t,
		listener.Addr().String(),
		caPEM,
		certificate,
	)
	defer mutualConnection.Close()

	client = rackosv1.NewAgentServiceClient(
		mutualConnection,
	)

	// Reject valid credentials used with another device ID.
	_, err = client.Heartbeat(
		agentCtx,
		&rackosv1.HeartbeatRequest{
			DeviceId: "unknown-device",
		},
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("wrong device accepted: %v", err)
	}

	// Simulate a device that has not contacted us recently.
	_, err = db.ExecContext(
		ctx,
		"UPDATE devices SET last_seen_at = 0 WHERE id = ?",
		deviceID,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Accept a legitimate heartbeat.
	ack, err := client.Heartbeat(agentCtx, heartbeat)
	if err != nil {
		t.Fatal(err)
	}

	if ack.GetHeartbeatIntervalSeconds() != 30 {
		t.Fatal("incorrect heartbeat response")
	}

	updated, err := repo.Get(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}

	if updated.LastSeenAt.UnixMilli() <= 0 {
		t.Fatal("heartbeat did not update last seen")
	}

	if updated.Status(
		time.Now(),
		devices.DefaultOfflineTimeout,
	) != devices.StatusOnline {
		t.Fatal("device should be online")
	}

	// Revoke the registered agent's credential.
	if err := agentcredentials.Revoke(
		ctx, db, deviceID,
	); err != nil {
		t.Fatal(err)
	}

	_, err = client.Heartbeat(agentCtx, heartbeat)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("revoked credential accepted: %v", err)
	}

	final, err := repo.Get(ctx, deviceID)
	if err != nil {
		t.Fatal(err)
	}

	if !final.LastSeenAt.Equal(updated.LastSeenAt) {
		t.Fatal("unauthorized heartbeat updated device")
	}
}
