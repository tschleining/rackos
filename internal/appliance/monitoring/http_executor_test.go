package monitoring

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func testHTTPExecutionCheck(t *testing.T) Check {
	t.Helper()

	check := testTCPExecutionCheck(t)

	check.Config.Type = TypeHTTP
	check.Config.Port = 8080
	check.Config.Path = "/api/health"

	return check
}

type httpWireObservation struct {
	request  *http.Request
	readErr  error
	writeErr error
	closeErr error
}

func runHTTPWireTest(
	t *testing.T,
	response string,
) (ExecutionResult, httpWireObservation) {
	t.Helper()

	check := testHTTPExecutionCheck(t)
	dialer := testProtectedDialer(t)

	local, remote := net.Pipe()

	defer local.Close()
	defer remote.Close()

	if err := remote.SetDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32

	dialer.dial = func(
		ctx context.Context,
		network string,
		address string,
	) (net.Conn, error) {
		calls.Add(1)

		if network != "tcp4" ||
			address != "192.168.1.10:8080" {
			return nil, errors.New(
				"unexpected HTTP dial destination",
			)
		}

		return local, nil
	}

	observed := make(chan httpWireObservation, 1)

	go func() {
		var observation httpWireObservation

		defer func() {
			observed <- observation
		}()

		observation.request, observation.readErr =
			http.ReadRequest(
				bufio.NewReader(remote),
			)

		if observation.readErr != nil {
			return
		}

		_, observation.writeErr = io.WriteString(
			remote,
			response,
		)

		if observation.writeErr != nil {
			return
		}

		// Observe whether the client closes the
		// connection after receiving its response.
		var buffer [1]byte

		n, err := remote.Read(buffer[:])

		if n != 0 {
			observation.closeErr = errors.New(
				"unexpected additional request data",
			)
			return
		}

		observation.closeErr = err
	}()

	executor := &NetworkExecutor{
		dialer: dialer,
	}

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	observation := <-observed

	if observation.readErr != nil {
		t.Fatal(observation.readErr)
	}

	if calls.Load() != 1 {
		t.Fatal("incorrect HTTP connection attempt count")
	}

	if err := result.validateForCheck(check); err != nil {
		t.Fatal(err)
	}

	return result, observation
}

func TestHTTPExecutorStatusClassifications(t *testing.T) {
	tests := []struct {
		name           string
		statusLine     string
		status         int
		classification ResultClassification
	}{
		{
			"success",
			"200 OK",
			200,
			ResultSuccess,
		},
		{
			"no content",
			"204 No Content",
			204,
			ResultSuccess,
		},
		{
			"redirect",
			"302 Found",
			302,
			ResultHTTPStatusFailure,
		},
		{
			"unauthorized",
			"401 Unauthorized",
			401,
			ResultHTTPStatusFailure,
		},
		{
			"not found",
			"404 Not Found",
			404,
			ResultHTTPStatusFailure,
		},
		{
			"unavailable",
			"503 Service Unavailable",
			503,
			ResultHTTPStatusFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := "HTTP/1.1 " +
				tc.statusLine + "\r\n" +
				"Content-Length: 0\r\n" +
				"Connection: close\r\n\r\n"

			result, observed := runHTTPWireTest(
				t, response,
			)

			if result.Classification != tc.classification ||
				result.HTTPStatus != tc.status {
				t.Fatalf(
					"incorrect HTTP result: %+v",
					result,
				)
			}

			if observed.writeErr != nil {
				t.Fatal(observed.writeErr)
			}

			if !errors.Is(observed.closeErr, io.EOF) {
				t.Fatalf(
					"HTTP connection was not closed: %v",
					observed.closeErr,
				)
			}
		})
	}
}

