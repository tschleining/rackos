package credentials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/tschleining/rackos/internal/appliance/pki"
)

const MaxAgentCertificateBytes = 8192

var (
	ErrCertificateConflict = errors.New(
		"agent certificate registration conflict",
	)

	ErrCertificateRenewalNotDue = errors.New(
		"agent certificate renewal is not due",
	)

	ErrCertificateStorage = errors.New(
		"agent certificate storage failed",
	)
)

type CertificateRegistration struct {
	Generation  int64
	Certificate *x509.Certificate
}

type storedCertificates struct {
	generation int64
	current    *x509.Certificate
	previous   *x509.Certificate
	csrHash    []byte
}

type CertificateRegistry struct {
	db     *sql.DB
	issuer *pki.AgentIssuer
}

func NewCertificateRegistry(
	db *sql.DB,
	issuer *pki.AgentIssuer,
) *CertificateRegistry {
	return &CertificateRegistry{
		db:     db,
		issuer: issuer,
	}
}

func (r *CertificateRegistry) available() bool {
	return r != nil &&
		r.db != nil &&
		r.issuer != nil
}

func parseStoredCertificate(
	der []byte,
) (*x509.Certificate, error) {
	if len(der) == 0 ||
		len(der) > MaxAgentCertificateBytes {
		return nil, ErrCertificateStorage
	}

	cert, err := x509.ParseCertificate(der)

	if err != nil {
		return nil, ErrCertificateStorage
	}

	return cert, nil
}

func readCertificates(
	ctx context.Context,
	tx *sql.Tx,
	deviceID string,
) (storedCertificates, error) {
	var result storedCertificates
	var currentDER []byte
	var previousDER []byte

	err := tx.QueryRowContext(ctx, `
        SELECT generation,
               current_certificate,
               previous_certificate,
               current_csr_hash
        FROM agent_certificates
        WHERE device_id = ?
    `, deviceID).Scan(
		&result.generation,
		&currentDER,
		&previousDER,
		&result.csrHash,
	)

	if err != nil {
		return storedCertificates{}, err
	}

	if result.generation <= 0 ||
		len(result.csrHash) != sha256.Size ||
		(result.generation == 1 && previousDER != nil) ||
		(result.generation > 1 && previousDER == nil) {
		return storedCertificates{}, ErrCertificateStorage
	}

	result.current, err =
		parseStoredCertificate(currentDER)

	if err != nil {
		return storedCertificates{}, err
	}

	if previousDER != nil {
		result.previous, err =
			parseStoredCertificate(previousDER)

		if err != nil ||
			bytes.Equal(currentDER, previousDER) {
			return storedCertificates{}, ErrCertificateStorage
		}
	}

	return result, nil
}

// verifyDeviceCertificate independently validates
// the certificate chain, lifetime and device identity.
func (r *CertificateRegistry) verifyDeviceCertificate(
	deviceID string,
	certificate *x509.Certificate,
) error {
	identity, err := r.issuer.Verify(certificate)

	if err != nil ||
		identity.DeviceID != deviceID {
		return ErrUnauthenticated
	}

	return nil
}

// registeredPeer identifies which registered certificate
// was presented by the authenticated TLS peer.
//
// The caller must obtain peer from the verified TLS
// connection, never from an RPC request payload.
func (r *CertificateRegistry) registeredPeer(
	deviceID string,
	stored storedCertificates,
	peer *x509.Certificate,
) (bool, error) {
	if peer == nil {
		return false, ErrUnauthenticated
	}

	switch {
	case bytes.Equal(
		peer.Raw,
		stored.current.Raw,
	):
		return true, r.verifyDeviceCertificate(
			deviceID,
			stored.current,
		)

	case stored.previous != nil &&
		bytes.Equal(
			peer.Raw,
			stored.previous.Raw,
		):
		return false, r.verifyDeviceCertificate(
			deviceID,
			stored.previous,
		)

	default:
		return false, ErrUnauthenticated
	}
}

