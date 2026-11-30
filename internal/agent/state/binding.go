package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	EnrollmentBindingFilename = "enrollment-binding.json"

	enrollmentBindingVersion = 1

	maxEnrollmentBindingBytes = 4096
)

var (
	ErrInvalidEnrollmentBinding = errors.New(
		"invalid enrollment identity binding",
	)

	ErrEnrollmentBindingConflict = errors.New(
		"appliance enrollment identity or deadline conflicts with saved binding",
	)
)

// EnrollmentBinding records the first accepted
// appliance identity and enrollment deadline.
//
// It contains no enrollment credentials.
//
// Once published, a binding must never be replaced
// with a different identity or expiration deadline.
type EnrollmentBinding struct {
	Version         int    `json:"version"`
	RequestID       string `json:"request_id"`
	InstallationID  string `json:"installation_id"`
	ExpiresAtMillis int64  `json:"expires_at_millis"`
}

func NewEnrollmentBinding(
	requestID string,
	installationID string,
	expiresAtMillis int64,
) (EnrollmentBinding, error) {
	binding := EnrollmentBinding{
		Version:         enrollmentBindingVersion,
		RequestID:       requestID,
		InstallationID:  installationID,
		ExpiresAtMillis: expiresAtMillis,
	}

	if err := binding.Validate(); err != nil {
		return EnrollmentBinding{}, err
	}

	return binding, nil
}

func (b EnrollmentBinding) Validate() error {
	if b.Version != enrollmentBindingVersion ||
		!validPendingRequestID(b.RequestID) {
		return ErrInvalidEnrollmentBinding
	}

	if b.InstallationID == "" ||
		len(b.InstallationID) > 128 ||
		!utf8.ValidString(b.InstallationID) ||
		strings.TrimSpace(b.InstallationID) != b.InstallationID {
		return ErrInvalidEnrollmentBinding
	}

	for _, character := range b.InstallationID {
		if unicode.IsControl(character) {
			return ErrInvalidEnrollmentBinding
		}
	}

	// Match the positive timestamp requirement
	// and upper bound of protobuf Timestamp.
	const maxTimestampMillis int64 = 253402300799999

	if b.ExpiresAtMillis <= 0 ||
		b.ExpiresAtMillis > maxTimestampMillis {
		return ErrInvalidEnrollmentBinding
	}

	return nil
}

// LoadEnrollmentBinding retrieves a binding associated
// with the expected pending enrollment request.
//
// Missing files preserve os.ErrNotExist so older
// pending enrollments can be recovered.
func LoadEnrollmentBinding(
	dir string,
	requestID string,
) (EnrollmentBinding, error) {
	if err := supportedPlatform(); err != nil {
		return EnrollmentBinding{}, err
	}

	if !validPendingRequestID(requestID) {
		return EnrollmentBinding{},
			ErrInvalidEnrollmentBinding
	}

	binding, err := loadEnrollmentBinding(dir)
	if err != nil {
		return EnrollmentBinding{}, err
	}

	if binding.RequestID != requestID {
		return EnrollmentBinding{},
			ErrEnrollmentBindingConflict
	}

	return binding, nil
}

// loadEnrollmentBinding validates the stored binding
// independently of a pending request. It is also used
// to reconcile interrupted recovery-file cleanup.
func loadEnrollmentBinding(
	dir string,
) (EnrollmentBinding, error) {
	if err := supportedPlatform(); err != nil {
		return EnrollmentBinding{}, err
	}

	if err := checkDirectory(dir); err != nil {
		return EnrollmentBinding{}, err
	}

	data, err := readPrivateStateFile(
		filepath.Join(dir, EnrollmentBindingFilename),
		maxEnrollmentBindingBytes,
		true,
		ErrInvalidEnrollmentBinding,
	)

	if err != nil {
		return EnrollmentBinding{}, fmt.Errorf(
			"load enrollment identity binding: %w",
			err,
		)
	}

	var binding EnrollmentBinding

	decoder := json.NewDecoder(
		bytes.NewReader(data),
	)

	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&binding); err != nil {
		return EnrollmentBinding{},
			ErrInvalidEnrollmentBinding
	}

	var trailing any

	if err := decoder.Decode(&trailing); err != io.EOF {
		return EnrollmentBinding{},
			ErrInvalidEnrollmentBinding
	}

	if err := binding.Validate(); err != nil {
		return EnrollmentBinding{}, err
	}

	return binding, nil
}

// SaveEnrollmentBinding atomically publishes an
// immutable enrollment identity binding.
//
// Identical retries are allowed. Conflicting bindings
// are rejected and the original file is preserved.
//
// The caller must hold the exclusive enrollment lock.
func SaveEnrollmentBinding(
	dir string,
	binding EnrollmentBinding,
) error {
	if err := binding.Validate(); err != nil {
		return err
	}

	// A binding must correspond to an existing
	// locally persisted pending enrollment.
	pending, err := LoadPending(dir)
	if err != nil {
		return err
	}

	if pending.RequestID != binding.RequestID {
		return ErrEnrollmentBindingConflict
	}

	existing, err := LoadEnrollmentBinding(
		dir,
		binding.RequestID,
	)

	switch {
	case err == nil:
		if existing != binding {
			return ErrEnrollmentBindingConflict
		}

		// Retry directory synchronization in case
		// the original publication was interrupted.
		return syncEnrollmentDirectory(dir)

	case errors.Is(err, os.ErrNotExist):
		// No binding has been published yet.

	default:
		return err
	}

	data, err := json.MarshalIndent(
		binding,
		"",
		"  ",
	)
	if err != nil {
		return ErrInvalidEnrollmentBinding
	}

	data = append(data, '\n')

	if len(data) > maxEnrollmentBindingBytes {
		return ErrInvalidEnrollmentBinding
	}

	file, err := os.CreateTemp(
		dir,
		".enrollment-binding-*",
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

	path := filepath.Join(
		dir,
		EnrollmentBindingFilename,
	)

	// Publish without replacing any existing file.
	if err := os.Link(file.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrEnrollmentBindingConflict
		}

		return err
	}

	return syncEnrollmentDirectory(dir)
}
