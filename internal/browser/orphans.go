package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// pidFileName records "<chromium pid> <owner pid>" in a session directory.
const pidFileName = "chromium.pid"

func writePIDFile(sessionDir string, chromiumPID int) error {
	return os.WriteFile(filepath.Join(sessionDir, pidFileName), fmt.Appendf(nil, "%d %d\n", chromiumPID, os.Getpid()), 0o600)
}

// ReapOrphans removes what a killed harness left under baseDir: Chromium
// processes it could not stop, and their non-persistent session directories.
// Only Linux ties the browser's life to its parent, so elsewhere a SIGKILLed
// serve leaves both behind. Sessions owned by a live process are left alone,
// because several servers can share one base directory.
func ReapOrphans(baseDir string) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		sessionDir := filepath.Join(baseDir, entry.Name())
		raw, err := os.ReadFile(filepath.Join(sessionDir, pidFileName))
		if err != nil {
			// No record: a session from an older version, or not a session.
			continue
		}
		fields := strings.Fields(string(raw))
		if len(fields) != 2 {
			continue
		}
		chromiumPID, err1 := strconv.Atoi(fields[0])
		ownerPID, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil || chromiumPID <= 1 || ownerPID <= 1 || ownerPID == os.Getpid() || processAlive(ownerPID) {
			continue
		}
		// The PID may have been reused; only a process started on this
		// session's profile is ours to stop.
		if !stopOrphan(chromiumPID, "--user-data-dir="+filepath.Join(sessionDir, "profile")) {
			continue
		}
		_ = os.RemoveAll(sessionDir)
	}
}
