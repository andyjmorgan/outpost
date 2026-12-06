// Package testdir makes temporary directories for tests that run programs or open sockets in
// them. On macOS t.TempDir is under /var, a symlink to /private/var: a child process or git
// reports the resolved path, and a socket under it can pass the 104-byte limit on its path.
package testdir

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// New returns a new, short, symlink-free directory, removed when the test ends.
func New(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "op")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// As t.TempDir does: on Windows a file a child just closed can be locked for a moment.
		for i := 0; ; i++ {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if i == 20 {
				t.Errorf("removing %s: %v", dir, err)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}
