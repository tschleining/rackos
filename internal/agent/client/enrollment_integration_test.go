package client

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/agent/state"
	"github.com/tschleining/rackos/internal/appliance/agentservice"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/grpcserver"
	"github.com/tschleining/rackos/internal/appliance/pki"
	"github.com/tschleining/rackos/internal/testutil"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const enrollmentIntegrationAdministratorID = "00000000-0000-4000-8000-000000000001"

func requireEnrollmentTestPlatform(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" &&
		runtime.GOOS != "darwin" {
		t.Skip("secure enrollment test platform not supported")
	}
}

func startEnrollmentTestServer(
	t *testing.T,
	dir string,
	installationID string,
	service rackosv1.AgentServiceServer,
	configuredTLS ...*tls.Config,
) (string, []byte) {
	t.Helper()

	tlsConfig, err := pki.LoadOrCreate(
		dir, installationID,
	)

	if err != nil {
		t.Fatal(err)
	}

	caPEM, err := os.ReadFile(
		filepath.Join(dir, "pki", pki.CAFilename),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(configuredTLS) == 1 {
		tlsConfig = configuredTLS[0]
	}

	server := grpcserver.New(
		tlsConfig, service,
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
		ctx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}

		_ = listener.Close()
	})

	return listener.Addr().String(), caPEM
}

func seedEnrollmentIntegrationAdministrator(
	t *testing.T,
	db *sql.DB,
) {
	t.Helper()

	now := time.Now().UnixMilli()

	_, err := db.ExecContext(
		context.Background(),
		`INSERT INTO administrators (
			id,
			username,
			password_scheme,
			password_salt,
			password_hash,
			role,
			created_at,
			updated_at,
			password_changed_at
		) VALUES (
			?,
			'admin',
			'argon2id-v1',
			zeroblob(16),
			zeroblob(32),
			'administrator',
			?,
			?,
			?
		)`,
		enrollmentIntegrationAdministratorID,
		now,
		now,
		now,
	)

	if err != nil {
		t.Fatal(err)
	}
}

func assertEnrollmentIntegrationCount(
	t *testing.T,
	db *sql.DB,
	want int,
	query string,
	args ...any,
) {
	t.Helper()

	var count int

	err := db.QueryRowContext(
		context.Background(),
		query,
		args...,
	).Scan(&count)

	if err != nil {
		t.Fatal(err)
	}

	if count != want {
		t.Fatalf(
			"expected %d matching records, got %d",
			want,
			count,
		)
	}
}

