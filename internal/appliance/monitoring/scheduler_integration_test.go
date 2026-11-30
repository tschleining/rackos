package monitoring

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/database"
)

// serveSchedulerIntegrationSocket handles one real
// TCP connection to a controlled loopback endpoint.
func serveSchedulerIntegrationSocket(
	listener *net.TCPListener,
	cfg CheckConfig,
	certificate tls.Certificate,
	status int,
) error {
	raw, err := listener.AcceptTCP()
	if err != nil {
		return err
	}
	defer raw.Close()

	if err := raw.SetDeadline(
		time.Now().Add(5 * time.Second),
	); err != nil {
		return err
	}

	var conn net.Conn = raw

	if cfg.Type == TypeHTTPS {
		server := tls.Server(raw, &tls.Config{
			MinVersion: tls.VersionTLS12,
			Certificates: []tls.Certificate{
				certificate,
			},
			NextProtos: []string{"http/1.1"},
		})

		if err := server.Handshake(); err != nil {
			return err
		}

		if server.ConnectionState().ServerName != cfg.ServerName {
			return errors.New("incorrect TLS server identity")
		}

		conn = server
	}

	reader := bufio.NewReader(conn)

	if cfg.Type == TypeHTTP ||
		cfg.Type == TypeHTTPS {
		request, err := http.ReadRequest(reader)
		if err != nil {
			return err
		}
		defer request.Body.Close()

		host := cfg.Address.String()
		if cfg.ServerName != "" {
			host = cfg.ServerName
		}

		authority := net.JoinHostPort(
			host,
			strconv.Itoa(int(cfg.Port)),
		)

		if request.Method != http.MethodGet ||
			request.Host != authority ||
			request.RequestURI != cfg.Path ||
			request.ContentLength != 0 ||
			len(request.TransferEncoding) != 0 {
			return errors.New("unexpected monitoring request")
		}

		for _, header := range []string{
			"Authorization",
			"Proxy-Authorization",
			"Cookie",
			"Accept-Encoding",
		} {
			if request.Header.Get(header) != "" {
				return fmt.Errorf(
					"unexpected monitoring header: %s",
					header,
				)
			}
		}

		_, err = fmt.Fprintf(
			conn,
			"HTTP/1.1 %d %s\r\n"+
				"Content-Length: 0\r\n"+
				"Connection: close\r\n\r\n",
			status,
			http.StatusText(status),
		)
		if err != nil {
			return err
		}
	}

	// TCP checks must not transmit application data.
	// HTTP checks must not retain the connection or
	// transmit additional requests.
	_, err = reader.ReadByte()

	if err == nil {
		return errors.New("unexpected additional application data")
	}

	if errors.Is(err, io.EOF) {
		return nil
	}

	if cfg.Type == TypeHTTPS &&
		errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}

	return fmt.Errorf(
		"monitoring connection did not close: %w",
		err,
	)
}

// awaitSchedulerIntegrationResult waits for a result
// to become visible through the real repository.
//
// Polling observes publication rather than assuming
// an arbitrary sleep is sufficient.
func awaitSchedulerIntegrationResult(
	t *testing.T,
	repo *Repository,
	run *schedulerLifecycleRun,
	check Check,
	classification ResultClassification,
	health HealthState,
	httpStatus int,
) Result {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		status, err := repo.GetStatus(ctx, check.ID)
		if err != nil {
			t.Fatal(err)
		}

		if status.Check.Revision == check.Revision &&
			status.LatestResult != nil {

			result := *status.LatestResult

			if status.State != health ||
				result.Classification != classification ||
				result.HTTPStatus != httpStatus ||
				result.Revision != check.Revision ||
				result.Sequence < 1 {
				t.Fatalf(
					"unexpected scheduled result: %+v",
					status,
				)
			}

			if err := result.validateForCheck(check); err != nil {
				t.Fatal(err)
			}

			return result
		}

		select {
		case <-run.done:
			t.Fatalf(
				"scheduler exited unexpectedly: %v",
				run.err,
			)

		case <-ctx.Done():
			t.Fatal("scheduled result was not published")

		case <-ticker.C:
		}
	}
}

