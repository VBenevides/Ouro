//go:build !unix

package git

// Without a portable liveness check, recovery preserves every owned mirror.
func processAlive(int) bool { return true }
