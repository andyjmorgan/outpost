//go:build unix

// They resolve Unix absolute paths such as /etc/passwd.

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestResolve(t *testing.T) {
	home := t.TempDir()
	f := New(home)
	outsideDir := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(home, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(home, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "in"), filepath.Join(home, "in-link")); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path  string
		allow bool
		want  string
		ok    bool
	}{
		{"~", false, home, true},
		{"~/a/b", false, filepath.Join(home, "a/b"), true},
		{"rel/x", false, filepath.Join(home, "rel/x"), true},
		{filepath.Join(home, "x/../y"), false, filepath.Join(home, "y"), true},
		{"../escape", false, "", false},
		{"/etc/passwd", false, "", false},
		{"/etc/passwd", true, "/etc/passwd", true},
		{"out/file", false, "", false},
		{"out/new/deeper", false, "", false},
		{"in-link/new-file", false, filepath.Join(home, "in-link/new-file"), true},
		{"", false, "", false},
	}
	for _, c := range cases {
		got, err := f.Resolve(c.path, c.allow)
		if c.ok != (err == nil) || (c.ok && got != c.want) {
			t.Errorf("Resolve(%q, %v) = %q, %v; want %q ok=%v", c.path, c.allow, got, err, c.want, c.ok)
		}
	}
}

// The agent's state directory is refused as written, through a symlink, and with
// allowOutside, and a path that encloses it is reported by Encloses.
func TestProtectRefusesTheStateDirectory(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".config", "outpost-host")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, filepath.Join(home, "sneaky")); err != nil {
		t.Fatal(err)
	}
	f := New(home).Protect(state)
	for _, c := range []struct {
		path  string
		allow bool
	}{
		{"~/.config/outpost-host", false},
		{"~/.config/outpost-host/noise.json", false},
		{state + "/peers.json", true},
		{"sneaky/noise.json", false},
		{filepath.Join(home, "sneaky", "peers.json"), true},
		{"~/.config/outpost-host/new/dir/file", false},
		{"~/.config/x/../outpost-host/peers.json", false},
	} {
		_, err := f.Resolve(c.path, c.allow)
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != codeForbidden {
			t.Errorf("Resolve(%q, %v) = %v; want refused", c.path, c.allow, err)
		}
	}
	for _, ok := range []string{"~/.config", "~/.config/other", "~/notes.txt", "~/.config/outpost-host-other/x"} {
		if _, err := f.Resolve(ok, false); err != nil {
			t.Errorf("Resolve(%q) = %v; want allowed", ok, err)
		}
	}
	for _, p := range []string{home, filepath.Join(home, ".config"), state} {
		if err := f.Encloses(p); err == nil {
			t.Errorf("Encloses(%q) = nil; want refused", p)
		}
	}
	if err := f.Encloses(filepath.Join(home, "notes")); err != nil {
		t.Errorf("Encloses(notes) = %v", err)
	}
	// An unprotected fence is unchanged.
	if _, err := New(home).Resolve("~/.config/outpost-host/noise.json", false); err != nil {
		t.Errorf("unprotected: %v", err)
	}
}

// Several directories can be protected, most of which need not exist: one made after the fence
// was built is refused all the same, and so is one that has since come to be reached by
// another name, which only comparing the directories themselves can tell.
func TestProtectCoversDirectoriesMadeLater(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, ".local", "share", "outpost-desktop")
	moved := filepath.Join(home, "data", "outpost-desktop") // data is a symlink, made later
	f := New(home).Protect(filepath.Join(home, ".config", "outpost-host"), profile, filepath.Join(home, "never", "made"), "").Protect(moved)
	refused := func(p string, allow bool) {
		t.Helper()
		_, err := f.Resolve(p, allow)
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != codeForbidden {
			t.Errorf("Resolve(%q, %v) = %v; want refused", p, allow, err)
		}
	}
	refused(filepath.Join(profile, "storage", "keys"), false)
	if err := os.MkdirAll(filepath.Join(profile, "storage"), 0o700); err != nil {
		t.Fatal(err)
	}
	refused(filepath.Join(profile, "storage", "keys"), true)
	refused("~/.local/share/outpost-desktop", false)

	real := filepath.Join(home, "disk2", "outpost-desktop")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "disk2"), filepath.Join(home, "data")); err != nil {
		t.Fatal(err)
	}
	refused(filepath.Join(moved, "storage"), false)
	refused(filepath.Join(real, "storage"), false)
	refused(real, true)
	if err := f.Encloses(filepath.Join(home, "disk2")); err == nil {
		t.Error("Encloses(disk2) = nil; want refused")
	}
	for _, ok := range []string{"~/.local/share", "~/.local/share/outpost", "~/.local/share/outpost-desktop-notes", "~/disk2/other", "~/never"} {
		if _, err := f.Resolve(ok, false); err != nil {
			t.Errorf("Resolve(%q) = %v; want allowed", ok, err)
		}
	}
}
