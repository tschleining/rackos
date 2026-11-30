//go:build darwin || linux

package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// LockEnrollment acquires an exclusive, nonblocking
// enrollment lock for the supplied state directory.
//
// The returned function releases the lock.
//
// The lock file remains on disk after release. Lock
// ownership is managed by the operating system.
func LockEnrollment(dir string) (func() error, error) {
	if err := supportedPlatform(); err != nil {
		return nil, err
	}

	if dir == "" {
		return nil, errors.New(
			"agent state directory is required",
		)
	}

	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}

	if err := checkDirectory(dir); err != nil {
		return nil, err
	}

	path := filepath.Join(
		dir, EnrollmentLockFilename,
	)

	fd, err := unix.Open(
		path,
		unix.O_RDWR|
			unix.O_CREAT|
			unix.O_CLOEXEC|
			unix.O_NOFOLLOW|
			unix.O_NONBLOCK,
		0600,
	)

	if err != nil {
		return nil, fmt.Errorf(
			"open enrollment lock: %w", err,
		)
	}

	file := os.NewFile(uintptr(fd), path)

	if file == nil {
		_ = unix.Close(fd)

		return nil, errors.New(
			"initialize enrollment lock",
		)
	}

	info, err := file.Stat()

	if err != nil {
		_ = file.Close()
		return nil, err
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 {
		_ = file.Close()

		return nil, errors.New(
			"enrollment lock must be private and regular",
		)
	}

	err = unix.Flock(
		fd,
		unix.LOCK_EX|unix.LOCK_NB,
	)

	if err != nil {
		_ = file.Close()

		if errors.Is(err, unix.EWOULDBLOCK) ||
			errors.Is(err, unix.EAGAIN) {
			return nil, ErrEnrollmentBusy
		}

		return nil, fmt.Errorf(
			"acquire enrollment lock: %w", err,
		)
	}

	// Closing the descriptor releases the operating
	// system lock. The lock file must not be removed.
	return file.Close, nil
}
