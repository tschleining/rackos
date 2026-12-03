//go:build linux || darwin

package connectors

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const credentialKeyTemporaryFilename = ".credential.key.new"

// InitializeCredentialKey explicitly initializes
// new appliance credential key storage.
//
// The caller must establish that initialization
// is authorized and that existing persistent
// credentials do not require a previous key.
//
// An existing key directory blocks initialization,
// even if its key file is missing.
//
// Interrupted initialization is not automatically
// retried or repaired.
func InitializeCredentialKey(
	dataDir string,
) (LoadedCredentialKey, error) {
	dataFD, err := openCredentialDataDirectory(
		dataDir,
	)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	defer unix.Close(dataFD)

	key := make([]byte, CredentialKeyBytes)

	defer clear(key)

	if _, err := rand.Read(key); err != nil {
		return LoadedCredentialKey{},
			ErrCredentialKeyInitializationFailed
	}

	loaded, err := loadCredentialKeyMaterial(key)

	if err != nil {
		return LoadedCredentialKey{},
			ErrCredentialKeyInitializationFailed
	}

	// Directory creation establishes exclusive
	// ownership of the initialization attempt.
	err = unix.Mkdirat(
		dataFD,
		CredentialKeyDirectory,
		0700,
	)

	if errors.Is(err, unix.EEXIST) {
		return LoadedCredentialKey{},
			ErrCredentialKeyInitializationBlocked
	}

	if err != nil {
		return LoadedCredentialKey{},
			ErrCredentialKeyInitializationFailed
	}

	// Preserve the newly created directory
	// before publishing key material.
	if err := unix.Fsync(dataFD); err != nil {
		return LoadedCredentialKey{},
			ErrCredentialKeyInitializationFailed
	}

	keyFD, err := openCredentialKeyDirectory(
		dataFD,
	)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	defer unix.Close(keyFD)

	if err := publishCredentialKey(
		keyFD,
		key,
	); err != nil {
		return LoadedCredentialKey{}, err
	}

	return loaded, nil
}

// LoadCredentialKey loads existing appliance
// credential key material.
//
// Loading never creates, replaces, repairs,
// or changes permissions on persistent files.
func LoadCredentialKey(
	dataDir string,
) (LoadedCredentialKey, error) {
	dataFD, err := openCredentialDataDirectory(
		dataDir,
	)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	defer unix.Close(dataFD)

	keyFD, err := openCredentialKeyDirectory(
		dataFD,
	)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	defer unix.Close(keyFD)

	key, err := readCredentialKey(keyFD)

	if err != nil {
		return LoadedCredentialKey{}, err
	}

	defer clear(key)

	return loadCredentialKeyMaterial(key)
}

// openCredentialDataDirectory opens the configured
// appliance data directory without following a
// symbolic link at its final path component.
//
// Ancestors of the operator-configured data
// directory must remain trusted.
func openCredentialDataDirectory(
	dataDir string,
) (int, error) {
	if strings.TrimSpace(dataDir) == "" {
		return -1, ErrCredentialKeyUnavailable
	}

	fd, err := unix.Open(
		filepath.Clean(dataDir),

		unix.O_RDONLY|
			unix.O_DIRECTORY|
			unix.O_NOFOLLOW|
			unix.O_CLOEXEC,

		0,
	)

	if err != nil {
		return -1, credentialKeyOpenError(err)
	}

	if err := validateCredentialDirectory(fd); err != nil {
		_ = unix.Close(fd)

		return -1, err
	}

	return fd, nil
}

// openCredentialKeyDirectory resolves the key
// directory relative to the opened data directory.
//
// Symbolic links are not followed.
func openCredentialKeyDirectory(
	dataFD int,
) (int, error) {
	fd, err := unix.Openat(
		dataFD,
		CredentialKeyDirectory,

		unix.O_RDONLY|
			unix.O_DIRECTORY|
			unix.O_NOFOLLOW|
			unix.O_CLOEXEC,

		0,
	)

	if err != nil {
		return -1, credentialKeyOpenError(err)
	}

	if err := validateCredentialDirectory(fd); err != nil {
		_ = unix.Close(fd)

		return -1, err
	}

	return fd, nil
}

func validateCredentialDirectory(fd int) error {
	var info unix.Stat_t

	if err := unix.Fstat(fd, &info); err != nil {
		return ErrCredentialKeyUnavailable
	}

	if info.Mode&unix.S_IFMT != unix.S_IFDIR ||
		info.Mode&07777 != 0700 ||
		info.Uid != uint32(os.Geteuid()) {
		return ErrCredentialKeyUnsafe
	}

	return nil
}