func TestHTTPExecutorIgnoresEnvironmentProxy(t *testing.T) {
	t.Setenv(
		"HTTP_PROXY",
		"http://127.0.0.1:9999",
	)

	t.Setenv(
		"http_proxy",
		"http://127.0.0.1:9999",
	)

	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	result, observed := runHTTPWireTest(
		t,
		"HTTP/1.1 200 OK\r\n"+
			"Content-Length: 0\r\n"+
			"Connection: close\r\n\r\n",
	)

	if result.Classification != ResultSuccess {
		t.Fatal("proxy environment interfered with HTTP check")
	}

	request := observed.request

	if request.Method != http.MethodGet {
		t.Fatal("incorrect HTTP request method")
	}

	if request.Host != "192.168.1.10:8080" {
		t.Fatal("incorrect HTTP authority")
	}

	if request.RequestURI != "/api/health" {
		t.Fatal("request was not origin-relative")
	}

	if request.ContentLength != 0 ||
		len(request.TransferEncoding) != 0 {
		t.Fatal("unexpected HTTP request body")
	}

	for _, header := range []string{
		"Authorization",
		"Proxy-Authorization",
		"Cookie",
		"Accept-Encoding",
	} {
		if request.Header.Get(header) != "" {
			t.Fatalf(
				"unexpected request header: %s",
				header,
			)
		}
	}

	if request.Header.Get("User-Agent") != "RackOS" {
		t.Fatal("incorrect monitoring user agent")
	}
}

func TestHTTPExecutorNeverFollowsRedirects(t *testing.T) {
	destinations := []string{
		"http://192.168.1.10:8080/other",
		"http://192.168.2.10/",
		"http://127.0.0.1/",
		"http://169.254.169.254/",
		"http://8.8.8.8/",
		"https://example.com/",
		"/another-path",
		"http://[invalid",
	}

	for _, destination := range destinations {
		t.Run(destination, func(t *testing.T) {
			response := "HTTP/1.1 302 Found\r\n" +
				"Location: " + destination + "\r\n" +
				"Content-Length: 0\r\n" +
				"Connection: close\r\n\r\n"

			result, observed := runHTTPWireTest(
				t, response,
			)

			if result.Classification !=
				ResultHTTPStatusFailure ||
				result.HTTPStatus != 302 {
				t.Fatal("redirect was not evaluated directly")
			}

			if observed.writeErr != nil ||
				!errors.Is(observed.closeErr, io.EOF) {
				t.Fatal("redirect connection was not closed")
			}
		})
	}
}

func TestHTTPExecutorDoesNotConsumeResponseBody(
	t *testing.T,
) {
	// The server advertises a large body but never
	// supplies it. Receiving the successful response
	// headers must be sufficient to complete the check.
	result, observed := runHTTPWireTest(
		t,
		"HTTP/1.1 200 OK\r\n"+
			"Content-Length: 1000000\r\n"+
			"Connection: close\r\n\r\n",
	)

	if result.Classification != ResultSuccess ||
		result.HTTPStatus != 200 {
		t.Fatal("HTTP executor waited for response body")
	}

	if observed.writeErr != nil ||
		!errors.Is(observed.closeErr, io.EOF) {
		t.Fatal("unconsumed response connection was not closed")
	}

	if result.Duration >= MinTimeout {
		t.Fatal("HTTP response body delayed execution")
	}
}

func TestHTTPExecutorRejectsOversizedHeaders(
	t *testing.T,
) {
	response := "HTTP/1.1 200 OK\r\n" +
		"X-Oversized: " +
		strings.Repeat(
			"x",
			MaxHTTPResponseHeaderBytes+1024,
		) +
		"\r\nContent-Length: 0\r\n\r\n"

	result, _ := runHTTPWireTest(
		t, response,
	)

	if result.Classification != ResultInternalFailure ||
		result.HTTPStatus != 0 {
		t.Fatalf(
			"oversized headers produced incorrect result: %+v",
			result,
		)
	}
}

func TestHTTPExecutorPolicyDenied(t *testing.T) {
	check := testHTTPExecutionCheck(t)

	executor := NewNetworkExecutor(
		DestinationPolicy{},
	)

	result, err := executor.Execute(
		context.Background(),
		check,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Classification != ResultPolicyDenied ||
		result.HTTPStatus != 0 {
		t.Fatal("HTTP transport lost destination denial")
	}
}

func TestHTTPExecutorConnectionFailures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want ResultClassification
	}{
		{
			"refused",
			syscall.ECONNREFUSED,
			ResultConnectionRefused,
		},
		{
			"timeout",
			syscall.ETIMEDOUT,
			ResultTimeout,
		},
		{
			"unreachable",
			syscall.ENETUNREACH,
			ResultNetworkFailure,
		},
		{
			"local resource exhaustion",
			syscall.EAGAIN,
			ResultInternalFailure,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testHTTPExecutionCheck(t)
			dialer := testProtectedDialer(t)

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				return nil, tc.err
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				context.Background(),
				check,
			)

			if err != nil {
				t.Fatal(err)
			}

			if result.Classification != tc.want ||
				result.HTTPStatus != 0 {
				t.Fatalf(
					"expected %s, got %s",
					tc.want,
					result.Classification,
				)
			}
		})
	}
}

