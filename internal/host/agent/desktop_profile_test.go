//go:build unix

// They use the rig of agent_test.go, which drives stand-in CLIs that are shell scripts.

package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The agent hands the desktop app's browser profile to the fence with its own state: the app's
// browser key and its sign-in are out of reach of the file methods, as written and through
// allowOutsideHome, while the folders beside it stay readable.
func TestFilesRefuseTheDesktopAppsProfile(t *testing.T) {
	r := start(t)
	dirs := hostenv.DesktopDataDirs(r.home)
	if len(dirs) == 0 {
		t.Fatal("no desktop profile is known on this system")
	}
	for _, dir := range dirs {
		if !strings.HasPrefix(dir, r.home+string(filepath.Separator)) {
			t.Fatalf("%s is not under the test's home", dir)
		}
		must(t, os.MkdirAll(filepath.Join(dir, "storage"), 0o700))
		secret := filepath.Join(dir, "storage", "keys.sqlite")
		must(t, os.WriteFile(secret, []byte("the browser's private key"), 0o600))
		for _, allow := range []bool{false, true} {
			var rd wire.FilesReadResult
			err := r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: secret, AllowOutsideHome: &allow}, &rd)
			if err == nil || !strings.Contains(err.Error(), "no client may reach") {
				t.Fatalf("read of %s (allowOutsideHome %v): %v", secret, allow, err)
			}
			var ls wire.FilesListResult
			if err := r.host.Call(r.ctx, wire.MethodFilesList, wire.FilesListParams{Path: dir, AllowOutsideHome: &allow}, &ls); err == nil {
				t.Fatalf("list of %s (allowOutsideHome %v) was answered", dir, allow)
			}
		}
		// What sits beside it is not the profile.
		beside := filepath.Join(filepath.Dir(dir), "outpost", "attachments")
		must(t, os.MkdirAll(beside, 0o700))
		must(t, os.WriteFile(filepath.Join(beside, "shot.txt"), []byte("ok"), 0o600))
		var rd wire.FilesReadResult
		must(t, r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: filepath.Join(beside, "shot.txt")}, &rd))
	}
}
