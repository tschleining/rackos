//go:build linux || darwin

package connectors

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func testCredentialDataDirectory(
	t *testing.T,
) string {
	t.Helper()

	dir := t.TempDir()

	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	return dir
}

func testCredentialKeyPath(
	dataDir string,
) string {
	return filepath.Join(
		dataDir,
		CredentialKeyDirectory,
		CredentialKeyFilename,
	)
}

func initializeTestCredentialKey(
	t *testing.T,
	dataDir string,
) LoadedCredentialKey {
	t.Helper()

	loaded, err := InitializeCredentialKey(
		dataDir,
	)

	if err != nil {
		t.Fatal(err)
	}

	return loaded
}

func assertCredentialKeyUnavailable(
	t *testing.T,
	loaded LoadedCredentialKey,
	err error,
) {
	t.Helper()

	if err == nil {
		t.Fatal("invalid key storage was accepted")
	}

	if loaded.Cipher != nil ||
		loaded.Fingerprint != ([sha256.Size]byte{}) {
		t.Fatal("failed operation returned usable key material")
	}
}

func TestCredentialKeyInitialization(t *testing.T) {
	dataDir := testCredentialDataDirectory(t)

	loaded := initializeTestCredentialKey(
		t,
		dataDir,
	)

	if loaded.Cipher == nil ||
		loaded.Fingerprint == ([sha256.Size]byte{}) {
		t.Fatal("initialized key is unavailable")
	}

	dir := filepath.Join(
		dataDir,
		CredentialKeyDirectory,
	)

	dirInfo, err := os.Lstat(dir)

	if err != nil {
		t.Fatal(err)
	}

	if !dirInfo.IsDir() ||
		dirInfo.Mode().Perm() != 0700 {
		t.Fatal("unsafe key directory")
	}

	path := testCredentialKeyPath(dataDir)

	info, err := os.Lstat(path)

	if err != nil {
		t.Fatal(err)
	}

	if !info.Mode().IsRegular() ||
		info.Mode().Perm() != 0600 ||
		info.Size() != CredentialKeyBytes {
		t.Fatal("incorrect persistent key representation")
	}

	entries, err := os.ReadDir(dir)

	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 ||
		entries[0].Name() != CredentialKeyFilename {
		t.Fatal("unexpected temporary key material remains")
	}

	raw, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(raw)

	if sha256.Sum256(raw) != loaded.Fingerprint {
		t.Fatal("incorrect key fingerprint")
	}
}

func TestCredentialKeyRestartPersistence(t *testing.T) {
	dataDir := testCredentialDataDirectory(t)

	first := initializeTestCredentialKey(
		t,
		dataDir,
	)

	binding := testCredentialBinding()

	plaintext := []byte("synthetic credential")

	envelope, err := first.Cipher.Seal(
		binding,
		plaintext,
	)

	if err != nil {
		t.Fatal(err)
	}

	second, err := LoadCredentialKey(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if first.Fingerprint != second.Fingerprint {
		t.Fatal("key changed after loading")
	}

	decrypted, err := second.Cipher.Open(
		binding,
		envelope,
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(decrypted)

	if !bytes.Equal(decrypted, plaintext) {
		t.Fatal("persisted credential could not be decrypted")
	}
}

func TestCredentialKeyIndependentInstallations(
	t *testing.T,
) {
	first := initializeTestCredentialKey(
		t,
		testCredentialDataDirectory(t),
	)

	second := initializeTestCredentialKey(
		t,
		testCredentialDataDirectory(t),
	)

	if first.Fingerprint == second.Fingerprint {
		t.Fatal("independent installations reused key material")
	}

	binding := testCredentialBinding()

	envelope, err := first.Cipher.Seal(
		binding,
		[]byte("synthetic credential"),
	)

	if err != nil {
		t.Fatal(err)
	}

	plaintext, err := second.Cipher.Open(
		binding,
		envelope,
	)

	if plaintext != nil ||
		!errors.Is(err, ErrCredentialDecryptionFailed) {
		t.Fatal("different appliance key accepted")
	}
}

func TestCredentialKeyLoadDoesNotInitialize(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(
		t,
		loaded,
		err,
	)

	if !errors.Is(err, ErrCredentialKeyUnavailable) {
		t.Fatal("incorrect missing key classification")
	}

	entries, err := os.ReadDir(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("loading unexpectedly created files")
	}
}

func TestCredentialKeyInitializationNeverOverwrites(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	first := initializeTestCredentialKey(
		t,
		dataDir,
	)

	second, err := InitializeCredentialKey(
		dataDir,
	)

	assertCredentialKeyUnavailable(
		t,
		second,
		err,
	)

	if !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("existing key initialization was not blocked")
	}

	loaded, err := LoadCredentialKey(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if loaded.Fingerprint != first.Fingerprint {
		t.Fatal("existing key material was replaced")
	}
}

func TestCredentialKeyMissingFileNotRecreated(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(
		t,
		dataDir,
	)

	path := testCredentialKeyPath(dataDir)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(err, ErrCredentialKeyUnavailable) {
		t.Fatal("missing key was not classified correctly")
	}

	loaded, err = InitializeCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("missing key permitted reinitialization")
	}

	if _, err := os.Lstat(path); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatal("missing credential key was recreated")
	}
}