// publishCredentialKey writes and synchronizes
// complete key material before atomically
// publishing its final filename.
//
// Publication must never overwrite an existing
// credential key.
func publishCredentialKey(
	dirFD int,
	key []byte,
) error {
	fd, err := unix.Openat(
		dirFD,
		credentialKeyTemporaryFilename,

		unix.O_WRONLY|
			unix.O_CREAT|
			unix.O_EXCL|
			unix.O_NOFOLLOW|
			unix.O_CLOEXEC,

		0600,
	)

	if err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	file := os.NewFile(
		uintptr(fd),
		"connector credential key",
	)

	defer file.Close()

	defer unix.Unlinkat(
		dirFD,
		credentialKeyTemporaryFilename,
		0,
	)

	if err := file.Chmod(0600); err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	written, err := file.Write(key)

	if err != nil || written != len(key) {
		return ErrCredentialKeyInitializationFailed
	}

	if err := file.Sync(); err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	if err := file.Close(); err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	// Linkat publishes the completed file
	// without replacing an existing destination.
	err = unix.Linkat(
		dirFD,
		credentialKeyTemporaryFilename,

		dirFD,
		CredentialKeyFilename,

		0,
	)

	if errors.Is(err, unix.EEXIST) {
		return ErrCredentialKeyInitializationBlocked
	}

	if err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	// Remove the temporary filename before
	// synchronizing the published directory.
	err = unix.Unlinkat(
		dirFD,
		credentialKeyTemporaryFilename,
		0,
	)

	if err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	if err := unix.Fsync(dirFD); err != nil {
		return ErrCredentialKeyInitializationFailed
	}

	return nil
}

// readCredentialKey reads a strictly bounded
// regular file owned by the appliance user.
//
// Nonblocking open prevents special files
// such as FIFOs from blocking initialization
// before their file type can be verified.
func readCredentialKey(
	dirFD int,
) ([]byte, error) {
	fd, err := unix.Openat(
		dirFD,
		CredentialKeyFilename,

		unix.O_RDONLY|
			unix.O_NOFOLLOW|
			unix.O_NONBLOCK|
			unix.O_CLOEXEC,

		0,
	)

	if err != nil {
		return nil, credentialKeyOpenError(err)
	}

	file := os.NewFile(
		uintptr(fd),
		"connector credential key",
	)

	defer file.Close()

	var info unix.Stat_t

	if err := unix.Fstat(fd, &info); err != nil {
		return nil, ErrCredentialKeyUnavailable
	}

	if info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Mode&07777 != 0600 ||
		info.Uid != uint32(os.Geteuid()) ||
		info.Nlink != 1 {
		return nil, ErrCredentialKeyUnsafe
	}

	if info.Size != CredentialKeyBytes {
		return nil, ErrInvalidCredentialKey
	}

	key, err := io.ReadAll(
		io.LimitReader(
			file,
			CredentialKeyBytes+1,
		),
	)

	if err != nil {
		clear(key)

		return nil, ErrCredentialKeyUnavailable
	}

	if len(key) != CredentialKeyBytes {
		clear(key)

		return nil, ErrInvalidCredentialKey
	}

	return key, nil
}

func credentialKeyOpenError(err error) error {
	switch {
	case errors.Is(err, unix.ELOOP),
		errors.Is(err, unix.ENOTDIR):

		return ErrCredentialKeyUnsafe

	default:
		return ErrCredentialKeyUnavailable
	}
}

// InspectCredentialKeyStorage determines whether
// the designated connector secret directory exists.
//
// Only a confirmed missing directory entry is
// classified as absent.
//
// Invalid ownership, permissions, symbolic links,
// and filesystem errors must not permit initialization.
func InspectCredentialKeyStorage(
	dataDir string,
) (CredentialKeyStorageState, error) {
	dataFD, err := openCredentialDataDirectory(
		dataDir,
	)

	if err != nil {
		return CredentialKeyStorageUnknown, err
	}

	defer unix.Close(dataFD)

	var info unix.Stat_t

	err = unix.Fstatat(
		dataFD,
		CredentialKeyDirectory,
		&info,
		unix.AT_SYMLINK_NOFOLLOW,
	)

	if errors.Is(err, unix.ENOENT) {
		return CredentialKeyStorageAbsent, nil
	}

	if err != nil {
		return CredentialKeyStorageUnknown,
			ErrCredentialKeyUnavailable
	}

	if info.Mode&unix.S_IFMT != unix.S_IFDIR ||
		info.Mode&07777 != 0700 ||
		info.Uid != uint32(os.Geteuid()) {
		return CredentialKeyStorageUnknown,
			ErrCredentialKeyUnsafe
	}

	return CredentialKeyStoragePresent, nil
}