func TestHTTPTransportPinsDestination(t *testing.T) {
	for _, secure := range []bool{false, true} {
		name := "http"

		if secure {
			name = "https"
		}

		t.Run(name, func(t *testing.T) {
			local, remote := net.Pipe()

			defer local.Close()
			defer remote.Close()

			target := netip.MustParseAddrPort(
				"192.168.1.10:8080",
			)

			ctx := context.Background()

			transport := newHTTPTransport(
				target,
				local,
				secure,
			)

			defer transport.CloseIdleConnections()

			allowed := transport.DialContext
			denied := transport.DialTLSContext

			if secure {
				allowed = transport.DialTLSContext
				denied = transport.DialContext
			}

			tests := []struct {
				network string
				address string
			}{
				{"tcp", "192.168.1.10:443"},
				{"tcp", "192.168.1.11:8080"},
				{"tcp", "localhost:8080"},
				{"tcp", "127.0.0.1:8080"},
				{"tcp6", target.String()},
				{"udp", target.String()},
			}

			for _, tc := range tests {
				conn, err := allowed(
					ctx,
					tc.network,
					tc.address,
				)

				if conn != nil ||
					!errors.Is(err, ErrDestinationDenied) {
					t.Fatal("transport accepted alternate destination")
				}
			}

			// The incorrect protocol callback must
			// not be able to claim the connection.
			conn, err := denied(
				ctx,
				"tcp",
				target.String(),
			)

			if conn != nil ||
				!errors.Is(err, ErrDestinationDenied) {
				t.Fatal("transport permitted protocol fallback")
			}

			// A canceled callback cannot consume
			// the available connection.
			canceled, cancel := context.WithCancel(ctx)
			cancel()

			conn, err = allowed(
				canceled,
				"tcp",
				target.String(),
			)

			if conn != nil ||
				!errors.Is(err, context.Canceled) {
				t.Fatal("canceled callback claimed connection")
			}

			// The correct callback can claim the
			// existing connection exactly once.
			conn, err = allowed(
				ctx,
				"tcp",
				target.String(),
			)

			if err != nil || conn != local {
				t.Fatal("authorized connection was not returned")
			}

			conn, err = allowed(
				ctx,
				"tcp",
				target.String(),
			)

			if conn != nil ||
				!errors.Is(err, ErrDialInternalFailure) {
				t.Fatal("transport permitted repeated connection claim")
			}
		})
	}
}
func TestHTTPExecutorResponseDeadline(t *testing.T) {
	tests := []struct {
		name         string
		cancelParent bool
	}{
		{"configured timeout", false},
		{"parent cancellation", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			check := testHTTPExecutionCheck(t)
			check.Config.Timeout = MinTimeout

			dialer := testProtectedDialer(t)

			local, remote := net.Pipe()

			defer local.Close()
			defer remote.Close()

			ctx, cancel := context.WithCancel(
				context.Background(),
			)

			defer cancel()

			if err := remote.SetDeadline(
				time.Now().Add(3 * time.Second),
			); err != nil {
				t.Fatal(err)
			}

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				return local, nil
			}

			received := make(chan error, 1)

			go func() {
				_, err := http.ReadRequest(
					bufio.NewReader(remote),
				)

				if err == nil && tc.cancelParent {
					cancel()
				}

				received <- err

				// Intentionally do not send response
				// headers or any response body.
			}()

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				ctx, check,
			)

			if readErr := <-received; readErr != nil {
				t.Fatal(readErr)
			}

			if tc.cancelParent {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf(
						"incorrect cancellation: %v",
						err,
					)
				}

				if result != (ExecutionResult{}) {
					t.Fatal("cancellation returned a result")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}

				if result.Classification != ResultTimeout ||
					result.HTTPStatus != 0 {
					t.Fatal("stalled response did not time out")
				}

				if result.Duration <
					MinTimeout-time.Millisecond {
					t.Fatal("execution timed out prematurely")
				}
			}

			assertDialerConnectionClosed(t, remote)
		})
	}
}
func TestHTTPExecutorAuthorizationDeadline(t *testing.T) {
	for _, kind := range []CheckType{
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			check := testHTTPExecutionCheck(t)
			check.Config.Type = kind
			check.Config.Timeout = MinTimeout

			dialer := testProtectedDialer(t)

			var authorizationFinished atomic.Bool
			var dialCalls atomic.Int32

			dialer.loadInterfaces = func() (
				[]netip.Prefix,
				error,
			) {
				// Simulate slow local interface
				// enumeration beyond the deadline.
				time.Sleep(
					MinTimeout + 100*time.Millisecond,
				)

				authorizationFinished.Store(true)

				return []netip.Prefix{
					netip.MustParsePrefix("192.168.1.5/24"),
				}, nil
			}

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				dialCalls.Add(1)

				return nil, syscall.ECONNREFUSED
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				context.Background(),
				check,
			)

			if err != nil {
				t.Fatal(err)
			}

			if !authorizationFinished.Load() {
				t.Fatal("executor returned before authorization completed")
			}

			if dialCalls.Load() != 0 {
				t.Fatal("expired authorization permitted connection")
			}

			if result.Classification != ResultInternalFailure ||
				result.HTTPStatus != 0 {
				t.Fatalf(
					"local authorization delay misclassified: %+v",
					result,
				)
			}
		})
	}
}

