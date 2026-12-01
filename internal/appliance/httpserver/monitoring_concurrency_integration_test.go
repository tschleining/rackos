package httpserver

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/admin"
	"github.com/tschleining/rackos/internal/appliance/audit"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/monitoring"
	"github.com/tschleining/rackos/internal/appliance/session"
)

type concurrentMonitoringFixture struct {
	ctx        context.Context
	db         *sql.DB
	repository *monitoring.Repository
	sessions   *session.Repository
	account    admin.Administrator
	issued     session.IssuedSession

	servers [2]*httptest.Server
}

type concurrentMonitoringRequest struct {
	method  string
	path    string
	payload string
}

type concurrentMonitoringResponse struct {
	code   int
	body   []byte
	header http.Header
	err    error
}

func newConcurrentMonitoringFixture(
	t *testing.T,
	independentConnections bool,
) *concurrentMonitoringFixture {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		60*time.Second,
	)
	t.Cleanup(cancel)

	dir := t.TempDir()

	db, err := database.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		db.Close()
	})

	administrators := admin.NewRepository(db)
	sessions := session.NewRepository(db)

	account, err := administrators.CreateInitial(
		ctx,
		"admin",
		admin.PasswordDigest{
			Scheme: admin.PasswordScheme,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	issued, err := sessions.Issue(ctx, account)
	if err != nil {
		t.Fatal(err)
	}

	repository := monitoring.NewRepository(db)

	newServer := func(
		administrators *admin.Repository,
		sessions *session.Repository,
		repository *monitoring.Repository,
	) *httptest.Server {
		t.Helper()

		administrative :=
			monitoring.NewAdministrativeRepository(
				repository,
				sessions,
			)

		handler :=
			NewAuthenticatedManagementHandlerWithMonitoring(
				"0.1.0-test",
				alwaysReady,
				testManagementDeviceReader(),
				nil,
				nil,
				administrators,
				sessions,
				nil,
				administrative,
			)

		server := httptest.NewUnstartedServer(
			handler,
		)

		server.TLS = &tls.Config{
			MinVersion: tls.VersionTLS13,
		}

		server.StartTLS()

		server.Client().CheckRedirect = func(
			req *http.Request,
			via []*http.Request,
		) error {
			return http.ErrUseLastResponse
		}

		t.Cleanup(server.Close)

		return server
	}

	first := newServer(
		administrators,
		sessions,
		repository,
	)

	second := first

	if independentConnections {
		// Separate database handles must compete for
		// SQLite's writer lock instead of relying on
		// the same Go database connection pool.
		secondDB, err := database.Open(
			ctx,
			dir,
		)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			secondDB.Close()
		})

		second = newServer(
			admin.NewRepository(secondDB),
			session.NewRepository(secondDB),
			monitoring.NewRepository(secondDB),
		)
	}

	return &concurrentMonitoringFixture{
		ctx:        ctx,
		db:         db,
		repository: repository,
		sessions:   sessions,
		account:    account,
		issued:     issued,

		servers: [2]*httptest.Server{
			first,
			second,
		},
	}
}

// execute performs one authenticated request.
//
// This function runs in a worker goroutine and must
// return errors instead of calling testing.T.Fatal.
func (f *concurrentMonitoringFixture) execute(
	index int,
	operation concurrentMonitoringRequest,
) concurrentMonitoringResponse {
	server := f.servers[index]

	request, err := http.NewRequestWithContext(
		f.ctx,
		operation.method,
		server.URL+operation.path,
		strings.NewReader(operation.payload),
	)
	if err != nil {
		return concurrentMonitoringResponse{
			err: err,
		}
	}

	request.AddCookie(&http.Cookie{
		Name:  sessionCookieName,
		Value: f.issued.Token(),
	})

	request.Header.Set(
		"Origin",
		server.URL,
	)

	request.Header.Set(
		authCSRFHeaderName,
		authCSRFHeaderValue,
	)

	request.Header.Set(
		"Sec-Fetch-Site",
		"same-origin",
	)

	if operation.payload != "" {
		request.Header.Set(
			"Content-Type",
			"application/json",
		)
	}

	response, err := server.Client().Do(request)
	if err != nil {
		return concurrentMonitoringResponse{
			err: err,
		}
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return concurrentMonitoringResponse{
			err: err,
		}
	}

	if response.TLS == nil ||
		response.TLS.Version != tls.VersionTLS13 ||
		len(response.TLS.VerifiedChains) == 0 {
		return concurrentMonitoringResponse{
			err: errors.New(
				"concurrent request did not use verified TLS",
			),
		}
	}

	if response.Header.Get("Cache-Control") != "no-store" ||
		response.Header.Get("Set-Cookie") != "" ||
		response.Header.Get("Access-Control-Allow-Origin") != "" {
		return concurrentMonitoringResponse{
			err: errors.New(
				"incorrect concurrent response security headers",
			),
		}
	}

	if response.StatusCode >= 400 &&
		response.Header.Get("Location") != "" {
		return concurrentMonitoringResponse{
			err: errors.New(
				"failed mutation returned Location",
			),
		}
	}

	return concurrentMonitoringResponse{
		code:   response.StatusCode,
		body:   body,
		header: response.Header.Clone(),
	}
}

