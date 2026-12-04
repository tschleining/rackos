package pki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	AgentCertificateLifetime    = 30 * 24 * time.Hour
	AgentCertificateRenewBefore = 7 * 24 * time.Hour

	MaxAgentCSRBytes = 4096
)

var (
	ErrInvalidAgentIdentity = errors.New(
		"invalid agent certificate identity",
	)

	ErrInvalidAgentCSR = errors.New(
		"invalid agent certificate request",
	)

	ErrAgentCertificateIssuance = errors.New(
		"agent certificate issuance failed",
	)

	ErrInvalidAgentCertificate = errors.New(
		"invalid agent certificate",
	)
)

var agentUUIDPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

type AgentIdentity struct {
	InstallationID string
	DeviceID       string
}

func (i AgentIdentity) valid() bool {
	return agentUUIDPattern.MatchString(
		i.InstallationID,
	) && agentUUIDPattern.MatchString(
		i.DeviceID,
	)
}

func (i AgentIdentity) uri() *url.URL {
	return &url.URL{
		Scheme: "rackos",
		Host:   i.InstallationID,
		Path:   "/agents/" + i.DeviceID,
	}
}

// AgentIssuer issues client authentication
// certificates using the persistent gRPC CA.
//
// Authorization to issue a certificate must be
// established by the caller independently.
type AgentIssuer struct {
	installationID string
	authority      tls.Certificate
	ca             *x509.Certificate
	clock          func() time.Time
}

// LoadAgentIssuer loads an existing authority.
// It must never initialize or replace a CA.
func LoadAgentIssuer(
	dataDir string,
	installationID string,
) (*AgentIssuer, error) {
	if !agentUUIDPattern.MatchString(
		installationID,
	) {
		return nil, ErrInvalidAgentIdentity
	}

	directory := filepath.Join(
		dataDir,
		"pki",
	)

	info, err := os.Lstat(directory)

	if err != nil ||
		!info.IsDir() ||
		info.Mode().Perm()&0077 != 0 {
		return nil, ErrAgentCertificateIssuance
	}

	authority, err := loadAuthority(
		filepath.Join(
			directory,
			privateFilename,
		),
	)

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	ca, err := x509.ParseCertificate(
		authority.Certificate[0],
	)

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	now := time.Now().UTC()

	if !ca.IsCA ||
		!ca.BasicConstraintsValid ||
		ca.KeyUsage&x509.KeyUsageCertSign == 0 ||
		ca.Subject.CommonName != "RackOS CA "+installationID ||
		ca.CheckSignatureFrom(ca) != nil ||
		now.Before(ca.NotBefore) ||
		!now.Before(ca.NotAfter) {
		return nil, ErrAgentCertificateIssuance
	}

	publicPEM, err := os.ReadFile(
		filepath.Join(directory, CAFilename),
	)

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	expectedPEM := pem.EncodeToMemory(
		&pem.Block{
			Type:  "CERTIFICATE",
			Bytes: ca.Raw,
		},
	)

	if !bytes.Equal(
		publicPEM,
		expectedPEM,
	) {
		return nil, ErrAgentCertificateIssuance
	}

	return &AgentIssuer{
		installationID: installationID,
		authority:      authority,
		ca:             ca,
		clock:          time.Now,
	}, nil
}

// parseAgentCSR accepts a signed DER certificate
// request containing an ECDSA P-256 public key.
//
// Requested identities and extensions are not
// copied into the issued certificate.
func parseAgentCSR(
	der []byte,
) (*ecdsa.PublicKey, error) {
	if len(der) == 0 ||
		len(der) > MaxAgentCSRBytes {
		return nil, ErrInvalidAgentCSR
	}

	request, err := x509.ParseCertificateRequest(
		der,
	)

	if err != nil ||
		request.CheckSignature() != nil {
		return nil, ErrInvalidAgentCSR
	}

	key, ok := request.PublicKey.(*ecdsa.PublicKey)

	if !ok ||
		key.Curve != elliptic.P256() ||
		request.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		return nil, ErrInvalidAgentCSR
	}

	// The agent does not choose its identity or
	// request certificate capabilities.
	if len(request.RawSubject) != 2 ||
		!bytes.Equal(
			request.RawSubject,
			[]byte{0x30, 0x00},
		) ||
		len(request.Extensions) != 0 ||
		len(request.Attributes) != 0 ||
		len(request.DNSNames) != 0 ||
		len(request.IPAddresses) != 0 ||
		len(request.EmailAddresses) != 0 ||
		len(request.URIs) != 0 {
		return nil, ErrInvalidAgentCSR
	}

	return key, nil
}