func TestHTTPExecutorAuthorizationCancellation(t *testing.T) {
	for _, kind := range []CheckType{
		TypeHTTP,
		TypeHTTPS,
	} {
		t.Run(string(kind), func(t *testing.T) {
			check := testHTTPExecutionCheck(t)
			check.Config.Type = kind

			dialer := testProtectedDialer(t)

			ctx, cancel := context.WithCancel(
				context.Background(),
			)

			defer cancel()

			var authorizationFinished atomic.Bool
			var dialCalls atomic.Int32

			dialer.loadInterfaces = func() (
				[]netip.Prefix,
				error,
			) {
				cancel()

				authorizationFinished.Store(true)

				return []netip.Prefix{
					netip.MustParsePrefix("192.168.1.5/24"),
				}, nil
			}

			dialer.dial = func(
				context.Context,
				string,
				string,
			) (net.Conn, error) {
				dialCalls.Add(1)

				return nil, syscall.ECONNREFUSED
			}

			executor := &NetworkExecutor{
				dialer: dialer,
			}

			result, err := executor.Execute(
				ctx,
				check,
			)

			if !errors.Is(err, context.Canceled) {
				t.Fatalf(
					"incorrect cancellation error: %v",
					err,
				)
			}

			if result != (ExecutionResult{}) {
				t.Fatal("canceled authorization returned a result")
			}

			if !authorizationFinished.Load() {
				t.Fatal("authorization remained outstanding")
			}

			if dialCalls.Load() != 0 {
				t.Fatal("canceled authorization attempted connection")
			}
		})
	}
}
func TestHTTPExecutorClosesProtocolUpgrade(t *testing.T) {
	result, observed := runHTTPWireTest(
		t,
		"HTTP/1.1 101 Switching Protocols\r\n"+
			"Connection: Upgrade\r\n"+
			"Upgrade: websocket\r\n\r\n",
	)

	if result.Classification != ResultHTTPStatusFailure ||
		result.HTTPStatus != 101 {
		t.Fatalf(
			"unexpected protocol upgrade result: %+v",
			result,
		)
	}

	if observed.writeErr != nil {
		t.Fatal(observed.writeErr)
	}

	if !errors.Is(observed.closeErr, io.EOF) {
		t.Fatalf(
			"upgraded connection was not closed: %v",
			observed.closeErr,
		)
	}
}