func TestCredentialKeyInterruptedInitialization(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	dir := filepath.Join(
		dataDir,
		CredentialKeyDirectory,
	)

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}

	temporary := filepath.Join(
		dir,
		credentialKeyTemporaryFilename,
	)

	if err := os.WriteFile(
		temporary,
		[]byte("incomplete fixture"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	loaded, err = InitializeCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(
		err,
		ErrCredentialKeyInitializationBlocked,
	) {
		t.Fatal("interrupted initialization was not blocked")
	}

	stored, err := os.ReadFile(temporary)

	if err != nil {
		t.Fatal(err)
	}

	if string(stored) != "incomplete fixture" {
		t.Fatal("interrupted key storage was modified")
	}
}

func TestCredentialKeyUnsafePermissions(
	t *testing.T,
) {
	tests := []struct {
		name   string
		target string
		mode   os.FileMode
	}{
		{"public data directory", "data", 0755},
		{"group writable data directory", "data", 0770},
		{"public key directory", "directory", 0755},
		{"group readable key directory", "directory", 0750},
		{"public key", "key", 0644},
		{"group readable key", "key", 0640},
		{"writable key", "key", 0666},
		{"executable key", "key", 0700},
		{"unexpected restricted key", "key", 0400},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := testCredentialDataDirectory(t)

			initializeTestCredentialKey(
				t,
				dataDir,
			)

			var target string

			switch tt.target {
			case "data":
				target = dataDir

			case "directory":
				target = filepath.Join(
					dataDir,
					CredentialKeyDirectory,
				)

			case "key":
				target = testCredentialKeyPath(
					dataDir,
				)
			}

			if err := os.Chmod(
				target,
				tt.mode,
			); err != nil {
				t.Fatal(err)
			}

			loaded, err := LoadCredentialKey(
				dataDir,
			)

			assertCredentialKeyUnavailable(
				t,
				loaded,
				err,
			)

			if !errors.Is(err, ErrCredentialKeyUnsafe) {
				t.Fatal("unsafe permissions not classified")
			}

			info, err := os.Lstat(target)

			if err != nil {
				t.Fatal(err)
			}

			if info.Mode().Perm() != tt.mode {
				t.Fatal("loading silently modified permissions")
			}
		})
	}
}

func TestCredentialKeyRejectsUnsafeDataDirectory(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	if err := os.Chmod(
		dataDir,
		0755,
	); err != nil {
		t.Fatal(err)
	}

	loaded, err := InitializeCredentialKey(
		dataDir,
	)

	assertCredentialKeyUnavailable(
		t,
		loaded,
		err,
	)

	if !errors.Is(err, ErrCredentialKeyUnsafe) {
		t.Fatal("unsafe initialization directory accepted")
	}

	entries, err := os.ReadDir(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatal("unsafe initialization created files")
	}
}

func TestCredentialKeyRejectsDataDirectorySymlink(
	t *testing.T,
) {
	realDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, realDir)

	alias := filepath.Join(
		t.TempDir(),
		"data-alias",
	)

	if err := os.Symlink(
		realDir,
		alias,
	); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(alias)

	assertCredentialKeyUnavailable(t, loaded, err)

	loaded, err = InitializeCredentialKey(alias)

	assertCredentialKeyUnavailable(t, loaded, err)
}

func TestCredentialKeyRejectsDirectorySymlink(
	t *testing.T,
) {
	original := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, original)

	dataDir := testCredentialDataDirectory(t)

	target := filepath.Join(
		original,
		CredentialKeyDirectory,
	)

	link := filepath.Join(
		dataDir,
		CredentialKeyDirectory,
	)

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	loaded, err = InitializeCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)
}

