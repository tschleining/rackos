package state

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	CertificateFilename = "agent-tls.json"

	CertificateRenewBefore = 7 * 24 * time.Hour

	maxCertificateStateBytes = 64 * 1024
	maxPrivateKeyBytes       = 4096
	maxCSRBytes              = 4096
	maxCertificateBytes      = 8192
)

var ErrInvalidCertificateState = errors.New(
	"invalid agent certificate state",
)

var certificateIdentityPattern = regexp.MustCompile(
	`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
)

type CertificateRequest struct {
	PrivateKeyDER []byte `json:"private_key_der"`
	CSRDER        []byte `json:"csr_der"`
}

type ClientCertificate struct {
	Generation     int64  `json:"generation"`
	PrivateKeyDER  []byte `json:"private_key_der"`
	CertificateDER []byte `json:"certificate_der"`
}

type CertificateState struct {
	InstallationID string `json:"installation_id"`
	DeviceID       string `json:"device_id"`

	Current *ClientCertificate  `json:"current"`
	Pending *CertificateRequest `json:"pending"`
}

func NewCertificateRequest() (*CertificateRequest, error) {
	key, err := ecdsa.GenerateKey(
		elliptic.P256(),
		rand.Reader,
	)

	if err != nil {
		return nil, err
	}

	privateDER, err := x509.MarshalPKCS8PrivateKey(
		key,
	)

	if err != nil {
		return nil, err
	}

	csr, err := x509.CreateCertificateRequest(
		rand.Reader,
		&x509.CertificateRequest{},
		key,
	)

	if err != nil {
		clear(privateDER)

		return nil, err
	}

	return &CertificateRequest{
		PrivateKeyDER: privateDER,
		CSRDER:        csr,
	}, nil
}

func parseCertificatePrivateKey(
	der []byte,
) (*ecdsa.PrivateKey, error) {
	if len(der) == 0 ||
		len(der) > maxPrivateKeyBytes {
		return nil, ErrInvalidCertificateState
	}

	parsed, err := x509.ParsePKCS8PrivateKey(
		der,
	)

	if err != nil {
		return nil, ErrInvalidCertificateState
	}

	key, ok := parsed.(*ecdsa.PrivateKey)

	if !ok || key.Curve != elliptic.P256() {
		return nil, ErrInvalidCertificateState
	}

	return key, nil
}

func (r *CertificateRequest) validate() error {
	if r == nil ||
		len(r.CSRDER) == 0 ||
		len(r.CSRDER) > maxCSRBytes {
		return ErrInvalidCertificateState
	}

	key, err := parseCertificatePrivateKey(
		r.PrivateKeyDER,
	)

	if err != nil {
		return err
	}

	csr, err := x509.ParseCertificateRequest(
		r.CSRDER,
	)

	if err != nil ||
		csr.CheckSignature() != nil {
		return ErrInvalidCertificateState
	}

	publicKey, ok :=
		csr.PublicKey.(*ecdsa.PublicKey)

	if !ok ||
		!publicKey.Equal(&key.PublicKey) ||
		csr.SignatureAlgorithm != x509.ECDSAWithSHA256 ||
		!bytes.Equal(
			csr.RawSubject,
			[]byte{0x30, 0x00},
		) ||
		len(csr.Extensions) != 0 ||
		len(csr.Attributes) != 0 {
		return ErrInvalidCertificateState
	}

	return nil
}

func (c *ClientCertificate) parse() (
	*x509.Certificate,
	*ecdsa.PrivateKey,
	error,
) {
	if c == nil ||
		c.Generation <= 0 ||
		len(c.CertificateDER) == 0 ||
		len(c.CertificateDER) > maxCertificateBytes {
		return nil, nil, ErrInvalidCertificateState
	}

	key, err := parseCertificatePrivateKey(
		c.PrivateKeyDER,
	)

	if err != nil {
		return nil, nil, err
	}

	certificate, err := x509.ParseCertificate(
		c.CertificateDER,
	)

	if err != nil {
		return nil, nil, ErrInvalidCertificateState
	}

	publicKey, ok :=
		certificate.PublicKey.(*ecdsa.PublicKey)

	if !ok || !publicKey.Equal(&key.PublicKey) {
		return nil, nil, ErrInvalidCertificateState
	}

	return certificate, key, nil
}

// verifyIdentity validates the certificate's key,
// intended usage, appliance identity and CA signature.
//
// Time validation is performed separately, allowing
// expired credentials to remain identifiable on disk.
func (c *ClientCertificate) verifyIdentity(
	enrolled State,
) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certificate, key, err := c.parse()

	if err != nil {
		return nil, nil, err
	}

	expected := (&url.URL{
		Scheme: "rackos",
		Host:   enrolled.InstallationID,
		Path:   "/agents/" + enrolled.DeviceID,
	}).String()

	if certificate.IsCA ||
		!certificate.BasicConstraintsValid ||
		certificate.KeyUsage != x509.KeyUsageDigitalSignature ||
		len(certificate.ExtKeyUsage) != 1 ||
		certificate.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		len(certificate.UnknownExtKeyUsage) != 0 ||
		len(certificate.URIs) != 1 ||
		certificate.URIs[0] == nil ||
		certificate.URIs[0].String() != expected ||
		len(certificate.DNSNames) != 0 ||
		len(certificate.IPAddresses) != 0 ||
		len(certificate.EmailAddresses) != 0 ||
		len(certificate.UnhandledCriticalExtensions) != 0 ||
		!certificate.NotAfter.After(
			certificate.NotBefore,
		) {
		return nil, nil, ErrInvalidCertificateState
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(
		[]byte(enrolled.CAPEM),
	) {
		return nil, nil, ErrInvalidCertificateState
	}

	_, err = certificate.Verify(
		x509.VerifyOptions{
			Roots: roots,

			CurrentTime: certificate.NotBefore.Add(
				time.Second,
			),

			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageClientAuth,
			},
		},
	)

	if err != nil {
		return nil, nil, ErrInvalidCertificateState
	}

	return certificate, key, nil
}

func (c *ClientCertificate) TLSCertificate(
	enrolled State,
	now time.Time,
) (tls.Certificate, error) {
	certificate, key, err := c.verifyIdentity(
		enrolled,
	)

	if err != nil {
		return tls.Certificate{}, err
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(
		[]byte(enrolled.CAPEM),
	) {
		return tls.Certificate{},
			ErrInvalidCertificateState
	}

	_, err = certificate.Verify(
		x509.VerifyOptions{
			Roots:       roots,
			CurrentTime: now.UTC(),

			KeyUsages: []x509.ExtKeyUsage{
				x509.ExtKeyUsageClientAuth,
			},
		},
	)

	if err != nil ||
		!now.Before(certificate.NotAfter) {
		return tls.Certificate{},
			ErrInvalidCertificateState
	}

	return tls.Certificate{
		Certificate: [][]byte{
			bytes.Clone(certificate.Raw),
		},
		PrivateKey: key,
		Leaf:       certificate,
	}, nil
}

func (s CertificateState) Validate(
	enrolled State,
) error {
	if !certificateIdentityPattern.MatchString(
		s.InstallationID,
	) ||
		!certificateIdentityPattern.MatchString(
			s.DeviceID,
		) ||
		s.InstallationID != enrolled.InstallationID ||
		s.DeviceID != enrolled.DeviceID ||
		(s.Current == nil && s.Pending == nil) {
		return ErrInvalidCertificateState
	}

	if s.Current != nil {
		if _, _, err := s.Current.verifyIdentity(
			enrolled,
		); err != nil {
			return err
		}
	}

	if s.Pending != nil {
		if err := s.Pending.validate(); err != nil {
			return err
		}

		if s.Current != nil &&
			bytes.Equal(
				s.Current.PrivateKeyDER,
				s.Pending.PrivateKeyDER,
			) {
			return ErrInvalidCertificateState
		}
	}

	return nil
}

func LoadCertificateState(
	dir string,
	enrolled State,
) (CertificateState, error) {
	if err := supportedPlatform(); err != nil {
		return CertificateState{}, err
	}

	if err := checkDirectory(dir); err != nil {
		return CertificateState{}, err
	}

	data, err := readPrivateStateFile(
		filepath.Join(dir, CertificateFilename),
		maxCertificateStateBytes,
		true,
		ErrInvalidCertificateState,
	)

	if err != nil {
		return CertificateState{}, err
	}

	defer clear(data)

	decoder := json.NewDecoder(
		bytes.NewReader(data),
	)

	decoder.DisallowUnknownFields()

	var saved CertificateState

	if err := decoder.Decode(&saved); err != nil {
		return CertificateState{},
			ErrInvalidCertificateState
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		return CertificateState{},
			ErrInvalidCertificateState
	}

	if err := saved.Validate(enrolled); err != nil {
		return CertificateState{}, err
	}

	return saved, nil
}

// SaveCertificateState atomically publishes the
// complete credential state.
//
// The caller must hold LockEnrollment throughout
// loading, modification and publication.
func SaveCertificateState(
	dir string,
	enrolled State,
	saved CertificateState,
) error {
	if err := supportedPlatform(); err != nil {
		return err
	}

	if err := checkDirectory(dir); err != nil {
		return err
	}

	if err := saved.Validate(enrolled); err != nil {
		return err
	}

	// Never overwrite an unreadable, malformed
	// or insecure existing certificate state.
	_, err := LoadCertificateState(
		dir,
		enrolled,
	)

	if err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		return err
	}

	data, err := json.MarshalIndent(
		saved,
		"",
		"  ",
	)

	if err != nil {
		return ErrInvalidCertificateState
	}

	data = append(data, '\n')
	defer clear(data)

	if len(data) > maxCertificateStateBytes {
		return ErrInvalidCertificateState
	}

	file, err := os.CreateTemp(
		dir,
		".agent-tls-*",
	)

	if err != nil {
		return err
	}

	defer os.Remove(file.Name())
	defer file.Close()

	if err := file.Chmod(0600); err != nil {
		return err
	}

	if _, err := file.Write(data); err != nil {
		return err
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	if err := os.Rename(
		file.Name(),
		filepath.Join(dir, CertificateFilename),
	); err != nil {
		return err
	}

	return syncEnrollmentDirectory(dir)
}
