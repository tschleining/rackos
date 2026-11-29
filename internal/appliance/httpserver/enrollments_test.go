package httpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/auth"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/devices"
	"github.com/tschleining/rackos/internal/appliance/enrollment"
	"github.com/tschleining/rackos/internal/appliance/session"
)

func TestEnrollmentHTTPQueryParsing(t *testing.T) {
	const id = "00000000000000000000000000000001"

	query, err := parseEnrollmentQuery("")

	if err != nil ||
		query.State != "" ||
		query.Limit != 0 ||
		query.After != nil {
		t.Fatal("incorrect default enrollment query")
	}

	query, err = parseEnrollmentQuery(
		"state=approved&limit=25&cursor=1800000000000." + id,
	)

	if err != nil {
		t.Fatal(err)
	}

	if query.State != enrollment.StateApproved ||
		query.Limit != 25 ||
		query.After == nil ||
		query.After.ID != id ||
		query.After.CreatedAtMillis != 1800000000000 {
		t.Fatal("incorrect enrollment query parameters")
	}

	if encodeEnrollmentCursor(*query.After) !=
		"1800000000000."+id {
		t.Fatal("cursor encoding did not round-trip")
	}

	for _, value := range []string{
		"pending",
		"approved",
		"rejected",
		"expired",
		"completed",
	} {
		query, err := parseEnrollmentQuery(
			"state=" + value,
		)

		if err != nil || string(query.State) != value {
			t.Fatalf("valid state filter rejected: %s", value)
		}
	}

	for _, invalid := range []string{
		"state=",
		"state=PENDING",
		"state=unknown",
		"state=pending&state=approved",
		"limit=",
		"limit=0",
		"limit=-1",
		"limit=101",
		"limit=01",
		"limit=%2B1",
		"limit=1.5",
		"limit=10&limit=20",
		"cursor=",
		"cursor=invalid",
		"cursor=0." + id,
		"cursor=-1." + id,
		"cursor=01800000000000." + id,
		"cursor=1800000000000.invalid",
		"cursor=1800000000000." +
			strings.Repeat("A", 32),
		"cursor=1800000000000." +
			id + ".extra",
		"cursor=9223372036854775808." + id,
		"cursor=1800000000000." + id +
			"&cursor=1800000000000." + id,
		"unknown=true",
		"state=%ZZ",
		"limit=1;state=pending",
	} {
		t.Run(invalid, func(t *testing.T) {
			_, err := parseEnrollmentQuery(invalid)

			if !errors.Is(
				err,
				enrollment.ErrInvalidEnrollmentQuery,
			) {
				t.Fatalf(
					"invalid query accepted: %v",
					err,
				)
			}
		})
	}
}

func TestEnrollmentManagementHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	administrators := admin.NewRepository(db)
	sessions := session.NewRepository(db)
	repository := enrollment.NewPendingRepository(db)

	const password = "Synthetic-RackOS-Enrollment-Test-42"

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

	_, err = administrators.CreateInitial(
		ctx,
		"admin",
		digest,
	)

	if err != nil {
		t.Fatal(err)
	}

	var requestIDs []string
	var forbiddenValues []string

	for value := byte(1); value <= 3; value++ {
		invitation, err := enrollment.Issue(
			ctx,
			db,
			enrollment.DefaultTTL,
		)

		if err != nil {
			t.Fatal(err)
		}

		secret := make([]byte, 32)
		secret[0] = value

		pendingToken := "rackos_pending_" +
			base64.RawURLEncoding.EncodeToString(secret)

		id := fmt.Sprintf("%032x", value)

		request := enrollment.PendingSubmission{
			ID:              id,
			InvitationToken: invitation.Token,
			PendingToken:    pendingToken,
			Device: devices.DeviceInfo{
				Hostname: fmt.Sprintf(
					"test-host-%d",
					value,
				),
				OS:           "linux",
				Architecture: "amd64",
				AgentVersion: "0.1.0-test",
			},
		}

		if _, err := repository.Submit(
			ctx, request,
		); err != nil {
			t.Fatal(err)
		}

		requestIDs = append(requestIDs, id)

		forbiddenValues = append(
			forbiddenValues,
			invitation.ID,
			invitation.Token,
			pendingToken,
		)
	}

	// Simulate one expired pending request without
	// waiting for its full enrollment lifetime.
	expiredCreatedAt := time.Now().
		Add(-25 * time.Hour)

	_, err = db.ExecContext(
		ctx,
		`UPDATE pending_enrollments
		 SET created_at = ?,
		     expires_at = ?
		 WHERE id = ?`,
		expiredCreatedAt.UnixMilli(),
		expiredCreatedAt.Add(
			enrollment.PendingTTL,
		).UnixMilli(),
		requestIDs[0],
	)

	if err != nil {
		t.Fatal(err)
	}

	management, err :=
		NewAuthenticatedManagementServerWithEnrollment(
			"127.0.0.1:8443",
			"0.1.0-test",
			db.PingContext,
			devices.NewRepository(db),
			nil,
			nil,
			administrators,
			sessions,
			repository,
		)

	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewTLSServer(
		management.Handler,
	)
	defer server.Close()

	client := server.Client()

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
		csrf bool,
		expected int,
	) (*http.Response, []byte) {
		t.Helper()

		req, err := http.NewRequestWithContext(
			ctx,
			method,
			server.URL+path,
			strings.NewReader(body),
		)

		if err != nil {
			t.Fatal(err)
		}

		if method == http.MethodPost {
			req.Header.Set("Origin", server.URL)
		}

		if body != "" {
			req.Header.Set(
				"Content-Type",
				"application/json",
			)
		}

		if csrf {
			req.Header.Set(
				authCSRFHeaderName,
				authCSRFHeaderValue,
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
			t.Fatal("missing management cache protection")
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

	const listPath = "/api/v1/enrollments"

	itemPath := listPath + "/" + requestIDs[1]

	// Anonymous requests must not reach the
	// enrollment repository.
	request(
		http.MethodGet,
		listPath,
		"", false,
		http.StatusUnauthorized,
	)

	request(
		http.MethodGet,
		itemPath,
		"", false,
		http.StatusUnauthorized,
	)

	request(
		http.MethodPost,
		listPath,
		"", false,
		http.StatusUnauthorized,
	)

	login, _ := request(
		http.MethodPost,
		authLoginPath,
		`{"username":"admin","password":"`+
			password+`"}`,
		true,
		http.StatusOK,
	)

	cookies := login.Cookies()

	if len(cookies) != 1 {
		t.Fatal("login did not issue a session cookie")
	}

	sessionToken := cookies[0].Value

	before, err := sessions.Validate(
		ctx,
		sessionToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	// Verify effective-state filtering and pagination.
	_, data := request(
		http.MethodGet,
		listPath+"?state=pending&limit=1",
		"", false,
		http.StatusOK,
	)

	var firstPage enrollmentListResponse

	if err := json.Unmarshal(
		data,
		&firstPage,
	); err != nil {
		t.Fatal(err)
	}

	if len(firstPage.Enrollments) != 1 ||
		firstPage.NextCursor == nil ||
		firstPage.Enrollments[0].State !=
			enrollment.StatePending {
		t.Fatal("incorrect first enrollment page")
	}

	_, data = request(
		http.MethodGet,
		listPath+"?state=pending&limit=1&cursor="+
			*firstPage.NextCursor,
		"", false,
		http.StatusOK,
	)

	var secondPage enrollmentListResponse

	if err := json.Unmarshal(
		data,
		&secondPage,
	); err != nil {
		t.Fatal(err)
	}

	if len(secondPage.Enrollments) != 1 ||
		secondPage.NextCursor != nil ||
		secondPage.Enrollments[0].ID ==
			firstPage.Enrollments[0].ID ||
		secondPage.Enrollments[0].State !=
			enrollment.StatePending {
		t.Fatal("incorrect second enrollment page")
	}

	_, data = request(
		http.MethodGet,
		listPath+"?state=expired",
		"", false,
		http.StatusOK,
	)

	var expiredPage enrollmentListResponse

	if err := json.Unmarshal(
		data,
		&expiredPage,
	); err != nil {
		t.Fatal(err)
	}

	if len(expiredPage.Enrollments) != 1 ||
		expiredPage.Enrollments[0].ID != requestIDs[0] ||
		expiredPage.Enrollments[0].State !=
			enrollment.StateExpired {
		t.Fatal("incorrect expired enrollment query")
	}

	// Empty responses must contain an array,
	// not a null enrollment collection.
	_, data = request(
		http.MethodGet,
		listPath+"?state=completed",
		"", false,
		http.StatusOK,
	)

	var empty enrollmentListResponse

	if err := json.Unmarshal(
		data, &empty,
	); err != nil {
		t.Fatal(err)
	}

	if empty.Enrollments == nil ||
		len(empty.Enrollments) != 0 ||
		empty.NextCursor != nil {
		t.Fatal("incorrect empty enrollment response")
	}

	// Retrieve a specific enrollment.
	_, data = request(
		http.MethodGet,
		itemPath,
		"", false,
		http.StatusOK,
	)

	var record enrollment.EnrollmentView

	if err := json.Unmarshal(
		data, &record,
	); err != nil {
		t.Fatal(err)
	}

	if record.ID != requestIDs[1] ||
		record.Hostname != "test-host-2" ||
		record.State != enrollment.StatePending {
		t.Fatal("incorrect enrollment detail response")
	}

	request(
		http.MethodHead,
		itemPath,
		"", false,
		http.StatusOK,
	)

	request(
		http.MethodGet,
		listPath+"/"+strings.Repeat("f", 32),
		"", false,
		http.StatusNotFound,
	)

	request(
		http.MethodGet,
		listPath+"/invalid-id",
		"", false,
		http.StatusBadRequest,
	)

	request(
		http.MethodGet,
		itemPath+"?unexpected=true",
		"", false,
		http.StatusBadRequest,
	)

	for _, query := range []string{
		"state=unknown",
		"limit=101",
		"limit=1&limit=2",
		"cursor=invalid",
		"unknown=true",
	} {
		request(
			http.MethodGet,
			listPath+"?"+query,
			"", false,
			http.StatusBadRequest,
		)
	}

	unsupported, _ := request(
		http.MethodPost,
		listPath,
		"", false,
		http.StatusMethodNotAllowed,
	)

	if unsupported.Header.Get("Allow") !=
		"GET, HEAD" {
		t.Fatal("incorrect enrollment Allow header")
	}

	// Existing management routes must still work.
	request(
		http.MethodGet,
		"/api/v1/devices",
		"", false,
		http.StatusOK,
	)

	request(
		http.MethodGet,
		"/api/v1/version",
		"", false,
		http.StatusOK,
	)

	after, err := sessions.Validate(
		ctx,
		sessionToken,
	)

	if err != nil {
		t.Fatal(err)
	}

	if after != before {
		t.Fatal("enrollment queries modified session activity")
	}

	var count int

	err = db.QueryRowContext(
		ctx,
		`SELECT COUNT(*)
		 FROM pending_enrollments
		 WHERE state = 'pending'`,
	).Scan(&count)

	if err != nil || count != 3 {
		t.Fatal("read-only enrollment API modified stored state")
	}

	// Reject cross-origin requests even when the
	// client has a valid session.
	crossOrigin, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		server.URL+listPath,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	crossOrigin.Header.Set(
		"Origin",
		"https://example.com",
	)

	blocked, err := client.Do(crossOrigin)
	if err != nil {
		t.Fatal(err)
	}

	_ = blocked.Body.Close()

	if blocked.StatusCode != http.StatusForbidden {
		t.Fatal("cross-origin enrollment request accepted")
	}

	request(
		http.MethodPost,
		authLogoutPath,
		"", true,
		http.StatusNoContent,
	)

	request(
		http.MethodGet,
		listPath,
		"", false,
		http.StatusUnauthorized,
	)

	// Explicit replay must also fail, independent
	// of browser cookie deletion.
	replay, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		server.URL+itemPath,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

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
		t.Fatal("revoked session accessed enrollment information")
	}
}

type failingEnrollmentReader struct{}

func (failingEnrollmentReader) ListEnrollments(
	context.Context,
	enrollment.EnrollmentQuery,
) (enrollment.EnrollmentPage, error) {
	return enrollment.EnrollmentPage{},
		errors.New("private-enrollment-database-diagnostic")
}

func (failingEnrollmentReader) GetEnrollment(
	context.Context,
	string,
) (enrollment.EnrollmentView, error) {
	return enrollment.EnrollmentView{},
		errors.New("private-enrollment-database-diagnostic")
}

func TestEnrollmentManagementSanitizedErrors(t *testing.T) {
	store := &authSessionTestStore{
		current: session.Session{
			ID:              "0123456789abcdef0123456789abcdef",
			AdministratorID: "12345678-1234-4000-8000-123456789abc",
		},
	}

	handler := NewAuthenticatedManagementHandlerWithEnrollment(
		"0.1.0-test",
		alwaysReady,
		nil,
		nil,
		nil,
		nil,
		store,
		failingEnrollmentReader{},
	)

	token := base64.RawURLEncoding.EncodeToString(
		make([]byte, session.TokenSize),
	)

	for _, path := range []string{
		"/api/v1/enrollments",
		"/api/v1/enrollments/" +
			strings.Repeat("1", 32),
	} {
		request := httptest.NewRequest(
			http.MethodGet,
			"https://127.0.0.1:8443"+path,
			nil,
		)

		request.AddCookie(&http.Cookie{
			Name:  sessionCookieName,
			Value: token,
		})

		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusInternalServerError {
			t.Fatal("incorrect repository failure response")
		}

		body := recorder.Body.String()

		if strings.Contains(
			body,
			"private-enrollment-database-diagnostic",
		) {
			t.Fatal("internal repository error was exposed")
		}

		if !strings.Contains(
			body,
			"enrollment query failed",
		) {
			t.Fatal("missing sanitized enrollment error")
		}

		if recorder.Header().Get("Cache-Control") !=
			"no-store" {
			t.Fatal("missing error response cache protection")
		}
	}
}

func TestLegacyManagementDoesNotExposeEnrollments(t *testing.T) {
	handler := NewHandlerWithManagementInventory(
		"0.1.0-test",
		alwaysReady,
		testManagementDeviceReader(),
		nil,
		nil,
	)

	for _, path := range []string{
		"/api/v1/enrollments",
		"/api/v1/enrollments/" +
			strings.Repeat("1", 32),
	} {
		request := httptest.NewRequest(
			http.MethodGet,
			"http://127.0.0.1:8080"+path,
			nil,
		)

		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusNotFound {
			t.Fatal("legacy router exposed enrollment routes")
		}
	}
}