func registration(
	stored storedCertificates,
) CertificateRegistration {
	return CertificateRegistration{
		Generation:  stored.generation,
		Certificate: stored.current,
	}
}

// withAuthorizedWrite ensures credential authorization,
// certificate registration and transaction commit
// occur within the same database transaction.
func (r *CertificateRegistry) withAuthorizedWrite(
	ctx context.Context,
	deviceID string,
	token string,
	operation func(
		*sql.Tx,
	) (CertificateRegistration, error),
) (CertificateRegistration, error) {
	if !r.available() {
		return CertificateRegistration{}, ErrCertificateStorage
	}

	tx, err := r.db.BeginTx(ctx, nil)

	if err != nil {
		return CertificateRegistration{}, err
	}
	defer tx.Rollback()

	if err := Authenticate(
		ctx,
		tx,
		deviceID,
		token,
	); err != nil {
		return CertificateRegistration{}, err
	}

	result, err := operation(tx)

	if err != nil {
		return CertificateRegistration{}, err
	}

	if err := tx.Commit(); err != nil {
		return CertificateRegistration{}, err
	}

	return result, nil
}

// Provision establishes the first certificate registration.
//
// An identical initial CSR may recover the original
// public certificate if its response was lost.
//
// Bearer-only requests cannot replace an existing key.
func (r *CertificateRegistry) Provision(
	ctx context.Context,
	deviceID string,
	token string,
	csrDER []byte,
) (CertificateRegistration, error) {
	if len(csrDER) == 0 ||
		len(csrDER) > pki.MaxAgentCSRBytes {
		return CertificateRegistration{}, pki.ErrInvalidAgentCSR
	}

	digest := sha256.Sum256(csrDER)

	return r.withAuthorizedWrite(
		ctx,
		deviceID,
		token,
		func(
			tx *sql.Tx,
		) (CertificateRegistration, error) {
			stored, err := readCertificates(
				ctx,
				tx,
				deviceID,
			)

			if err == nil {
				if stored.generation != 1 ||
					!bytes.Equal(
						stored.csrHash,
						digest[:],
					) {
					return CertificateRegistration{},
						ErrCertificateConflict
				}

				if err := r.verifyDeviceCertificate(
					deviceID,
					stored.current,
				); err != nil {
					return CertificateRegistration{}, err
				}

				return registration(stored), nil
			}

			if !errors.Is(err, sql.ErrNoRows) {
				return CertificateRegistration{}, err
			}

			cert, err := r.issuer.Issue(
				deviceID,
				csrDER,
			)

			if err != nil {
				return CertificateRegistration{}, err
			}

			if err := r.verifyDeviceCertificate(
				deviceID,
				cert,
			); err != nil {
				return CertificateRegistration{}, err
			}

			_, err = tx.ExecContext(ctx, `
                INSERT INTO agent_certificates (
                    device_id,
                    generation,
                    current_certificate,
                    current_csr_hash
                )
                VALUES (?, 1, ?, ?)
            `,
				deviceID,
				cert.Raw,
				digest[:],
			)

			if err != nil {
				return CertificateRegistration{}, err
			}

			return CertificateRegistration{
				Generation:  1,
				Certificate: cert,
			}, nil
		},
	)
}

