//go:build unix

package hostenv

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// PrivateTempDir returns a directory under the temp directory that only this user can reach,
// for running a CLI in. It prefers the fixed name-<uid>, so the CLI sees the same folder each
// time, but takes it only when it is a real directory this user owns with no access for anyone
// else. /tmp is shared: another user who made that name first, as a directory or a link to one,
// would otherwise choose the folder (and so the project settings) a CLI runs in as this user.
// When the name is taken that way, a fresh directory with a random name is made instead.
func PrivateTempDir(name string) (string, error) {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d", name, os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err == nil || os.IsExist(err) {
		if ownedPrivateDir(dir) {
			return dir, nil
		}
	}
	return os.MkdirTemp("", name+"-")
}

// ownedPrivateDir reports whether path is a directory itself (not a link to one), owned by this
// user, that nobody else can read, write or enter. One this user owns with wider permissions is
// narrowed.
func ownedPrivateDir(path string) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return false
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || int(sys.Uid) != os.Getuid() {
		return false
	}
	if st.Mode().Perm()&0o077 != 0 {
		if os.Chmod(path, 0o700) != nil {
			return false
		}
		if st, err = os.Lstat(path); err != nil || !st.IsDir() || st.Mode().Perm()&0o077 != 0 {
			return false
		}
	}
	return true
}
