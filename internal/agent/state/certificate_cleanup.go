package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var ErrUnsafeCertificateCleanup = errors.New(
	"certificate recovery artifacts require manual inspection",
)

var certificateTemporaryPattern = regexp.MustCompile(
	`^\.agent-tls-[0-9]+$`,
)

// CleanupCertificateArtifacts removes unpublished
// certificate state files left by interrupted writes.
//
// The caller must hold the exclusive enrollment lock.
// The authoritative certificate file is never modified.
func CleanupCertificateArtifacts(
	dir string,
	enrolled State,
) error {
	if err := supportedPlatform(); err != nil {
		return err
	}

	if err := checkDirectory(dir); err != nil {
		return err
	}

	current, err := Load(dir)

	if err != nil {
		return err
	}

	if current != enrolled {
		return ErrInvalidCertificateState
	}

	_, err = LoadCertificateState(
		dir,
		enrolled,
	)

	if err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		return err
	}

	entries, err := os.ReadDir(dir)

	if err != nil {
		return err
	}

	var remove []string

	// Inspect every candidate before deleting any.
	for _, entry := range entries {
		if !certificateTemporaryPattern.MatchString(
			entry.Name(),
		) {
			continue
		}

		path := filepath.Join(
			dir,
			entry.Name(),
		)

		info, err := os.Lstat(path)

		if err != nil {
			return err
		}

		if !info.Mode().IsRegular() ||
			info.Mode().Perm() != 0600 {
			return ErrUnsafeCertificateCleanup
		}

		remove = append(remove, path)
	}

	if len(remove) == 0 {
		return nil
	}

	// Ensure the authoritative directory state
	// is durable before removing temporary files.
	if err := syncEnrollmentDirectory(dir); err != nil {
		return err
	}

	for _, path := range remove {
		if err := os.Remove(path); err != nil {
			return errors.Join(
				fmt.Errorf(
					"remove certificate recovery artifact: %w",
					err,
				),
				syncEnrollmentDirectory(dir),
			)
		}
	}

	return syncEnrollmentDirectory(dir)
}