// compete releases both HTTP requests from the same
// start barrier and collects both results.
func (f *concurrentMonitoringFixture) compete(
	t *testing.T,
	first concurrentMonitoringRequest,
	second concurrentMonitoringRequest,
) [2]concurrentMonitoringResponse {
	t.Helper()

	operations := [2]concurrentMonitoringRequest{
		first,
		second,
	}

	start := make(chan struct{})
	ready := make(chan struct{}, 2)

	type indexedResponse struct {
		index    int
		response concurrentMonitoringResponse
	}

	results := make(chan indexedResponse, 2)

	for index, operation := range operations {
		go func(
			index int,
			operation concurrentMonitoringRequest,
		) {
			ready <- struct{}{}

			<-start

			results <- indexedResponse{
				index: index,
				response: f.execute(
					index,
					operation,
				),
			}
		}(index, operation)
	}

	// Ensure both workers are ready before
	// releasing the competing requests.
	<-ready
	<-ready

	close(start)

	var responses [2]concurrentMonitoringResponse

	for i := 0; i < len(responses); i++ {
		result := <-results

		responses[result.index] =
			result.response
	}

	for index, response := range responses {
		if response.err != nil {
			t.Fatalf(
				"request %d failed: %v",
				index,
				response.err,
			)
		}
	}

	return responses
}

func (f *concurrentMonitoringFixture) seed(
	t *testing.T,
	name string,
	enabled bool,
) monitoring.Check {
	t.Helper()

	request, err := parseMonitoringConfigRequest(
		[]byte(testMonitoringCreatePayload),
		false,
	)
	if err != nil {
		t.Fatal(err)
	}

	cfg := request.config

	cfg.Name = name
	cfg.Enabled = enabled

	check, err := f.repository.Create(
		f.ctx,
		cfg,
	)
	if err != nil {
		t.Fatal(err)
	}

	return check
}