func TestSchedulerIntegrationNetworkPublication(
	t *testing.T,
) {
	certificate, roots :=
		testMonitoringTLSCertificate(t, false)

	tests := []struct {
		name           string
		kind           CheckType
		status         int
		deny           bool
		revise         bool
		classification ResultClassification
		health         HealthState
	}{
		{
			name:           "TCP success",
			kind:           TypeTCP,
			classification: ResultSuccess,
			health:         StateHealthy,
		},
		{
			name:           "HTTP success",
			kind:           TypeHTTP,
			status:         200,
			classification: ResultSuccess,
			health:         StateHealthy,
		},
		{
			name:           "HTTP unavailable",
			kind:           TypeHTTP,
			status:         503,
			classification: ResultHTTPStatusFailure,
			health:         StateUnhealthy,
		},
		{
			name:           "HTTPS success",
			kind:           TypeHTTPS,
			status:         200,
			classification: ResultSuccess,
			health:         StateHealthy,
		},
		{
			name:           "policy denied",
			kind:           TypeTCP,
			deny:           true,
			classification: ResultPolicyDenied,
			health:         StateUnknown,
		},
		{
			name:           "HTTP revision change",
			kind:           TypeHTTP,
			status:         200,
			revise:         true,
			classification: ResultSuccess,
			health:         StateHealthy,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(
				context.Background(),
				20*time.Second,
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

			repo := NewRepository(db)

			cfg := DefaultCheckConfig(tc.kind)
			cfg.Name = tc.name
			cfg.Address = netip.MustParseAddr(
				"192.168.1.10",
			)
			cfg.Port = 8080
			cfg.Enabled = true

			if tc.kind != TypeTCP {
				cfg.Path = "/health"
			}

			if tc.kind == TypeHTTPS {
				cfg.ServerName = "nas.home.arpa"
			}

			var listener *net.TCPListener

			if !tc.deny {
				listener, err = net.ListenTCP(
					"tcp4",
					&net.TCPAddr{
						IP: net.IPv4(127, 0, 0, 1),
					},
				)
				if err != nil {
					t.Fatal(err)
				}

				t.Cleanup(func() {
					_ = listener.Close()
				})

				cfg.Port = uint16(
					listener.Addr().(*net.TCPAddr).Port,
				)

				if err := listener.SetDeadline(
					time.Now().Add(15 * time.Second),
				); err != nil {
					t.Fatal(err)
				}
			}

			check, err := repo.Create(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}

			// Include a disabled configuration in every
			// integration scenario.
			disabledCfg := cfg
			disabledCfg.Name = "Disabled integration check"
			disabledCfg.Enabled = false

			disabled, err := repo.Create(
				ctx,
				disabledCfg,
			)
			if err != nil {
				t.Fatal(err)
			}

			dialer := testProtectedDialer(t)

			if tc.deny {
				dialer.policy = DestinationPolicy{}
			}

			target := netip.AddrPortFrom(
				cfg.Address,
				cfg.Port,
			)

			var dialCalls atomic.Int32

			socketDialer := &net.Dialer{
				KeepAlive: -1,
			}

			dialer.dial = func(
				ctx context.Context,
				network string,
				address string,
			) (net.Conn, error) {
				dialCalls.Add(1)

				if tc.deny || listener == nil {
					return nil, errors.New(
						"denied destination reached socket dialer",
					)
				}

				if network != "tcp4" ||
					address != target.String() {
					return nil, errors.New(
						"unexpected integration destination",
					)
				}

				// Only the private test seam maps the
				// authorized target to a local endpoint.
				return socketDialer.DialContext(
					ctx,
					"tcp4",
					listener.Addr().String(),
				)
			}

			served := make(chan error, 1)

			var serverGroup sync.WaitGroup

			t.Cleanup(func() {
				if listener != nil {
					_ = listener.Close()
				}

				serverGroup.Wait()
			})

			startServer := func(
				config CheckConfig,
				status int,
			) {
				serverGroup.Add(1)

				go func() {
					defer serverGroup.Done()

					served <- serveSchedulerIntegrationSocket(
						listener,
						config,
						certificate,
						status,
					)
				}()
			}

			awaitServer := func() {
				t.Helper()

				select {
				case err := <-served:
					if err != nil {
						t.Fatal(err)
					}

				case <-ctx.Done():
					t.Fatal("test server did not complete")
				}
			}

			if !tc.deny {
				startServer(cfg, tc.status)
			}

			executor := &NetworkExecutor{
				dialer:   dialer,
				tlsRoots: roots,
			}

			s := newScheduler(repo, executor)

			// Accelerate reconciliation, not the
			// production check execution interval.
			s.reconcileInterval = 10 * time.Millisecond

			run := startSchedulerLifecycleRun(
				t,
				s,
				ctx,
			)

			first := awaitSchedulerIntegrationResult(
				t,
				repo,
				run,
				check,
				tc.classification,
				tc.health,
				tc.status,
			)

			expectedCalls := int32(1)
			if tc.deny {
				expectedCalls = 0
			} else {
				awaitServer()
			}

			latest := first
			expectedHistory := 1

			if tc.revise {
				updatedCfg := cfg
				updatedCfg.Path = "/unavailable"

				startServer(updatedCfg, 503)

				updated, err := repo.Update(
					ctx,
					check.ID,
					check.Revision,
					updatedCfg,
				)
				if err != nil {
					t.Fatal(err)
				}

				if updated.Revision != check.Revision+1 {
					t.Fatal("configuration revision did not advance")
				}

				latest = awaitSchedulerIntegrationResult(
					t,
					repo,
					run,
					updated,
					ResultHTTPStatusFailure,
					StateUnhealthy,
					503,
				)

				awaitServer()

				if latest.Sequence <= first.Sequence {
					t.Fatal("publication sequence did not advance")
				}

				expectedHistory++
				expectedCalls++
				check = updated
			}

			// Join the scheduler before closing SQLite.
			run.cancel()

			awaitSchedulerLifecycleExit(
				t,
				run,
				s,
				context.Canceled,
			)

			if dialCalls.Load() != expectedCalls {
				t.Fatalf(
					"expected %d connections, got %d",
					expectedCalls,
					dialCalls.Load(),
				)
			}

			status, err := repo.GetStatus(
				ctx,
				disabled.ID,
			)
			if err != nil {
				t.Fatal(err)
			}

			if status.State != StateDisabled ||
				status.LatestResult != nil {
				t.Fatal("disabled check established health")
			}

			disabledHistory, err := repo.ListResults(
				ctx,
				disabled.ID,
				HistoryQuery{},
			)
			if err != nil {
				t.Fatal(err)
			}

			if len(disabledHistory.Results) != 0 {
				t.Fatal("disabled check produced history")
			}

			// Reopen the same database directory and
			// verify durable result publication.
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			reopenedDB, err := database.Open(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopenedDB.Close()

			reopened := NewRepository(reopenedDB)

			persisted, err := reopened.GetStatus(
				ctx,
				check.ID,
			)
			if err != nil {
				t.Fatal(err)
			}

			if persisted.LatestResult == nil ||
				*persisted.LatestResult != latest {
				t.Fatal("published result did not survive reopen")
			}

			page, err := reopened.ListResults(
				ctx,
				check.ID,
				HistoryQuery{},
			)
			if err != nil {
				t.Fatal(err)
			}

			if len(page.Results) != expectedHistory ||
				page.Results[0] != latest ||
				page.NextCursor != 0 {
				t.Fatal("incorrect persisted execution history")
			}

			if tc.revise &&
				page.Results[1] != first {
				t.Fatal("previous revision history was lost")
			}
		})
	}
}
