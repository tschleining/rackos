package state

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	PendingFilename = "pending-enrollment.json"

	pendingStateVersion = 1

	maxPendingStateBytes = 256 * 1024
)

var (
	ErrPendingEnrollmentExists = errors.New(
		"pending enrollment already exists",
	)

	ErrInvalidPendingState = errors.New(
		"invalid pending enrollment state",
	)
)

type PendingDeviceInfo struct {
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	AgentVersion string `json:"agent_version"`
}

// PendingState contains everything required to resume
// an interrupted enrollment.
//
// This structure contains credentials and must never
// be included in logs or diagnostic output.
type PendingState struct {
	Version          int               `json:"version"`
	ApplianceAddress string            `json:"appliance_address"`
	CAPEM            string            `json:"ca_pem"`
	RequestID        string            `json:"request_id"`
	InvitationToken  string            `json:"invitation_token"`
	PendingToken     string            `json:"pending_token"`
	AgentToken       string            `json:"agent_token"`
	Device           PendingDeviceInfo `json:"device"`
}

// NewPending generates an enrollment identity and
// independent credentials.
//
// The returned state must be securely persisted
// before any enrollment RPC is attempted.
func NewPending(
	address string,
	caPEM string,
	invitationToken string,
	device PendingDeviceInfo,
) (PendingState, error) {
	var identifier [16]byte

	if _, err := rand.Read(identifier[:]); err != nil {
		return PendingState{}, fmt.Errorf(
			"generate enrollment request identity: %w",
			err,
		)
	}

	pendingToken, err := newPendingSecret(
		"rackos_pending_",
	)

	if err != nil {
		return PendingState{}, err
	}

	agentToken, err := newPendingSecret(
		"rackos_agent_",
	)

	if err != nil {
		return PendingState{}, err
	}

	result := PendingState{
		Version:          pendingStateVersion,
		ApplianceAddress: address,
		CAPEM:            caPEM,
		RequestID:        hex.EncodeToString(identifier[:]),
		InvitationToken:  invitationToken,
		PendingToken:     pendingToken,
		AgentToken:       agentToken,
		Device:           device,
	}

	if err := result.Validate(); err != nil {
		return PendingState{}, err
	}

	return result, nil
}

func newPendingSecret(prefix string) (string, error) {
	var secret [32]byte

	if _, err := rand.Read(secret[:]); err != nil {
		return "", fmt.Errorf(
			"generate enrollment credential: %w",
			err,
		)
	}

	return prefix +
		base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func (s PendingState) Validate() error {
	if s.Version != pendingStateVersion {
		return ErrInvalidPendingState
	}

	if !validPendingAddress(s.ApplianceAddress) {
		return ErrInvalidPendingState
	}

	if !validPendingRequestID(s.RequestID) {
		return ErrInvalidPendingState
	}

	if !validPendingSecret(
		s.InvitationToken,
		"rackos_enroll_",
	) {
		return ErrInvalidPendingState
	}

	if !validPendingSecret(
		s.PendingToken,
		"rackos_pending_",
	) {
		return ErrInvalidPendingState
	}

	if !validPendingSecret(
		s.AgentToken,
		"rackos_agent_",
	) {
		return ErrInvalidPendingState
	}

	roots := x509.NewCertPool()

	if !roots.AppendCertsFromPEM(
		[]byte(s.CAPEM),
	) {
		return ErrInvalidPendingState
	}

	if !validPendingDevice(s.Device) {
		return ErrInvalidPendingState
	}

	return nil
}

func validPendingAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)

	if err != nil || host == "" {
		return false
	}

	portNumber, err := strconv.Atoi(port)

	return err == nil &&
		portNumber >= 1 &&
		portNumber <= 65535 &&
		!strings.ContainsAny(
			host,
			"/\\?#%@ \t\r\n",
		)
}

func validPendingRequestID(id string) bool {
	if len(id) != 32 {
		return false
	}

	decoded, err := hex.DecodeString(id)

	return err == nil &&
		len(decoded) == 16 &&
		hex.EncodeToString(decoded) == id
}