func (f *concurrentMonitoringFixture) assertSingleAudit(
	t *testing.T,
	event audit.EventType,
	checkID string,
) {
	t.Helper()

	var total int

	err := f.db.QueryRowContext(
		f.ctx,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE target_kind = 'monitoring_check'`,
	).Scan(&total)

	if err != nil {
		t.Fatal(err)
	}

	if total != 1 {
		t.Fatalf(
			"expected one committed audit event, got %d",
			total,
		)
	}

	var matching int

	err = f.db.QueryRowContext(
		f.ctx,
		`SELECT COUNT(*)
		 FROM audit_events
		 WHERE event_type = ?
		   AND target_kind = 'monitoring_check'
		   AND target_id = ?
		   AND actor_kind = 'administrator'
		   AND actor_id = ?
		   AND outcome = 'success'`,
		string(event),
		checkID,
		f.account.ID,
	).Scan(&matching)

	if err != nil {
		t.Fatal(err)
	}

	if matching != 1 {
		t.Fatal("incorrect winning mutation audit metadata")
	}

	current, err := f.sessions.Validate(
		f.ctx,
		f.issued.Token(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if current != f.issued.Session {
		t.Fatal("concurrent mutations changed session activity")
	}
}

func (f *concurrentMonitoringFixture) assertCommittedStatus(
	t *testing.T,
	response concurrentMonitoringResponse,
) monitoringStatusResponse {
	t.Helper()

	var actual monitoringStatusResponse

	if err := json.Unmarshal(
		response.body,
		&actual,
	); err != nil {
		t.Fatal(err)
	}

	status, err := f.repository.GetStatus(
		f.ctx,
		actual.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	expected, err := toMonitoringStatusResponse(
		status,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("winning response differs from persisted monitoring status")
	}

	return actual
}

func assertConcurrentMonitoringWinner(
	t *testing.T,
	responses [2]concurrentMonitoringResponse,
	successCode int,
	failureCode int,
	failureMessage string,
) int {
	t.Helper()

	winner := -1
	failures := 0

	for index, response := range responses {
		switch response.code {
		case successCode:
			if winner != -1 {
				t.Fatal("both competing mutations succeeded")
			}

			winner = index

		case failureCode:
			failures++

			var payload map[string]string

			if err := json.Unmarshal(
				response.body,
				&payload,
			); err != nil {
				t.Fatal(err)
			}

			if len(payload) != 1 ||
				payload["error"] != failureMessage {
				t.Fatalf(
					"incorrect losing mutation response: %s",
					response.body,
				)
			}

		default:
			t.Fatalf(
				"unexpected concurrent response %d: %s",
				response.code,
				response.body,
			)
		}
	}

	if winner == -1 || failures != 1 {
		t.Fatal("expected exactly one committed mutation")
	}

	return winner
}

func TestMonitoringHTTPConcurrentMutations(
	t *testing.T,
) {
	for _, independent := range []bool{
		false,
		true,
	} {
		name := "shared database handle"

		if independent {
			name = "independent database handles"
		}

		t.Run(name, func(t *testing.T) {
			t.Run("competing updates", func(t *testing.T) {
				testConcurrentMonitoringUpdates(
					t,
					independent,
				)
			})

			t.Run("competing enables", func(t *testing.T) {
				testConcurrentMonitoringEnables(
					t,
					independent,
				)
			})

			t.Run("update versus delete", func(t *testing.T) {
				testConcurrentMonitoringUpdateDelete(
					t,
					independent,
				)
			})

			t.Run("competing capacity", func(t *testing.T) {
				testConcurrentMonitoringCapacity(
					t,
					independent,
				)
			})
		})
	}
}

func testConcurrentMonitoringUpdates(
	t *testing.T,
	independent bool,
) {
	t.Helper()

	f := newConcurrentMonitoringFixture(
		t,
		independent,
	)

	check := f.seed(
		t,
		"Original configuration",
		true,
	)

	path := monitoringChecksPath +
		"/" + check.ID

	names := [2]string{
		"Administrator replacement A",
		"Administrator replacement B",
	}

	update := func(
		name string,
	) concurrentMonitoringRequest {
		return concurrentMonitoringRequest{
			method: http.MethodPut,
			path:   path,

			payload: strings.Replace(
				testMonitoringUpdatePayload(`"1"`),
				"NAS HTTPS",
				name,
				1,
			),
		}
	}

	responses := f.compete(
		t,
		update(names[0]),
		update(names[1]),
	)

	winner := assertConcurrentMonitoringWinner(
		t,
		responses,
		http.StatusOK,
		http.StatusConflict,
		"monitoring check revision conflict",
	)

	status := f.assertCommittedStatus(
		t,
		responses[winner],
	)

	if status.ID != check.ID ||
		status.Name != names[winner] ||
		status.Revision != "2" ||
		!status.Enabled ||
		status.State != "unknown" {
		t.Fatal("incorrect committed replacement")
	}

	stored, err := f.repository.Get(
		f.ctx,
		check.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	expectedConfig := check.Config
	expectedConfig.Name = names[winner]

	if stored.Config != expectedConfig {
		t.Fatal("losing update modified configuration")
	}

	f.assertSingleAudit(
		t,
		audit.EventMonitoringCheckUpdated,
		check.ID,
	)
}

func testConcurrentMonitoringEnables(
	t *testing.T,
	independent bool,
) {
	t.Helper()

	f := newConcurrentMonitoringFixture(
		t,
		independent,
	)

	check := f.seed(
		t,
		"Competing enabled state",
		false,
	)

	operation := concurrentMonitoringRequest{
		method: http.MethodPost,

		path: monitoringChecksPath +
			"/" + check.ID + "/enable",

		payload: `{"expected_revision":"1"}`,
	}

	responses := f.compete(
		t,
		operation,
		operation,
	)

	winner := assertConcurrentMonitoringWinner(
		t,
		responses,
		http.StatusOK,
		http.StatusConflict,
		"monitoring check revision conflict",
	)

	status := f.assertCommittedStatus(
		t,
		responses[winner],
	)

	if status.ID != check.ID ||
		status.Revision != "2" ||
		!status.Enabled ||
		status.State != "unknown" ||
		status.LatestResult != nil {
		t.Fatal("incorrect competing enable outcome")
	}

	f.assertSingleAudit(
		t,
		audit.EventMonitoringCheckEnabled,
		check.ID,
	)
}

func testConcurrentMonitoringUpdateDelete(
	t *testing.T,
	independent bool,
) {
	t.Helper()

	f := newConcurrentMonitoringFixture(
		t,
		independent,
	)

	check := f.seed(
		t,
		"Replacement deletion conflict",
		true,
	)

	// Persist execution history so the test also
	// verifies the winning deletion's cascade.
	published, err := f.repository.PublishResult(
		f.ctx,
		monitoring.ExecutionResult{
			ID:       testMonitoringResponseResultID,
			CheckID:  check.ID,
			Revision: check.Revision,

			StartedAt:   check.UpdatedAt,
			CompletedAt: check.UpdatedAt,

			Classification: monitoring.ResultSuccess,
			HTTPStatus:     200,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	path := monitoringChecksPath +
		"/" + check.ID

	responses := f.compete(
		t,
		concurrentMonitoringRequest{
			method: http.MethodPut,
			path:   path,

			payload: strings.Replace(
				testMonitoringUpdatePayload(`"1"`),
				"NAS HTTPS",
				"Winning replacement",
				1,
			),
		},
		concurrentMonitoringRequest{
			method: http.MethodDelete,

			path: path +
				"?expected_revision=1",
		},
	)

	switch {
	case responses[0].code == http.StatusOK &&
		responses[1].code == http.StatusConflict:

		// Replacement won. The original result
		// remains in history but cannot establish
		// health for the new configuration revision.
		assertConcurrentMonitoringWinner(
			t,
			responses,
			http.StatusOK,
			http.StatusConflict,
			"monitoring check revision conflict",
		)

		status := f.assertCommittedStatus(
			t,
			responses[0],
		)

		if status.ID != check.ID ||
			status.Revision != "2" ||
			status.Name != "Winning replacement" ||
			!status.Enabled ||
			status.State != "unknown" ||
			status.LatestResult != nil {
			t.Fatal("incorrect winning replacement state")
		}

		history, err := f.repository.ListResults(
			f.ctx,
			check.ID,
			monitoring.HistoryQuery{},
		)
		if err != nil {
			t.Fatal(err)
		}

		if len(history.Results) != 1 ||
			history.Results[0] != published {
			t.Fatal("losing deletion modified execution history")
		}

		f.assertSingleAudit(
			t,
			audit.EventMonitoringCheckUpdated,
			check.ID,
		)

	case responses[0].code == http.StatusNotFound &&
		responses[1].code == http.StatusNoContent:

		// Deletion won. Replacement cannot revive
		// the permanently removed configuration.
		assertConcurrentMonitoringWinner(
			t,
			responses,
			http.StatusNoContent,
			http.StatusNotFound,
			"monitoring check not found",
		)

		if len(responses[1].body) != 0 {
			t.Fatal("winning deletion returned a body")
		}

		_, err := f.repository.Get(
			f.ctx,
			check.ID,
		)

		if !errors.Is(
			err,
			monitoring.ErrCheckNotFound,
		) {
			t.Fatal("winning deletion did not remove configuration")
		}

		var count int

		err = f.db.QueryRowContext(
			f.ctx,
			`SELECT COUNT(*)
			 FROM monitoring_results
			 WHERE check_id = ?`,
			check.ID,
		).Scan(&count)

		if err != nil {
			t.Fatal(err)
		}

		if count != 0 {
			t.Fatal("winning deletion retained execution history")
		}

		f.assertSingleAudit(
			t,
			audit.EventMonitoringCheckDeleted,
			check.ID,
		)

	default:
		t.Fatalf(
			"unexpected competing update/delete outcomes: update=%d %s; delete=%d %s",
			responses[0].code,
			responses[0].body,
			responses[1].code,
			responses[1].body,
		)
	}
}

func testConcurrentMonitoringCapacity(
	t *testing.T,
	independent bool,
) {
	t.Helper()

	f := newConcurrentMonitoringFixture(
		t,
		independent,
	)

	// Leave exactly one configuration slot.
	for i := 0; i < monitoring.MaxChecks-1; i++ {
		f.seed(
			t,
			fmt.Sprintf("Capacity fixture %d", i),
			false,
		)
	}

	names := [2]string{
		"Competing creation A",
		"Competing creation B",
	}

	create := func(
		name string,
	) concurrentMonitoringRequest {
		return concurrentMonitoringRequest{
			method: http.MethodPost,
			path:   monitoringChecksPath,

			payload: strings.Replace(
				testMonitoringCreatePayload,
				"NAS HTTPS",
				name,
				1,
			),
		}
	}

	responses := f.compete(
		t,
		create(names[0]),
		create(names[1]),
	)

	winner := assertConcurrentMonitoringWinner(
		t,
		responses,
		http.StatusCreated,
		http.StatusConflict,
		"monitoring check capacity reached",
	)

	status := f.assertCommittedStatus(
		t,
		responses[winner],
	)

	if !monitoring.ValidCheckID(status.ID) ||
		status.Name != names[winner] ||
		status.Revision != "1" ||
		status.Enabled ||
		status.State != "disabled" {
		t.Fatal("incorrect winning creation")
	}

	if responses[winner].header.Get("Location") !=
		monitoringChecksPath+"/"+status.ID {
		t.Fatal("incorrect winning creation Location")
	}

	checks, err := f.repository.List(f.ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(checks) != monitoring.MaxChecks {
		t.Fatalf(
			"expected exactly %d checks, got %d",
			monitoring.MaxChecks,
			len(checks),
		)
	}

	for _, check := range checks {
		if check.Config.Name == names[1-winner] {
			t.Fatal("losing creation persisted configuration")
		}
	}

	f.assertSingleAudit(
		t,
		audit.EventMonitoringCheckCreated,
		status.ID,
	)
}
