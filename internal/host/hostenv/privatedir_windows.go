//go:build windows

package hostenv

import (
	"os"
	"path/filepath"
)

// PrivateTempDir returns a directory under the temp directory for running a CLI in. On Windows
// the temp directory is the user's own, so the fixed name is theirs.
func PrivateTempDir(name string) (string, error) {
	dir := filepath.Join(os.TempDir(), name)
	return dir, os.MkdirAll(dir, 0o700)
}