func TestCredentialKeyRejectsFileSymlink(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, dataDir)

	path := testCredentialKeyPath(dataDir)

	original := filepath.Join(
		t.TempDir(),
		"original.key",
	)

	if err := os.Rename(path, original); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(original, path); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(err, ErrCredentialKeyUnsafe) {
		t.Fatal("key symlink not classified as unsafe")
	}
}

func TestCredentialKeyRejectsHardLinks(t *testing.T) {
	dataDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, dataDir)

	path := testCredentialKeyPath(dataDir)

	alias := filepath.Join(
		filepath.Dir(path),
		"additional.key",
	)

	if err := os.Link(path, alias); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(err, ErrCredentialKeyUnsafe) {
		t.Fatal("multiply linked key was accepted")
	}
}

func TestCredentialKeyRejectsNonregularFile(
	t *testing.T,
) {
	tests := []struct {
		name   string
		create func(string) error
	}{
		{
			"directory",
			func(path string) error {
				return os.Mkdir(path, 0700)
			},
		},
		{
			"FIFO",
			func(path string) error {
				return unix.Mkfifo(path, 0600)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := testCredentialDataDirectory(t)

			initializeTestCredentialKey(t, dataDir)

			path := testCredentialKeyPath(dataDir)

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			if err := tt.create(path); err != nil {
				t.Fatal(err)
			}

			loaded, err := LoadCredentialKey(dataDir)

			assertCredentialKeyUnavailable(
				t,
				loaded,
				err,
			)

			if !errors.Is(err, ErrCredentialKeyUnsafe) {
				t.Fatal("nonregular key was accepted")
			}
		})
	}
}

func TestCredentialKeyRejectsCorruptedLength(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, dataDir)

	path := testCredentialKeyPath(dataDir)

	for _, length := range []int{
		0,
		1,
		CredentialKeyBytes - 1,
		CredentialKeyBytes + 1,
		4096,
	} {
		if err := os.WriteFile(
			path,
			bytes.Repeat([]byte{0x42}, length),
			0600,
		); err != nil {
			t.Fatal(err)
		}

		loaded, err := LoadCredentialKey(dataDir)

		assertCredentialKeyUnavailable(
			t,
			loaded,
			err,
		)

		if !errors.Is(err, ErrInvalidCredentialKey) {
			t.Fatalf(
				"invalid key length %d accepted",
				length,
			)
		}
	}
}

func TestCredentialKeyRejectsAllZeroMaterial(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	initializeTestCredentialKey(t, dataDir)

	if err := os.WriteFile(
		testCredentialKeyPath(dataDir),
		make([]byte, CredentialKeyBytes),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)

	if !errors.Is(err, ErrInvalidCredentialKey) {
		t.Fatal("all-zero key was accepted")
	}
}

func TestCredentialKeyFingerprintDetectsReplacement(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	first := initializeTestCredentialKey(
		t,
		dataDir,
	)

	path := testCredentialKeyPath(dataDir)

	key, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(key)

	key[0] ^= 0x01

	if err := os.WriteFile(
		path,
		key,
		0600,
	); err != nil {
		t.Fatal(err)
	}

	replacement, err := LoadCredentialKey(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if replacement.Fingerprint == first.Fingerprint {
		t.Fatal("modified key retained original fingerprint")
	}
}

func TestCredentialKeyConcurrentInitialization(
	t *testing.T,
) {
	dataDir := testCredentialDataDirectory(t)

	const attempts = 8

	type outcome struct {
		loaded LoadedCredentialKey
		err    error
	}

	results := make(chan outcome, attempts)

	var workers sync.WaitGroup

	start := make(chan struct{})

	for index := 0; index < attempts; index++ {
		workers.Add(1)

		go func() {
			defer workers.Done()

			<-start

			loaded, err :=
				InitializeCredentialKey(dataDir)

			results <- outcome{
				loaded: loaded,
				err:    err,
			}
		}()
	}

	close(start)

	workers.Wait()

	close(results)

	successes := 0
	blocked := 0

	var expected [sha256.Size]byte

	for result := range results {
		switch {
		case result.err == nil:
			successes++

			expected = result.loaded.Fingerprint

		case errors.Is(
			result.err,
			ErrCredentialKeyInitializationBlocked,
		):
			blocked++

			if result.loaded.Cipher != nil {
				t.Fatal("blocked initialization returned cipher")
			}

		default:
			t.Fatalf(
				"unexpected initialization failure: %v",
				result.err,
			)
		}
	}

	if successes != 1 ||
		blocked != attempts-1 {
		t.Fatal("initialization was not exclusive")
	}

	loaded, err := LoadCredentialKey(dataDir)

	if err != nil {
		t.Fatal(err)
	}

	if loaded.Fingerprint != expected {
		t.Fatal("concurrent initialization replaced key")
	}
}

func TestCredentialKeyMissingDataDirectory(
	t *testing.T,
) {
	path := filepath.Join(
		t.TempDir(),
		"nonexistent-data",
	)

	loaded, err := LoadCredentialKey(path)

	assertCredentialKeyUnavailable(t, loaded, err)

	loaded, err = InitializeCredentialKey(path)

	assertCredentialKeyUnavailable(t, loaded, err)

	if _, err := os.Lstat(path); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatal("key lifecycle created appliance data directory")
	}
}

