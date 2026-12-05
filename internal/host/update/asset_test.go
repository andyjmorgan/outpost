package update

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestAssetName(t *testing.T) {
	for _, c := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "outpost-host-linux-amd64"},
		{"darwin", "arm64", "outpost-host-darwin-arm64"},
		{"windows", "amd64", "outpost-host-windows-amd64.exe"},
		{"windows", "arm64", "outpost-host-windows-arm64.exe"},
	} {
		if got := AssetName(c.goos, c.goarch); got != c.want {
			t.Errorf("AssetName(%s, %s) = %s, want %s", c.goos, c.goarch, got, c.want)
		}
	}
}

func TestPrevPath(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "outpost-host.prev")
	if got := PrevPath(filepath.Join(dir, "outpost-host")); got != want {
		t.Errorf("PrevPath = %s, want %s", got, want)
	}
	exe := filepath.Join(dir, "outpost-host.exe")
	want = exe + ".prev"
	if runtime.GOOS == "windows" {
		// Still a name Windows will run.
		want = filepath.Join(dir, "outpost-host.prev.exe")
	}
	if got := PrevPath(exe); got != want {
		t.Errorf("PrevPath(%s) = %s, want %s", exe, got, want)
	}
}
