package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/config"
	"github.com/tschleining/rackos/internal/appliance/database"
	"github.com/tschleining/rackos/internal/appliance/pki"
)

func TestDaemonRejectsDisabledManagementTLS(
	t *testing.T,
) {
	cfg := config.Default()

	cfg.DataDir = t.TempDir()
	cfg.HTTPAddr = "127.0.0.1:0"
	cfg.GRPCAddr = "127.0.0.1:0"

	cfg.ManagementTLS = false

	logger := slog.New(
		slog.NewTextHandler(
			io.Discard,
			nil,
		),
	)

	err := run(
		context.Background(),
		cfg,
		logger,
	)

	if !errors.Is(
		err,
		config.ErrManagementTLSRequired,
	) {
		t.Fatalf(
			"expected mandatory HTTPS error, got %v",
			err,
		)
	}

	// Configuration validation must occur
	// before creating persistent state.
	paths := []string{
		filepath.Join(
			cfg.DataDir,
			database.Filename,
		),

		filepath.Join(
			cfg.DataDir,
			pki.ManagementDirectory,
		),
	}

	for _, path := range paths {
		_, err := os.Stat(path)

		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf(
				"insecure configuration created persistent state: %s",
				path,
			)
		}
	}
}

func TestDaemonMandatoryManagementHTTPS(
	t *testing.T,
) {
	cfg := config.Default()

	cfg.DataDir = t.TempDir()

	seedDaemonAdministrator(
		t,
		cfg.DataDir,
	)

	// Use operating-system-assigned ports.
	cfg.HTTPAddr = "127.0.0.1:0"
	cfg.GRPCAddr = "127.0.0.1:0"

	t.Setenv(
		"RACKOS_GRPC_TLS_NAMES",
		"127.0.0.1",
	)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)

	addresses := make(chan string, 1)

	// Reuse the synchronized daemon log
	// callback from the existing retention
	// lifecycle tests.
	output := &retentionTestLogWriter{
		onWrite: func(line string) {
			if !strings.Contains(
				line,
				"Management server listening",
			) {
				return
			}

			for _, field := range strings.Fields(line) {
				address, found := strings.CutPrefix(
					field,
					"address=",
				)

				if !found {
					continue
				}

				select {
				case addresses <- address:
				default:
				}

				return
			}
		},
	}

	logger := slog.New(
		slog.NewTextHandler(
			output,
			nil,
		),
	)

	done := make(chan struct{})

	var runErr error

	go func() {
		defer close(done)

		runErr = run(
			ctx,
			cfg,
			logger,
		)
	}()

	// Always stop the daemon and wait for
	// its workers and database to close.
	defer func() {
		cancel()
		<-done

		if runErr != nil {
			t.Errorf(
				"daemon failed: %v",
				runErr,
			)
		}
	}()

	var address string

	select {
	case address = <-addresses:

	case <-done:
		t.Fatalf(
			"daemon exited before management startup: %v",
			runErr,
		)

	case <-ctx.Done():
		t.Fatal(
			"timed out waiting for management startup",
		)
	}

	// Trust only this isolated appliance's
	// generated management certificate authority.
	caPEM, err := os.ReadFile(
		pki.ManagementCAPath(cfg.DataDir),
	)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal(
			"invalid management CA certificate",
		)
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs: roots,

			MinVersion: tls.VersionTLS13,
		},
	}

	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
	}

	// Verify real HTTPS requests using the
	// appliance-generated certificate chain.
	for _, path := range []string{
		"/healthz",
		"/readyz",
		"/api/v1/version",
	} {
		request, err := http.NewRequestWithContext(
			ctx,
			http.MethodGet,
			"https://"+address+path,
			nil,
		)
		if err != nil {
			t.Fatal(err)
		}

		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}

		_, readErr := io.Copy(
			io.Discard,
			response.Body,
		)

		response.Body.Close()

		if readErr != nil {
			t.Fatal(readErr)
		}

		if response.StatusCode != http.StatusOK {
			t.Fatalf(
				"%s: expected HTTP 200, got %d",
				path,
				response.StatusCode,
			)
		}

		if response.TLS == nil {
			t.Fatal(
				"management response was not encrypted",
			)
		}

		if response.TLS.Version != tls.VersionTLS13 {
			t.Fatal(
				"management connection did not negotiate TLS 1.3",
			)
		}

		if len(response.TLS.VerifiedChains) == 0 {
			t.Fatal(
				"management certificate was not verified",
			)
		}
	}

	t.Run("rejects plaintext management", func(t *testing.T) {
		plaintextTransport := &http.Transport{}

		defer plaintextTransport.CloseIdleConnections()

		plaintextClient := &http.Client{
			Transport: plaintextTransport,
			Timeout:   5 * time.Second,

			CheckRedirect: func(
				_ *http.Request,
				_ []*http.Request,
			) error {
				return http.ErrUseLastResponse
			},
		}

		response, err := plaintextClient.Get(
			"http://" + address + "/healthz",
		)

		if err != nil {
			// A rejected connection is also
			// an acceptable failure mode.
			return
		}

		defer response.Body.Close()

		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf(
				"unexpected plaintext management response: %d",
				response.StatusCode,
			)
		}
	})

	t.Run("rejects untrusted certificates", func(t *testing.T) {
		untrustedTransport := &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: x509.NewCertPool(),

				MinVersion: tls.VersionTLS13,
			},
		}

		defer untrustedTransport.CloseIdleConnections()

		untrustedClient := &http.Client{
			Transport: untrustedTransport,
			Timeout:   5 * time.Second,
		}

		response, err := untrustedClient.Get(
			"https://" + address + "/healthz",
		)

		if response != nil {
			response.Body.Close()
		}

		if err == nil {
			t.Fatal(
				"untrusted management certificate accepted",
			)
		}

		var authorityError x509.UnknownAuthorityError

		if !errors.As(err, &authorityError) {
			t.Fatalf(
				"expected certificate authority verification failure, got %v",
				err,
			)
		}
	})

	t.Run("rejects TLS 1.2", func(t *testing.T) {
		legacyTransport := &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: roots,

				MinVersion: tls.VersionTLS12,
				MaxVersion: tls.VersionTLS12,
			},
		}

		defer legacyTransport.CloseIdleConnections()

		legacyClient := &http.Client{
			Transport: legacyTransport,
			Timeout:   5 * time.Second,
		}

		response, err := legacyClient.Get(
			"https://" + address + "/healthz",
		)

		if response != nil {
			response.Body.Close()
		}

		if err == nil {
			t.Fatal(
				"management server accepted TLS 1.2",
			)
		}
	})
}
