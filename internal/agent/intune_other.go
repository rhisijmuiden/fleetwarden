//go:build !windows

package agent

// Enrollment in Intune and the MDM state exist on Windows only.
func newPlatformIntuneBackend() IntuneBackend { return nil }
