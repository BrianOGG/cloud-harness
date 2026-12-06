// Package testenv is imported for side effects by test files. On macOS the
// default temporary directory sits behind the /var -> /private/var symlink, so
// paths from t.TempDir differ from the canonical paths reported by Git and by
// symlink resolution. Tests compare the two, so point TMPDIR at the canonical
// location before any test asks for a temporary directory.
package testenv

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func init() {
	if dir, err := filepath.EvalSymlinks(os.TempDir()); err == nil && dir != os.TempDir() {
		_ = os.Setenv("TMPDIR", dir)
	}
}

// ConfigHome points the user configuration directory at a fresh temporary
// directory on every OS and returns it. XDG_CONFIG_HOME alone only redirects
// os.UserConfigDir on Linux.
func ConfigHome(t testing.TB) string {
	t.Helper()
	base := t.TempDir()
	switch runtime.GOOS {
	case "darwin", "ios":
		home := t.TempDir()
		base = filepath.Join(home, "Library", "Application Support")
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", home)
	case "windows":
		t.Setenv("AppData", base)
	}
	t.Setenv("XDG_CONFIG_HOME", base)
	return base
}

// RequireProgramIsolation skips tests that start the Starlark worker, which is
// only enabled where kernel isolation has been verified.
func RequireProgramIsolation(t testing.TB) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("programmatic execution is disabled on " + runtime.GOOS)
	}
}
