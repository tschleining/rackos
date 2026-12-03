//go:build !linux && !darwin

package connectors

import "errors"

var errCredentialKeyPlatformUnsupported = errors.New(
	"connector credential key storage is unsupported on this platform",
)

func InitializeCredentialKey(
	dataDir string,
) (LoadedCredentialKey, error) {
	return LoadedCredentialKey{},
		errCredentialKeyPlatformUnsupported
}

func LoadCredentialKey(
	dataDir string,
) (LoadedCredentialKey, error) {
	return LoadedCredentialKey{},
		errCredentialKeyPlatformUnsupported
}
func InspectCredentialKeyStorage(
	dataDir string,
) (CredentialKeyStorageState, error) {
	return CredentialKeyStorageUnknown,
		errCredentialKeyPlatformUnsupported
}