func validPendingSecret(
	token string,
	prefix string,
) bool {
	encoded, ok := strings.CutPrefix(
		token, prefix,
	)

	if !ok || len(encoded) != 43 {
		return false
	}

	decoded, err := base64.RawURLEncoding.
		Strict().DecodeString(encoded)

	return err == nil &&
		len(decoded) == 32 &&
		base64.RawURLEncoding.EncodeToString(decoded) == encoded
}

func validPendingDevice(info PendingDeviceInfo) bool {
	fields := []struct {
		value string
		max   int
	}{
		{info.Hostname, 255},
		{info.OS, 64},
		{info.Architecture, 64},
		{info.AgentVersion, 64},
	}

	for _, field := range fields {
		if field.value == "" ||
			len(field.value) > field.max ||
			!utf8.ValidString(field.value) ||
			strings.TrimSpace(field.value) != field.value {
			return false
		}

		for _, character := range field.value {
			if unicode.IsControl(character) {
				return false
			}
		}
	}

	return true
}

// SavePending atomically publishes a new pending
// enrollment without replacing an existing pending
// enrollment or completed agent identity.
//
// Pending state is immutable after publication.
func SavePending(dir string, s PendingState) error {
	if err := s.Validate(); err != nil {
		return err
	}

	// Reuse the existing secure directory checks and
	// reject directories containing completed identities.
	if err := Prepare(dir); err != nil {
		return err
	}

	path := filepath.Join(dir, PendingFilename)

	_, err := os.Lstat(path)

	if err == nil {
		return ErrPendingEnrollmentExists
	}

	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return ErrInvalidPendingState
	}

	data = append(data, '\n')

	if len(data) > maxPendingStateBytes {
		return ErrInvalidPendingState
	}

	file, err := os.CreateTemp(
		dir, ".pending-enrollment-*",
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

	// Atomically publish without replacing a pending
	// enrollment created by another invocation.
	err = os.Link(file.Name(), path)

	if errors.Is(err, os.ErrExist) {
		return ErrPendingEnrollmentExists
	}

	if err != nil {
		return err
	}

	// Synchronize the directory entry after publication.
	// If synchronization fails, retain the published
	// state rather than risk losing the enrollment.
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()

	return directory.Sync()
}

// LoadPending retrieves an existing pending enrollment.
//
// Loading is allowed when completed state also exists,
// so a later recovery operation can reconcile the two
// files without modifying the completed identity.
func LoadPending(dir string) (PendingState, error) {
	if err := supportedPlatform(); err != nil {
		return PendingState{}, err
	}

	if err := checkDirectory(dir); err != nil {
		return PendingState{}, err
	}

	path := filepath.Join(dir, PendingFilename)

	info, err := os.Lstat(path)
	if err != nil {
		return PendingState{}, fmt.Errorf(
			"load pending enrollment state: %w",
			err,
		)
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 ||
		info.Size() > maxPendingStateBytes {
		return PendingState{}, ErrInvalidPendingState
	}

	file, err := os.Open(path)
	if err != nil {
		return PendingState{}, err
	}
	defer file.Close()

	openedInfo, err := file.Stat()

	if err != nil {
		return PendingState{}, err
	}

	if !os.SameFile(info, openedInfo) ||
		!openedInfo.Mode().IsRegular() ||
		openedInfo.Mode().Perm() != 0600 {
		return PendingState{}, ErrInvalidPendingState
	}

	data, err := io.ReadAll(
		io.LimitReader(
			file,
			maxPendingStateBytes+1,
		),
	)

	if err != nil {
		return PendingState{}, err
	}

	if len(data) > maxPendingStateBytes {
		return PendingState{}, ErrInvalidPendingState
	}

	var result PendingState

	decoder := json.NewDecoder(
		bytes.NewReader(data),
	)

	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&result); err != nil {
		return PendingState{}, ErrInvalidPendingState
	}

	// Reject additional JSON values or trailing
	// non-whitespace content.
	var trailing any

	if err := decoder.Decode(&trailing); err != io.EOF {
		return PendingState{}, ErrInvalidPendingState
	}

	if err := result.Validate(); err != nil {
		return PendingState{}, err
	}

	return result, nil
}
