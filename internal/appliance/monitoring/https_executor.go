package monitoring

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"syscall"
)

var ErrTLSVerificationFailed = errors.New(
	"monitoring TLS certificate verification failed",
)

// establishHTTPS performs verified TLS negotiation
// over an already-authorized TCP connection.
//
// The caller retains ownership of the underlying
// connection, its deadline, and cancellation cleanup.
func (e *NetworkExecutor) establishHTTPS(
	ctx context.Context,
	raw net.Conn,
	serverName string,
) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if raw == nil {
		return nil, ErrDialInternalFailure
	}

	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: serverName,
		RootCAs:    e.tlsRoots,
		NextProtos: []string{"http/1.1"},
	}

	conn := tls.Client(
		raw,
		tlsConfig,
	)

	err := conn.HandshakeContext(ctx)

	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}

	if err != nil {
		return nil, normalizeTLSHandshakeError(err)
	}

	return conn, nil
}

// normalizeTLSHandshakeError preserves known network
// classifications and distinguishes certificate
// verification failures from local trust-store failures.
//
// Raw TLS errors and certificate information are
// never returned to monitoring callers.
func normalizeTLSHandshakeError(err error) error {
	if err == nil {
		return nil
	}

	var rootsError x509.SystemRootsError

	if errors.As(err, &rootsError) {
		return ErrDialInternalFailure
	}

	var verificationError *tls.CertificateVerificationError

	if errors.As(err, &verificationError) {
		return ErrTLSVerificationFailed
	}

	switch {
	case errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.EPIPE):

		return ErrDialNetworkFailure

	default:
		return normalizeDialError(err)
	}
}