// Issue creates a client certificate for an
// independently authorized device identity.
//
// The returned certificate contains no private key.
func (i *AgentIssuer) Issue(
	deviceID string,
	csrDER []byte,
) (*x509.Certificate, error) {
	if i == nil ||
		i.ca == nil ||
		i.clock == nil {
		return nil, ErrAgentCertificateIssuance
	}

	identity := AgentIdentity{
		InstallationID: i.installationID,
		DeviceID:       deviceID,
	}

	if !identity.valid() {
		return nil, ErrInvalidAgentIdentity
	}

	key, err := parseAgentCSR(csrDER)

	if err != nil {
		return nil, err
	}

	now := i.clock().UTC().
		Truncate(time.Second)

	if now.Before(i.ca.NotBefore) ||
		!now.Before(i.ca.NotAfter) {
		return nil, ErrAgentCertificateIssuance
	}

	notBefore := now.Add(-5 * time.Minute)

	if notBefore.Before(i.ca.NotBefore) {
		notBefore = i.ca.NotBefore
	}

	notAfter := now.Add(
		AgentCertificateLifetime,
	)

	if notAfter.After(i.ca.NotAfter) {
		notAfter = i.ca.NotAfter
	}

	// Do not issue certificates that are already
	// inside their renewal window.
	if !notAfter.After(
		now.Add(AgentCertificateRenewBefore),
	) {
		return nil, ErrAgentCertificateIssuance
	}

	serial, err := serialNumber()

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	template := &x509.Certificate{
		SerialNumber: serial,

		NotBefore: notBefore,
		NotAfter:  notAfter,

		BasicConstraintsValid: true,
		IsCA:                  false,

		KeyUsage: x509.KeyUsageDigitalSignature,

		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageClientAuth,
		},

		URIs: []*url.URL{
			identity.uri(),
		},
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		template,
		i.ca,
		key,
		i.authority.PrivateKey,
	)

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	certificate, err := x509.ParseCertificate(
		der,
	)

	if err != nil {
		return nil, ErrAgentCertificateIssuance
	}

	return certificate, nil
}

// Identity extracts the canonical identity from a
// certificate issued for this installation.
//
// This does not replace certificate chain
// verification or persistent device authorization.
func (i *AgentIssuer) Identity(
	certificate *x509.Certificate,
) (AgentIdentity, error) {
	if i == nil ||
		certificate == nil ||
		certificate.IsCA ||
		!certificate.BasicConstraintsValid ||
		certificate.KeyUsage != x509.KeyUsageDigitalSignature ||
		len(certificate.ExtKeyUsage) != 1 ||
		certificate.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		len(certificate.UnknownExtKeyUsage) != 0 ||
		len(certificate.URIs) != 1 ||
		len(certificate.DNSNames) != 0 ||
		len(certificate.IPAddresses) != 0 ||
		len(certificate.EmailAddresses) != 0 ||
		len(certificate.UnhandledCriticalExtensions) != 0 {
		return AgentIdentity{}, ErrInvalidAgentCertificate
	}

	key, ok := certificate.PublicKey.(*ecdsa.PublicKey)

	if !ok || key.Curve != elliptic.P256() {
		return AgentIdentity{}, ErrInvalidAgentCertificate
	}

	uri := certificate.URIs[0]

	if uri == nil {
		return AgentIdentity{}, ErrInvalidAgentIdentity
	}

	const prefix = "/agents/"

	if len(uri.Path) != len(prefix)+36 ||
		uri.Path[:len(prefix)] != prefix {
		return AgentIdentity{}, ErrInvalidAgentIdentity
	}

	identity := AgentIdentity{
		InstallationID: uri.Host,
		DeviceID:       uri.Path[len(prefix):],
	}

	if !identity.valid() ||
		identity.InstallationID != i.installationID ||
		uri.String() != identity.uri().String() {
		return AgentIdentity{}, ErrInvalidAgentIdentity
	}

	return identity, nil
}

// Verify validates a certificate against the
// appliance's own CA and client identity rules.
//
// Persistent credential registration and
// revocation checks remain separate.
func (i *AgentIssuer) Verify(
	certificate *x509.Certificate,
) (AgentIdentity, error) {
	identity, err := i.Identity(certificate)

	if err != nil {
		return AgentIdentity{}, err
	}

	if i.ca == nil || i.clock == nil {
		return AgentIdentity{}, ErrInvalidAgentCertificate
	}

	roots := x509.NewCertPool()
	roots.AddCert(i.ca)

	_, err = certificate.Verify(
		x509.VerifyOptions{
			Roots:       roots,
			CurrentTime: i.clock().UTC(),

			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageClientAuth,
			},
		},
	)

	if err != nil {
		return AgentIdentity{}, ErrInvalidAgentCertificate
	}

	return identity, nil
}

// ClientAuthenticationTLS returns a server TLS
// configuration that verifies client certificates
// when presented.
//
// Enrollment remains possible without a certificate.
// Individual RPCs enforce their authentication rules.
func (i *AgentIssuer) ClientAuthenticationTLS(
	base *tls.Config,
) (*tls.Config, error) {
	if i == nil ||
		i.ca == nil ||
		base == nil {
		return nil, ErrAgentCertificateIssuance
	}

	roots := x509.NewCertPool()
	roots.AddCert(i.ca)

	config := base.Clone()

	config.ClientCAs = roots
	config.ClientAuth = tls.VerifyClientCertIfGiven
	config.SessionTicketsDisabled = true

	return config, nil
}
