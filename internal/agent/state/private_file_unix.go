//go:build darwin || linux

package state

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// readPrivateStateFile opens and validates a private
// credential file without following symbolic links.
//
// Nonblocking mode prevents an unexpected FIFO from
// blocking the agent during state loading.
func readPrivateStateFile(
	path string,
	maxBytes int,
	exactPermissions bool,
	invalid error,
) ([]byte, error) {
	valid := func(info os.FileInfo) bool {
		if !info.Mode().IsRegular() ||
			info.Size() <= 0 ||
			info.Size() > int64(maxBytes) {
			return false
		}

		if exactPermissions {
			return info.Mode().Perm() == 0600
		}

		return info.Mode().Perm()&0077 == 0
	}

	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	if !valid(before) {
		return nil, invalid
	}

	fd, err := unix.Open(
		path,
		unix.O_RDONLY|
			unix.O_CLOEXEC|
			unix.O_NOFOLLOW|
			unix.O_NONBLOCK,
		0,
	)

	if err != nil {
		return nil, err
	}

	file := os.NewFile(uintptr(fd), path)

	if file == nil {
		_ = unix.Close(fd)

		return nil, invalid
	}

	defer file.Close()

	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !valid(opened) ||
		!os.SameFile(before, opened) {
		return nil, invalid
	}

	data, err := io.ReadAll(
		io.LimitReader(
			file,
			int64(maxBytes)+1,
		),
	)

	if err != nil {
		clear(data)

		return nil, err
	}

	if len(data) == 0 ||
		len(data) > maxBytes {
		clear(data)

		return nil, invalid
	}

	return data, nil
}