func TestAgentEnrollmentApprovalTLS(t *testing.T) {
	requireEnrollmentTestPlatform(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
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

	seedEnrollmentIntegrationAdministrator(t, db)

	const installationID = "00000000-0000-4000-8000-000000000001"

	baseTLS, err := pki.LoadOrCreate(
		dir,
		installationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	tlsConfig, registry := testutil.ConfigureAgentTLS(
		t,
		db,
		dir,
		installationID,
		baseTLS,
	)

	address, caPEM := startEnrollmentTestServer(
		t,
		dir,
		installationID,
		agentservice.NewWithCertificateRegistry(
			db,
			installationID,
			registry,
		),
		tlsConfig,
	)

	invitation, err := enrollment.Issue(
		ctx,
		db,
		enrollment.DefaultTTL,
	)

	if err != nil {
		t.Fatal(err)
	}

	info, err := LocalDeviceInfo("0.1.0-dev")
	if err != nil {
		t.Fatal(err)
	}

	pending, err := state.NewPending(
		address,
		string(caPEM),
		invitation.Token,
		state.PendingDeviceInfo{
			Hostname:     info.GetHostname(),
			OS:           info.GetOs(),
			Architecture: info.GetArchitecture(),
			AgentVersion: info.GetAgentVersion(),
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(
		t.TempDir(), "agent",
	)

	if err := state.SavePending(
		stateDir, pending,
	); err != nil {
		t.Fatal(err)
	}

	t.Run("untrusted appliance CA", func(t *testing.T) {
		otherDir := t.TempDir()

		_, err := pki.LoadOrCreate(
			otherDir,
			"untrusted-appliance",
		)

		if err != nil {
			t.Fatal(err)
		}

		otherCA, err := os.ReadFile(
			filepath.Join(
				otherDir,
				"pki",
				pki.CAFilename,
			),
		)

		if err != nil {
			t.Fatal(err)
		}

		untrusted := pending
		untrusted.CAPEM = string(otherCA)

		connection, err := NewEnrollmentClient(
			untrusted,
		)

		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()

		_, err = connection.SubmitEnrollment(ctx)

		if err == nil {
			t.Fatal("untrusted TLS connection was accepted")
		}

		assertEnrollmentIntegrationCount(
			t,
			db,
			0,
			"SELECT COUNT(*) FROM pending_enrollments",
		)

		assertEnrollmentIntegrationCount(
			t,
			db,
			1,
			`SELECT COUNT(*)
			 FROM enrollment_tokens
			 WHERE id = ?
			   AND used_at IS NULL`,
			invitation.ID,
		)
	})

	firstClient, err := NewEnrollmentClient(pending)
	if err != nil {
		t.Fatal(err)
	}

	defer firstClient.Close()

	submission, err := firstClient.SubmitEnrollment(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if submission.GetRequestId() != pending.RequestID ||
		submission.GetInstallationId() != installationID ||
		submission.GetState() !=
			rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING {
		t.Fatal("incorrect pending enrollment response")
	}

	retry, err := firstClient.SubmitEnrollment(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(submission, retry) {
		t.Fatal("submission retry changed enrollment")
	}

	assertEnrollmentIntegrationCount(
		t,
		db,
		1,
		"SELECT COUNT(*) FROM pending_enrollments",
	)

	_, err = firstClient.CompleteEnrollment(
		ctx,
		installationID,
	)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf(
			"pending enrollment completed without approval: %v",
			err,
		)
	}

	assertEnrollmentIntegrationCount(
		t, db, 0,
		"SELECT COUNT(*) FROM devices",
	)

	assertEnrollmentIntegrationCount(
		t, db, 0,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	// Simulate agent interruption after submission.
	if err := firstClient.Close(); err != nil {
		t.Fatal(err)
	}

	recovered, err := state.LoadPending(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	if recovered != pending {
		t.Fatal("pending enrollment state was not recovered")
	}

	resumedClient, err := NewEnrollmentClient(recovered)
	if err != nil {
		t.Fatal(err)
	}

	defer resumedClient.Close()

	current, err := resumedClient.GetEnrollmentStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(current, submission) {
		t.Fatal("resumed enrollment returned different status")
	}

	repository := enrollment.NewPendingRepository(db)

	_, err = repository.Decide(
		ctx,
		enrollmentIntegrationAdministratorID,
		pending.RequestID,
		enrollment.StateApproved,
	)

	if err != nil {
		t.Fatal(err)
	}

	approved, err := resumedClient.GetEnrollmentStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if approved.GetState() !=
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED {
		t.Fatal("administrator approval was not observed")
	}

	if approved.GetInstallationId() != installationID ||
		!proto.Equal(
			submission.GetExpiresAt(),
			approved.GetExpiresAt(),
		) {
		t.Fatal("approval changed enrollment identity or deadline")
	}

	assertEnrollmentIntegrationCount(
		t, db, 0,
		"SELECT COUNT(*) FROM devices",
	)

	completed, err := resumedClient.CompleteEnrollment(
		ctx,
		approved.GetInstallationId(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if completed.GetRequestId() != pending.RequestID ||
		completed.GetDeviceId() == "" ||
		completed.GetInstallationId() != installationID ||
		completed.GetHeartbeatIntervalSeconds() != 30 {
		t.Fatal("incorrect enrollment completion response")
	}

	// Simulate another interruption after remote
	// completion but before local agent.json publication.
	if err := resumedClient.Close(); err != nil {
		t.Fatal(err)
	}

	recoveredAgain, err := state.LoadPending(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	recoveryClient, err := NewEnrollmentClient(
		recoveredAgain,
	)

	if err != nil {
		t.Fatal(err)
	}
	defer recoveryClient.Close()

	completedStatus, err :=
		recoveryClient.GetEnrollmentStatus(ctx)

	if err != nil {
		t.Fatal(err)
	}

	if completedStatus.GetState() !=
		rackosv1.EnrollmentState_ENROLLMENT_STATE_COMPLETED {
		t.Fatal("completed enrollment state was not recovered")
	}

	recoveredCompletion, err :=
		recoveryClient.CompleteEnrollment(
			ctx,
			completedStatus.GetInstallationId(),
		)

	if err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(
		completed,
		recoveredCompletion,
	) {
		t.Fatal("completion recovery changed device identity")
	}

	assertEnrollmentIntegrationCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)

	assertEnrollmentIntegrationCount(
		t, db, 1,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	device, err := devices.NewRepository(db).Get(
		ctx,
		completed.GetDeviceId(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if device.Hostname != pending.Device.Hostname ||
		device.OS != pending.Device.OS ||
		device.Architecture != pending.Device.Architecture ||
		device.AgentVersion != pending.Device.AgentVersion {
		t.Fatal("incorrect registered device metadata")
	}

	certificate := testutil.ProvisionAgentCertificate(
		t,
		ctx,
		recoveryClient.connection.service,
		installationID,
		completed.GetDeviceId(),
		pending.AgentToken,
	)

	monitoringClient, err := NewWithCertificate(
		address,
		caPEM,
		certificate,
	)

	defer monitoringClient.Close()

	interval, err := monitoringClient.Heartbeat(
		ctx,
		completed.GetDeviceId(),
		pending.AgentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if interval != 30 {
		t.Fatal("incorrect heartbeat interval")
	}

	_, err = monitoringClient.Heartbeat(
		ctx,
		completed.GetDeviceId(),
		pending.PendingToken,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatal("pending credential authenticated heartbeat")
	}

	if err := credentials.Revoke(
		ctx,
		db,
		completed.GetDeviceId(),
	); err != nil {
		t.Fatal(err)
	}

	_, err = recoveryClient.CompleteEnrollment(
		ctx,
		installationID,
	)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatal("revoked credential was restored")
	}

	_, err = monitoringClient.Heartbeat(
		ctx,
		completed.GetDeviceId(),
		pending.AgentToken,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatal("revoked credential authenticated heartbeat")
	}

	assertEnrollmentIntegrationCount(
		t, db, 1,
		"SELECT COUNT(*) FROM devices",
	)
}

// Simulates an older appliance that implements immediate
// enrollment but not the new approval RPCs.
type legacyEnrollmentTestService struct {
	rackosv1.UnimplementedAgentServiceServer

	enrollCalls atomic.Int32
}

func (s *legacyEnrollmentTestService) Enroll(
	_ context.Context,
	_ *rackosv1.EnrollRequest,
) (*rackosv1.EnrollResponse, error) {
	s.enrollCalls.Add(1)

	return &rackosv1.EnrollResponse{
		DeviceId:                 clientEnrollmentDeviceID,
		InstallationId:           "legacy-appliance",
		HeartbeatIntervalSeconds: 30,
	}, nil
}

func TestEnrollmentClientDoesNotFallbackToLegacy(t *testing.T) {
	requireEnrollmentTestPlatform(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		15*time.Second,
	)
	defer cancel()

	service := &legacyEnrollmentTestService{}

	address, caPEM := startEnrollmentTestServer(
		t,
		t.TempDir(),
		"legacy-appliance",
		service,
	)

	invitationToken := "rackos_enroll_" +
		base64.RawURLEncoding.EncodeToString(
			make([]byte, 32),
		)

	pending, err := state.NewPending(
		address,
		string(caPEM),
		invitationToken,
		state.PendingDeviceInfo{
			Hostname:     "test-host",
			OS:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	connection, err := NewEnrollmentClient(pending)
	if err != nil {
		t.Fatal(err)
	}

	defer connection.Close()

	_, err = connection.SubmitEnrollment(ctx)

	if status.Code(err) != codes.Unimplemented {
		t.Fatalf(
			"expected unsupported enrollment protocol: %v",
			err,
		)
	}

	if service.enrollCalls.Load() != 0 {
		t.Fatal("agent fell back to immediate enrollment")
	}
}
