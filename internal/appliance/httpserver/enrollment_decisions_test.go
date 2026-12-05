package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	agentclient "github.com/tschleining/rackos/internal/agent/client"
	"github.com/tschleining/rackos/internal/agent/state"
	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/agentservice"
	"github.com/tschleining/rackos/internal/appliance/auth"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/grpcserver"
	"github.com/tschleining/rackos/internal/appliance/pki"
	"github.com/tschleining/rackos/internal/appliance/session"
	"github.com/tschleining/rackos/internal/testutil"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestEnrollmentDecisionHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		60*time.Second,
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

	administrators := admin.NewRepository(db)
	sessions := session.NewRepository(db)

	repository := enrollment.NewAdministrativeRepository(
		db,
		sessions,
	)

	const password = "Synthetic-RackOS-Decision-Test-42"

	passwordBytes := []byte(password)
	defer clear(passwordBytes)

	digest, err := auth.HashPassword(
		ctx,
		"admin",
		passwordBytes,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(digest.Salt[:])
	defer clear(digest.Hash[:])

	account, err := administrators.CreateInitial(
		ctx,
		"admin",
		digest,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Start the real agent service with TLS.
	const installationID = "00000000-0000-4000-8000-000000000001"

	tlsConfig, err := pki.LoadOrCreate(
		dir,
		installationID,
		"127.0.0.1",
	)
	if err != nil {
		t.Fatal(err)
	}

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

	tlsConfig, registry := testutil.ConfigureAgentTLS(
		t,
		db,
		dir,
		installationID,
		tlsConfig,
	)

	agentServer := grpcserver.New(
		tlsConfig,
		agentservice.NewWithCertificateRegistry(
			db,
			installationID,
			registry,
		),
	)

	listener, err := grpcserver.Listen(
		"127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}

	address := listener.Addr().String()
	serveDone := make(chan error, 1)

	go func() {
		serveDone <- agentServer.Serve(listener)
	}()

	t.Cleanup(func() {
		shutdownCtx, shutdownCancel :=
			context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
		defer shutdownCancel()

		if err := agentServer.Shutdown(
			shutdownCtx,
		); err != nil {
			t.Error(err)
		}

		_ = listener.Close()

		select {
		case err := <-serveDone:
			if err != nil &&
				!errors.Is(err, grpc.ErrServerStopped) {
				t.Error(err)
			}

		case <-shutdownCtx.Done():
			t.Error("agent service did not stop")
		}
	})

	type testEnrollment struct {
		pending    state.PendingState
		connection *agentclient.EnrollmentClient
	}

	var forbiddenValues []string

	newEnrollment := func(hostname string) testEnrollment {
		t.Helper()

		invitation, err := enrollment.Issue(
			ctx,
			db,
			enrollment.DefaultTTL,
		)
		if err != nil {
			t.Fatal(err)
		}

		pending, err := state.NewPending(
			address,
			string(caPEM),
			invitation.Token,
			state.PendingDeviceInfo{
				Hostname:     hostname,
				OS:           "linux",
				Architecture: "amd64",
				AgentVersion: "0.1.0-test",
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		connection, err :=
			agentclient.NewEnrollmentClient(pending)

		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = connection.Close()
		})

		result, err := connection.SubmitEnrollment(ctx)
		if err != nil {
			t.Fatal(err)
		}

		if result.GetRequestId() != pending.RequestID ||
			result.GetInstallationId() != installationID ||
			result.GetState() !=
				rackosv1.EnrollmentState_ENROLLMENT_STATE_PENDING {
			t.Fatal("incorrect pending enrollment response")
		}

		forbiddenValues = append(
			forbiddenValues,
			invitation.ID,
			pending.InvitationToken,
			pending.PendingToken,
			pending.AgentToken,
		)

		return testEnrollment{
			pending:    pending,
			connection: connection,
		}
	}

	approved := newEnrollment("approved-host")
	rejected := newEnrollment("rejected-host")
	expired := newEnrollment("expired-host")
	auditFailure := newEnrollment("audit-failure-host")

	// The invitation is insufficient to complete
	// enrollment before administrator approval.
	_, err = approved.connection.CompleteEnrollment(
		ctx,
		installationID,
	)

	if status.Code(err) != codes.FailedPrecondition {
		t.Fatal("unapproved enrollment was not rejected")
	}

	// Simulate an expired pending request.
	createdAt := time.Now().Add(-25 * time.Hour)

	_, err = db.ExecContext(
		ctx,
		`UPDATE pending_enrollments
		 SET created_at = ?,
		     expires_at = ?
		 WHERE id = ?`,
		createdAt.UnixMilli(),
		createdAt.Add(enrollment.PendingTTL).UnixMilli(),
		expired.pending.RequestID,
	)
	if err != nil {
		t.Fatal(err)
	}

	management, err :=
		NewAuthenticatedManagementServerWithEnrollment(
			"127.0.0.1:8443",
			"0.1.0-test",
			db.PingContext,
			nil,
			nil,
			nil,
			administrators,
			sessions,
			repository,
		)
	if err != nil {
		t.Fatal(err)
	}

	httpServer := httptest.NewTLSServer(
		management.Handler,
	)
	t.Cleanup(httpServer.Close)

	client := httpServer.Client()
	client.Timeout = 10 * time.Second

	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	client.CheckRedirect = func(
		_ *http.Request,
		_ []*http.Request,
	) error {
		return http.ErrUseLastResponse
	}

	request := func(
		method string,
		path string,
		body string,
		origin string,
		csrf bool,
		expected int,
	) (*http.Response, []byte) {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			httpServer.URL+path,
			strings.NewReader(body),
		)
		if err != nil {
			t.Fatal(err)
		}

		if origin != "" {
			req.Header.Set("Origin", origin)
		}

		if csrf {
			req.Header.Set(
				authCSRFHeaderName,
				authCSRFHeaderValue,
			)
		}

		if body != "" {
			req.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}

		if response.StatusCode != expected {
			t.Fatalf(
				"%s %s: expected %d, got %d",
				method,
				path,
				expected,
				response.StatusCode,
			)
		}

		if response.Header.Get("Cache-Control") !=
			"no-store" {
			t.Fatal("missing cache protection")
		}

		if response.Header.Get(
			"Access-Control-Allow-Origin",
		) != "" {
			t.Fatal("unexpected CORS authorization")
		}

		for _, secret := range forbiddenValues {
			if strings.Contains(string(data), secret) {
				t.Fatal("enrollment credential information exposed")
			}
		}

		return response, data
	}

	assertCount := func(
		want int,
		query string,
		args ...any,
	) {
		t.Helper()

		var count int

		err := db.QueryRowContext(
			ctx,
			query,
			args...,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != want {
			t.Fatalf(
				"expected count %d, got %d",
				want,
				count,
			)
		}
	}

	const listPath = "/api/v1/enrollments"

	approvePath := listPath + "/" +
		approved.pending.RequestID + "/approve"

	rejectPath := listPath + "/" +
		rejected.pending.RequestID + "/reject"

	expiredPath := listPath + "/" +
		expired.pending.RequestID + "/approve"

	auditFailurePath := listPath + "/" +
		auditFailure.pending.RequestID + "/approve"

	origin := httpServer.URL

	// Anonymous mutation requests must fail.
	request(
		http.MethodPost,
		approvePath,
		"", origin, true,
		http.StatusUnauthorized,
	)

	login, _ := request(
		http.MethodPost,
		authLoginPath,
		`{"username":"admin","password":"`+
			password+`"}`,
		origin, true,
		http.StatusOK,
	)

	cookies := login.Cookies()

	if len(cookies) != 1 {
		t.Fatal("missing administrator session")
	}

	sessionToken := cookies[0].Value

	originalSession, err := sessions.Validate(
		ctx,
		sessionToken,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Reject missing CSRF and Origin headers.
	request(
		http.MethodPost,
		approvePath,
		"", origin, false,
		http.StatusForbidden,
	)

	request(
		http.MethodPost,
		approvePath,
		"", "", true,
		http.StatusForbidden,
	)

	request(
		http.MethodPost,
		approvePath,
		"", "https://example.com", true,
		http.StatusForbidden,
	)

	// No client-supplied administrator identity or
	// decision payload is accepted.
	request(
		http.MethodPost,
		approvePath,
		`{"administrator_id":"forged"}`,
		origin, true,
		http.StatusBadRequest,
	)

	request(
		http.MethodPost,
		approvePath+"?force=true",
		"", origin, true,
		http.StatusBadRequest,
	)

	unsupported, _ := request(
		http.MethodGet,
		approvePath,
		"", "", false,
		http.StatusMethodNotAllowed,
	)

	if unsupported.Header.Get("Allow") != "POST" {
		t.Fatal("incorrect decision Allow header")
	}

	request(
		http.MethodPost,
		listPath+"/invalid/approve",
		"", origin, true,
		http.StatusBadRequest,
	)

	request(
		http.MethodPost,
		listPath+"/"+strings.Repeat("f", 32)+"/approve",
		"", origin, true,
		http.StatusNotFound,
	)

	request(
		http.MethodPost,
		expiredPath,
		"", origin, true,
		http.StatusConflict,
	)

	// No rejected HTTP request may modify enrollment
	// state or produce a successful decision event.
	assertCount(
		4,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE state = 'pending'`,
	)

	assertCount(
		0,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'enrollment_request'`,
	)

	assertCount(
		0,
		"SELECT COUNT(*) FROM devices",
	)

	// Approve through the real management API.
	_, data := request(
		http.MethodPost,
		approvePath,
		"", origin, true,
		http.StatusOK,
	)

	var decision enrollment.EnrollmentView

	if err := json.Unmarshal(
		data,
		&decision,
	); err != nil {
		t.Fatal(err)
	}

	if decision.ID != approved.pending.RequestID ||
		decision.State != enrollment.StateApproved ||
		decision.DecisionBy != account.ID ||
		decision.DecisionAt == nil ||
		decision.CompletedDeviceID != "" ||
		decision.CompletedAt != nil {
		t.Fatal("incorrect approval response")
	}

	// Duplicate and conflicting decisions fail.
	request(
		http.MethodPost,
		approvePath,
		"", origin, true,
		http.StatusConflict,
	)

	request(
		http.MethodPost,
		listPath+"/"+approved.pending.RequestID+"/reject",
		"", origin, true,
		http.StatusConflict,
	)

	// Reject a different agent enrollment.
	_, data = request(
		http.MethodPost,
		rejectPath,
		"", origin, true,
		http.StatusOK,
	)

	var rejection enrollment.EnrollmentView

	if err := json.Unmarshal(
		data,
		&rejection,
	); err != nil {
		t.Fatal(err)
	}

	if rejection.ID != rejected.pending.RequestID ||
		rejection.State != enrollment.StateRejected ||
		rejection.DecisionBy != account.ID ||
		rejection.DecisionAt == nil {
		t.Fatal("incorrect rejection response")
	}

	// Verify exact audit attribution.
	for _, expected := range []struct {
		id    string
		event string
	}{
		{
			approved.pending.RequestID,
			"enrollment.approved",
		},
		{
			rejected.pending.RequestID,
			"enrollment.rejected",
		},
	} {
		assertCount(
			1,
			`SELECT COUNT(*)
			 FROM audit_events
			 WHERE event_type = ?
			   AND actor_kind = 'administrator'
			   AND actor_id = ?
			   AND target_kind = 'enrollment_request'
			   AND target_id = ?
			   AND outcome = 'success'`,
			expected.event,
			account.ID,
			expected.id,
		)
	}

	// Approval and rejection do not themselves
	// register devices or activate credentials.
	assertCount(
		0,
		"SELECT COUNT(*) FROM devices",
	)

	assertCount(
		0,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	// Verify rollback when persistent audit recording
	// fails during an actual HTTP decision request.
	_, err = db.ExecContext(
		ctx,
		`CREATE TRIGGER fail_http_enrollment_audit
		 BEFORE INSERT ON audit_events
		 WHEN NEW.event_type = 'enrollment.approved'
		 BEGIN
		     SELECT RAISE(
		         ABORT,
		         'private-audit-failure'
		     );
		 END`,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, data = request(
		http.MethodPost,
		auditFailurePath,
		"", origin, true,
		http.StatusInternalServerError,
	)

	if strings.Contains(
		string(data),
		"private-audit-failure",
	) {
		t.Fatal("internal audit error exposed")
	}

	assertCount(
		1,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE id = ?
		   AND state = 'pending'
		   AND decision_by IS NULL
		   AND decision_at IS NULL`,
		auditFailure.pending.RequestID,
	)

	_, err = db.ExecContext(
		ctx,
		"DROP TRIGGER fail_http_enrollment_audit",
	)
	if err != nil {
		t.Fatal(err)
	}

	// The approved agent observes the administrator's
	// decision through its actual gRPC connection.
	approvedStatus, err :=
		approved.connection.GetEnrollmentStatus(ctx)

	if err != nil {
		t.Fatal(err)
	}

	if approvedStatus.GetState() !=
		rackosv1.EnrollmentState_ENROLLMENT_STATE_APPROVED {
		t.Fatal("agent did not observe approval")
	}

	// Only this step registers the device.
	completed, err :=
		approved.connection.CompleteEnrollment(
			ctx,
			installationID,
		)

	if err != nil {
		t.Fatal(err)
	}

	if completed.GetDeviceId() == "" ||
		completed.GetInstallationId() != installationID {
		t.Fatal("incorrect completion acknowledgement")
	}

	// A repeated completion must return the
	// original registered device.
	repeated, err :=
		approved.connection.CompleteEnrollment(
			ctx,
			installationID,
		)

	if err != nil ||
		repeated.GetDeviceId() != completed.GetDeviceId() {
		t.Fatal("completion retry changed device identity")
	}

	for _, entry := range []struct {
		value testEnrollment
		want  rackosv1.EnrollmentState
	}{
		{
			rejected,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_REJECTED,
		},
		{
			expired,
			rackosv1.EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		},
	} {
		result, err :=
			entry.value.connection.GetEnrollmentStatus(ctx)

		if err != nil {
			t.Fatal(err)
		}

		if result.GetState() != entry.want {
			t.Fatal("incorrect terminal enrollment state")
		}

		_, err =
			entry.value.connection.CompleteEnrollment(
				ctx,
				installationID,
			)

		if status.Code(err) != codes.FailedPrecondition {
			t.Fatal("terminal enrollment permitted completion")
		}
	}

	assertCount(
		1,
		"SELECT COUNT(*) FROM devices",
	)

	assertCount(
		1,
		"SELECT COUNT(*) FROM agent_credentials",
	)

	// Management queries now expose the completed
	// device identity, but not its credentials.
	_, data = request(
		http.MethodGet,
		listPath+"/"+approved.pending.RequestID,
		"", "", false,
		http.StatusOK,
	)

	var stored enrollment.EnrollmentView

	if err := json.Unmarshal(
		data,
		&stored,
	); err != nil {
		t.Fatal(err)
	}

	if stored.State != enrollment.StateCompleted ||
		stored.CompletedDeviceID != completed.GetDeviceId() ||
		stored.CompletedAt == nil {
		t.Fatal("management view did not reflect completion")
	}

	// Verify the registered monitoring credential.
	bootstrap, err := agentclient.New(
		address,
		caPEM,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = bootstrap.Close()
	})

	enrolled := state.State{
		ApplianceAddress: address,
		CAPEM:            string(caPEM),
		InstallationID:   installationID,
		DeviceID:         completed.GetDeviceId(),
		AgentToken:       approved.pending.AgentToken,

		HeartbeatIntervalSeconds: completed.
			GetHeartbeatIntervalSeconds(),
	}

	pendingRequest, err := state.NewCertificateRequest()
	if err != nil {
		t.Fatal(err)
	}

	certificateState := state.CertificateState{
		InstallationID: enrolled.InstallationID,
		DeviceID:       enrolled.DeviceID,
		Pending:        pendingRequest,
	}

	certificate, err := bootstrap.RequestCertificate(
		ctx,
		enrolled,
		certificateState,
	)
	if err != nil {
		t.Fatal(err)
	}

	pair, err := certificate.TLSCertificate(
		enrolled,
		time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}

	monitor, err := agentclient.NewWithCertificate(
		address,
		caPEM,
		pair,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = monitor.Close()
	})

	interval, err := monitor.Heartbeat(
		ctx,
		completed.GetDeviceId(),
		approved.pending.AgentToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if interval == 0 {
		t.Fatal("incorrect heartbeat interval")
	}

	_, err = monitor.Heartbeat(
		ctx,
		completed.GetDeviceId(),
		approved.pending.PendingToken,
	)

	if status.Code(err) != codes.Unauthenticated {
		t.Fatal("pending credential authenticated monitoring")
	}

	// Decisions do not renew administrator activity.
	currentSession, err := sessions.Validate(
		ctx,
		sessionToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if currentSession != originalSession {
		t.Fatal("enrollment decisions modified session activity")
	}

	request(
		http.MethodPost,
		authLogoutPath,
		"", origin, true,
		http.StatusNoContent,
	)

	request(
		http.MethodPost,
		auditFailurePath,
		"", origin, true,
		http.StatusUnauthorized,
	)

	// Replay the revoked session explicitly.
	replay, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		httpServer.URL+auditFailurePath,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	replay.Header.Set("Origin", origin)

	replay.Header.Set(
		authCSRFHeaderName,
		authCSRFHeaderValue,
	)

	replay.AddCookie(&http.Cookie{
		Name:  sessionCookieName,
		Value: sessionToken,
	})

	response, err := client.Do(replay)

	if err != nil {
		t.Fatal(err)
	}

	_ = response.Body.Close()

	if response.StatusCode != http.StatusUnauthorized {
		t.Fatal("revoked session authorized a decision")
	}

	assertCount(
		2,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'enrollment_request'
		   AND event_type IN (
		       'enrollment.approved',
		       'enrollment.rejected'
		   )`,
	)
}
func TestEnrollmentDecisionHTTPErrorMapping(t *testing.T) {
	tests := []struct {
		err  error
		code int
	}{
		{
			session.ErrInvalidSession,
			http.StatusUnauthorized,
		},
		{
			enrollment.ErrInvalidEnrollmentQuery,
			http.StatusBadRequest,
		},
		{
			enrollment.ErrInvalidDecision,
			http.StatusBadRequest,
		},
		{
			enrollment.ErrEnrollmentNotFound,
			http.StatusNotFound,
		},
		{
			enrollment.ErrDecisionUnavailable,
			http.StatusConflict,
		},
		{
			errors.New("private-database-diagnostic"),
			http.StatusInternalServerError,
		},
	}

	for _, test := range tests {
		t.Run(test.err.Error(), func(t *testing.T) {
			recorder := httptest.NewRecorder()

			writeEnrollmentDecisionError(
				recorder,
				test.err,
			)

			if recorder.Code != test.code {
				t.Fatalf(
					"expected %d, got %d",
					test.code,
					recorder.Code,
				)
			}

			if strings.Contains(
				recorder.Body.String(),
				"private-database-diagnostic",
			) {
				t.Fatal("internal error exposed")
			}

			if recorder.Header().Get(
				"Cache-Control",
			) != "no-store" {
				t.Fatal("missing cache protection")
			}
		})
	}
}

func TestReadOnlyEnrollmentRoutesRejectDecisions(t *testing.T) {
	mux := http.NewServeMux()

	// This repository implements reads only.
	registerEnrollmentRoutes(
		mux,
		failingEnrollmentReader{},
	)

	for _, action := range []string{
		"approve",
		"reject",
	} {
		request := httptest.NewRequest(
			http.MethodPost,
			"https://127.0.0.1:8443/api/v1/enrollments/"+
				strings.Repeat("1", 32)+"/"+action,
			nil,
		)

		recorder := httptest.NewRecorder()

		mux.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusNotFound {
			t.Fatal("read-only repository exposed mutation route")
		}
	}
}
