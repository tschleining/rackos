//go:build !darwin && !linux

package state

// LockEnrollment rejects enrollment on platforms where
// secure agent state storage is not yet supported.
func LockEnrollment(_ string) (func() error, error) {
	return nil, supportedPlatform()
}
