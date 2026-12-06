//go:build !unix

package browser

// Without a cheap liveness check every owner is assumed alive, so nothing is
// reaped on this platform.
func processAlive(int) bool { return true }

func stopOrphan(int, string) bool { return false }
