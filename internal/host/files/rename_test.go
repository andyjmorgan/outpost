package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func code(err error) int {
	var we *wire.Error
	if errors.As(err, &we) {
		return int(we.Code)
	}
	return 0
}

func TestRename(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".config", "outpost-host")
	for _, d := range []string{state, filepath.Join(home, "dir", "inner")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(home, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{Fence: fence.New(home).Protect(state)}

	// A file and a folder take a new name in the same folder.
	got, err := s.Rename(nil, &wire.FilesRenameParams{Path: "~/a.txt", Name: "c.txt"})
	if err != nil || got.To != filepath.Join(home, "c.txt") {
		t.Fatalf("rename file: %+v %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "c.txt")); string(b) != "a.txt" {
		t.Fatalf("renamed file holds %q", b)
	}
	if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: filepath.Join(home, "dir"), Name: "folder"}); err != nil {
		t.Fatalf("rename folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "folder", "inner")); err != nil {
		t.Fatalf("folder contents did not follow: %v", err)
	}

	// An existing name is refused and both files are kept.
	if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: "~/c.txt", Name: "b.txt"}); code(err) != 409 {
		t.Fatalf("onto an existing name: %v; want 409", err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "b.txt")); string(b) != "b.txt" {
		t.Fatalf("the existing file changed: %q", b)
	}

	// A name with a folder in it, or no name, is refused.
	for _, name := range []string{"", ".", "..", "x/y", `x\y`, "../escape", "a\x00b"} {
		if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: "~/c.txt", Name: name}); code(err) != 422 {
			t.Errorf("name %q: %v; want 422", name, err)
		}
	}

	// A missing file is not found.
	if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: "~/nope", Name: "x"}); code(err) != 404 {
		t.Errorf("missing: %v; want 404", err)
	}

	// The home, the state directory and a folder holding it are refused.
	for _, p := range []string{"~", home, state, filepath.Join(home, ".config")} {
		if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: p, Name: "moved"}); err == nil {
			t.Errorf("rename %s: allowed", p)
		}
	}
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("the state directory moved: %v", err)
	}

	// Outside the home needs allowOutsideHome.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "o.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: filepath.Join(outside, "o.txt"), Name: "p.txt"}); code(err) != 422 {
		t.Errorf("outside home without allowOutsideHome: %v; want 422", err)
	}
	if _, err := s.Rename(nil, &wire.FilesRenameParams{Path: filepath.Join(outside, "o.txt"), Name: "p.txt", AllowOutsideHome: wire.Ptr(true)}); err != nil {
		t.Errorf("outside home with allowOutsideHome: %v", err)
	}
}
