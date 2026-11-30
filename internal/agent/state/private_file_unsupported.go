//go:build !darwin && !linux

package state

func readPrivateStateFile(
	_ string,
	_ int,
	_ bool,
	_ error,
) ([]byte, error) {
	return nil, supportedPlatform()
}