// Renew replaces the current certificate using an
// existing registered TLS client identity.
//
// The predecessor remains usable until its original
// expiration or until another renewal replaces it.
//
// A predecessor can recover an already-issued
// replacement, but cannot initiate another rotation.
func (r *CertificateRegistry) Renew(
	ctx context.Context,
	deviceID string,
	token string,
	peer *x509.Certificate,
	csrDER []byte,
) (CertificateRegistration, error) {
	if len(csrDER) == 0 ||
		len(csrDER) > pki.MaxAgentCSRBytes {
		return CertificateRegistration{}, pki.ErrInvalidAgentCSR
	}

	digest := sha256.Sum256(csrDER)

	return r.withAuthorizedWrite(
		ctx,
		deviceID,
		token,
		func(
			tx *sql.Tx,
		) (CertificateRegistration, error) {
			stored, err := readCertificates(
				ctx,
				tx,
				deviceID,
			)

			if errors.Is(err, sql.ErrNoRows) {
				return CertificateRegistration{},
					ErrUnauthenticated
			}

			if err != nil {
				return CertificateRegistration{}, err
			}

			isCurrent, err := r.registeredPeer(
				deviceID,
				stored,
				peer,
			)

			if err != nil {
				return CertificateRegistration{}, err
			}

			// An identical CSR recovers the existing
			// certificate rather than issuing another.
			if bytes.Equal(
				stored.csrHash,
				digest[:],
			) {
				if err := r.verifyDeviceCertificate(
					deviceID,
					stored.current,
				); err != nil {
					return CertificateRegistration{}, err
				}

				return registration(stored), nil
			}

			if !isCurrent {
				return CertificateRegistration{},
					ErrCertificateConflict
			}

			now := time.Now().UTC()

			if now.Before(
				stored.current.NotAfter.Add(
					-pki.AgentCertificateRenewBefore,
				),
			) {
				return CertificateRegistration{},
					ErrCertificateRenewalNotDue
			}

			if stored.generation == math.MaxInt64 {
				return CertificateRegistration{},
					ErrCertificateStorage
			}

			cert, err := r.issuer.Issue(
				deviceID,
				csrDER,
			)

			if err != nil {
				return CertificateRegistration{}, err
			}

			if err := r.verifyDeviceCertificate(
				deviceID,
				cert,
			); err != nil {
				return CertificateRegistration{}, err
			}

			// Renewal must rotate the private key.
			// Comparing public keys is sufficient;
			// private keys never leave the agent.
			if bytes.Equal(
				cert.RawSubjectPublicKeyInfo,
				stored.current.RawSubjectPublicKeyInfo,
			) ||
				(stored.previous != nil &&
					bytes.Equal(
						cert.RawSubjectPublicKeyInfo,
						stored.previous.RawSubjectPublicKeyInfo,
					)) {
				return CertificateRegistration{},
					ErrCertificateConflict
			}

			if !cert.NotAfter.After(
				stored.current.NotAfter,
			) {
				return CertificateRegistration{},
					pki.ErrAgentCertificateIssuance
			}

			nextGeneration := stored.generation + 1

			result, err := tx.ExecContext(ctx, `
                UPDATE agent_certificates
                SET generation = ?,
                    previous_certificate = current_certificate,
                    current_certificate = ?,
                    current_csr_hash = ?
                WHERE device_id = ?
                  AND generation = ?
            `,
				nextGeneration,
				cert.Raw,
				digest[:],
				deviceID,
				stored.generation,
			)

			if err != nil {
				return CertificateRegistration{}, err
			}

			affected, err := result.RowsAffected()

			if err != nil || affected != 1 {
				return CertificateRegistration{},
					ErrCertificateStorage
			}

			return CertificateRegistration{
				Generation:  nextGeneration,
				Certificate: cert,
			}, nil
		},
	)
}

// Authenticate validates both the device bearer
// credential and its registered TLS certificate.
//
// The certificate must originate from the actual
// verified TLS peer.
//
// The caller owns the transaction and must commit
// the authorized operation before returning success.
func (r *CertificateRegistry) Authenticate(
	ctx context.Context,
	tx *sql.Tx,
	deviceID string,
	token string,
	peer *x509.Certificate,
) error {
	if !r.available() || tx == nil {
		return ErrCertificateStorage
	}

	if peer == nil {
		return ErrUnauthenticated
	}

	if err := Authenticate(
		ctx,
		tx,
		deviceID,
		token,
	); err != nil {
		return err
	}

	stored, err := readCertificates(
		ctx,
		tx,
		deviceID,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthenticated
	}

	if err != nil {
		return err
	}

	_, err = r.registeredPeer(
		deviceID,
		stored,
		peer,
	)

	return err
}