func TestCredentialKeyErrorSanitization(
	t *testing.T,
) {
	const marker = "synthetic-sensitive-path"

	path := filepath.Join(
		t.TempDir(),
		marker,
	)

	loaded, err := LoadCredentialKey(path)

	assertCredentialKeyUnavailable(t, loaded, err)

	if strings.Contains(err.Error(), marker) {
		t.Fatal("filesystem diagnostic exposed supplied path")
	}
}
func TestCredentialKeyStorageInspection(t *testing.T) {
	dataDir := testCredentialDataDirectory(t)

	state, err := InspectCredentialKeyStorage(dataDir)

	if err != nil ||
		state != CredentialKeyStorageAbsent {
		t.Fatal("missing secret directory was not detected")
	}

	initializeTestCredentialKey(t, dataDir)

	state, err = InspectCredentialKeyStorage(dataDir)

	if err != nil ||
		state != CredentialKeyStoragePresent {
		t.Fatal("existing secret directory was not detected")
	}

	if err := os.Remove(
		testCredentialKeyPath(dataDir),
	); err != nil {
		t.Fatal(err)
	}

	state, err = InspectCredentialKeyStorage(dataDir)

	if err != nil ||
		state != CredentialKeyStoragePresent {
		t.Fatal("missing key was mistaken for absent storage")
	}

	metadata := testCredentialKeyMetadata(t)

	action, err := PlanCredentialKeyStartup(
		&metadata,
		0,
		state,
	)

	if err != nil ||
		action != CredentialKeyActionLoadRequired {
		t.Fatal("existing key metadata permitted initialization")
	}

	loaded, err := LoadCredentialKey(dataDir)

	assertCredentialKeyUnavailable(t, loaded, err)
}

func TestCredentialKeyStorageInspectionRejectsUnsafeDirectory(
	t *testing.T,
) {
	tests := []struct {
		name   string
		create func(string) error
	}{
		{
			"symbolic link",
			func(path string) error {
				return os.Symlink(
					filepath.Join(
						filepath.Dir(path),
						"missing-target",
					),
					path,
				)
			},
		},
		{
			"regular file",
			func(path string) error {
				return os.WriteFile(
					path,
					[]byte("synthetic fixture"),
					0600,
				)
			},
		},
		{
			"unsafe permissions",
			func(path string) error {
				if err := os.Mkdir(path, 0700); err != nil {
					return err
				}

				return os.Chmod(path, 0755)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := testCredentialDataDirectory(t)

			path := filepath.Join(
				dataDir,
				CredentialKeyDirectory,
			)

			if err := tt.create(path); err != nil {
				t.Fatal(err)
			}

			state, err :=
				InspectCredentialKeyStorage(dataDir)

			if state != CredentialKeyStorageUnknown ||
				!errors.Is(err, ErrCredentialKeyUnsafe) {
				t.Fatal(
					"unsafe key directory was not rejected",
				)
			}
		})
	}
}

func TestCredentialKeyStorageInspectionMissingDataDirectory(
	t *testing.T,
) {
	dataDir := filepath.Join(
		t.TempDir(),
		"missing-data",
	)

	state, err := InspectCredentialKeyStorage(dataDir)

	if state != CredentialKeyStorageUnknown ||
		!errors.Is(err, ErrCredentialKeyUnavailable) {
		t.Fatal(
			"missing appliance data directory permitted initialization",
		)
	}
}
