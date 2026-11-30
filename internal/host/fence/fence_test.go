package fence

import (
	"os"
	"path/filepath"
	"testing"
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
