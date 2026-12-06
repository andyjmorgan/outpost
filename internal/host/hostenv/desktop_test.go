package hostenv

import (
	"path/filepath"
	"slices"
	"testing"
)

// The desktop app's browser profile is found on each system where its window keeps it, under
// the home directory and wherever the environment moves the per-user directories.
func TestDesktopDataDirsPerSystem(t *testing.T) {
	// An absolute path on this system: on Windows that takes a drive.
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	home := filepath.Join(root, "home", "me")
	moved := filepath.Join(root, "data", "me")
	has := func(goos string, dirs []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(dirs, w) {
				t.Errorf("%s: %s is not protected (%q)", goos, w, dirs)
			}
		}
	}
	linux := desktopDataDirs("linux", home, nil, []string{"XDG_DATA_HOME=" + filepath.Join(moved, "share"), "XDG_CACHE_HOME=" + filepath.Join(moved, "cache"), "XDG_CONFIG_HOME=relative"})
	has("linux", linux,
		filepath.Join(home, ".local", "share", "outpost-desktop"), filepath.Join(home, ".cache", "outpost-desktop"),
		filepath.Join(moved, "share", "outpost-desktop"), filepath.Join(moved, "cache", "outpost-desktop"))
	if len(linux) != 4 {
		t.Errorf("linux: %q", linux)
	}
	windows := desktopDataDirs("windows", home, []string{"APPDATA=" + filepath.Join(moved, "Roaming")}, []string{"APPDATA=" + filepath.Join(moved, "Roaming")})
	has("windows", windows, filepath.Join(home, "AppData", "Roaming", "outpost-desktop.exe"), filepath.Join(moved, "Roaming", "outpost-desktop.exe"))
	if len(windows) != 2 {
		t.Errorf("windows: %q", windows)
	}
	library := filepath.Join(home, "Library")
	has("darwin", desktopDataDirs("darwin", home),
		filepath.Join(library, "WebKit", "app.agentoutpost.desktop"), filepath.Join(library, "Caches", "app.agentoutpost.desktop"),
		filepath.Join(library, "HTTPStorages", "app.agentoutpost.desktop"), filepath.Join(library, "HTTPStorages", "app.agentoutpost.desktop.binarycookies"),
		filepath.Join(library, "Cookies", "app.agentoutpost.desktop.binarycookies"), filepath.Join(library, "WebKit", "outpost-desktop"))
	// A variable that is not an absolute path names nowhere, and no home leaves only what the
	// environment says.
	for _, goos := range []string{"linux", "windows", "darwin"} {
		if dirs := desktopDataDirs(goos, "", []string{"XDG_DATA_HOME=share", "XDG_CACHE_HOME=", "APPDATA=Roaming"}); len(dirs) != 0 {
			t.Errorf("%s with no home and relative variables: %q", goos, dirs)
		}
	}
	for _, d := range DesktopDataDirs(home) {
		if !filepath.IsAbs(d) || d == home || filepath.Dir(d) == home {
			t.Errorf("%s would fence off more than the app's own storage", d)
		}
	}
}
