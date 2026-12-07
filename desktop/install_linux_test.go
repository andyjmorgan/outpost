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

func TestInstallFormatAppImage(t *testing.T) {
	t.Setenv("APPIMAGE", "/home/me/Outpost.AppImage")
	if f := installFormat(); f != "appimage" {
		t.Errorf("installFormat = %q", f)
	}
	t.Setenv("APPIMAGE", "relative.AppImage")
	if f := installFormat(); f == "appimage" {
		t.Error("took a relative APPIMAGE")
	}
}

func TestInstallCommandQuotes(t *testing.T) {
	got := installCommand("deb", "/home/a $(x) `y`/it's.deb")
	if want := `sudo apt install '/home/a $(x) ` + "`y`" + `/it'\''s.deb'`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}
