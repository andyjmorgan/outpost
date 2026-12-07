package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceFile(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(t.TempDir(), "new"), filepath.Join(dir, "Outpost.AppImage")
	os.WriteFile(src, []byte("new"), 0o644)
	os.WriteFile(dst, []byte("old"), 0o755)
	if err := replaceFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	fi, _ := os.Stat(dst)
	if string(got) != "new" || fi.Mode().Perm() != 0o755 {
		t.Errorf("%q %v", got, fi.Mode())
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

func TestAppImage(t *testing.T) {
	env := func(img, dir string) func(string) string {
		return func(k string) string { return map[string]string{"APPIMAGE": img, "APPDIR": dir}[k] }
	}
	own := env("/home/me/Outpost-v0.1.1-linux-x86_64.AppImage", "/tmp/.mount_Outpo1")
	if !appImage("/tmp/.mount_Outpo1/usr/bin/outpost-desktop", own) {
		t.Error("its own AppImage not seen")
	}
	// Started by another AppImage: the variables are that one's.
	if appImage("/usr/bin/outpost-desktop", env("/home/me/Other.AppImage", "/tmp/.mount_Other")) {
		t.Error("took another AppImage's APPIMAGE")
	}
	if appImage("/tmp/.mount_Outpo1/usr/bin/outpost-desktop", env("/home/me/Outpost.AppImage", "")) {
		t.Error("took APPIMAGE with no APPDIR")
	}
	if appImage("/tmp/.mount_Outpo1/usr/bin/outpost-desktop", env("relative.AppImage", "/tmp/.mount_Outpo1")) {
		t.Error("took a relative APPIMAGE")
	}
	if appImage("/tmp/.mount_Outpo10/usr/bin/outpost-desktop", own) {
		t.Error("took a sibling of APPDIR")
	}
}

func TestInstallCommandQuotes(t *testing.T) {
	got := installCommand("deb", "/home/a $(x) `y`/it's.deb")
	if want := `sudo apt install '/home/a $(x) ` + "`y`" + `/it'\''s.deb'`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}
