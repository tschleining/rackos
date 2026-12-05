package testutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"testing"

	rackosv1 "github.com/tschleining/rackos/api/proto/rackos/v1"
	"github.com/tschleining/rackos/internal/appliance/credentials"
	"github.com/tschleining/rackos/internal/appliance/pki"

	"google.golang.org/grpc"
	grpccredentials "google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

func ConfigureAgentTLS(
	t testing.TB,
	db *sql.DB,
	dir string,
	installationID string,
	base *tls.Config,
) (*tls.Config, *credentials.CertificateRegistry) {
	t.Helper()

	issuer, err := pki.LoadAgentIssuer(
		dir,
		installationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	config, err := issuer.ClientAuthenticationTLS(base)
	if err != nil {
		t.Fatal(err)
	}

	return config, credentials.NewCertificateRegistry(db, issuer)
}

// ProvisionAgentCertificate provisions through the
// actual RPC, using an independently generated key.
func ProvisionAgentCertificate(
	t testing.TB,
	ctx context.Context,
	rpc rackosv1.AgentServiceClient,
	installationID string,
	deviceID string,
	token string,
) tls.Certificate {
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

	response, err := rpc.ProvisionCertificate(
		metadata.NewOutgoingContext(
			ctx,
			metadata.Pairs(
				"authorization",
				"Bearer "+token,
			),
		),
		&rackosv1.ProvisionCertificateRequest{
			DeviceId: deviceID,
			CsrDer:   csr,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.GetGeneration() != 1 ||
		response.GetDeviceId() != deviceID ||
		response.GetInstallationId() != installationID {
		t.Fatal("incorrect certificate registration")
	}

	certificate, err := x509.ParseCertificate(
		response.GetCertificateDer(),
	)
	if err != nil {
		t.Fatal(err)
	}

	publicKey, ok := certificate.PublicKey.(*ecdsa.PublicKey)
	if !ok || !publicKey.Equal(&key.PublicKey) {
		t.Fatal("certificate does not match private key")
	}

	return tls.Certificate{
		Certificate: [][]byte{certificate.Raw},
		PrivateKey:  key,
		Leaf:        certificate,
	}
}

func AgentCertificateConnection(
	t testing.TB,
	address string,
	caPEM []byte,
	certificate tls.Certificate,
) *grpc.ClientConn {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("invalid test CA")
	}

	conn, err := grpc.NewClient(
		"passthrough:///"+address,
		grpc.WithTransportCredentials(
			grpccredentials.NewTLS(&tls.Config{
				MinVersion: tls.VersionTLS13,
				ServerName: "127.0.0.1",
				RootCAs:    roots,
				Certificates: []tls.Certificate{
					certificate,
				},
			}),
		),
		grpc.WithDisableRetry(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = conn.Close()
	})

	return conn
}

// routedAgentConnection allows existing multi-device
// regression tests to use the appropriate client's
// TLS connection without changing every test case.
//
// Unknown credentials use the fallback connection,
// allowing the server to reject them normally.
type routedAgentConnection struct {
	fallback grpc.ClientConnInterface
	byToken  map[string]*grpc.ClientConn
}

func (c *routedAgentConnection) connection(
	ctx context.Context,
) grpc.ClientConnInterface {
	md, _ := metadata.FromOutgoingContext(ctx)
	values := md.Get("authorization")

	if len(values) == 1 {
		if conn := c.byToken[values[0]]; conn != nil {
			return conn
		}
	}

	return c.fallback
}

func (c *routedAgentConnection) Invoke(
	ctx context.Context,
	method string,
	args any,
	reply any,
	opts ...grpc.CallOption,
) error {
	return c.connection(ctx).Invoke(
		ctx, method, args, reply, opts...,
	)
}

func (c *routedAgentConnection) NewStream(
	ctx context.Context,
	desc *grpc.StreamDesc,
	method string,
	opts ...grpc.CallOption,
) (grpc.ClientStream, error) {
	return c.connection(ctx).NewStream(
		ctx, desc, method, opts...,
	)
}

func RouteAgentRPCs(
	firstToken string,
	first *grpc.ClientConn,
	secondToken string,
	second *grpc.ClientConn,
) rackosv1.AgentServiceClient {
	return rackosv1.NewAgentServiceClient(
		&routedAgentConnection{
			fallback: first,
			byToken: map[string]*grpc.ClientConn{
				"Bearer " + firstToken:  first,
				"Bearer " + secondToken: second,
			},
		},
	)
}
