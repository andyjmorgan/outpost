//go:build unix

package hostenv

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The probe directory is the fixed one only when it is this user's own and private. A link
// planted under that name, or a file, is never followed or used: a fresh directory is.
func TestPrivateTempDirRefusesWhatItDoesNotOwn(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	fixed := filepath.Join(tmp, fmt.Sprintf("probe-%d", os.Getuid()))

	got, err := PrivateTempDir("probe")
	if err != nil || got != fixed {
		t.Fatalf("a free name: %q, %v; want %q", got, err, fixed)
	}
	if again, err := PrivateTempDir("probe"); err != nil || again != fixed {
		t.Fatalf("its own directory again: %q, %v", again, err)
	}

	// One this user owns but left open is narrowed, then used.
	if err := os.Chmod(fixed, 0o777); err != nil {
		t.Fatal(err)
	}
	if got, err := PrivateTempDir("probe"); err != nil || got != fixed {
		t.Fatalf("an open directory of its own: %q, %v", got, err)
	}
	if st, _ := os.Stat(fixed); st.Mode().Perm() != 0o700 {
		t.Fatalf("left at %v", st.Mode().Perm())
	}

	// A link to a directory someone else chose.
	planted := filepath.Join(tmp, "planted")
	if err := os.Mkdir(planted, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fixed); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(planted, fixed); err != nil {
		t.Fatal(err)
	}
	got, err = PrivateTempDir("probe")
	if err != nil || got == fixed || got == planted || filepath.Dir(got) != tmp {
		t.Fatalf("a planted link: %q, %v", got, err)
	}
	if st, err := os.Lstat(got); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Fatalf("the fresh directory: %v, %v", st, err)
	}

	// A file under the name.
	if err := os.Remove(fixed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixed, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := PrivateTempDir("probe"); err != nil || got == fixed {
		t.Fatalf("a file under the name: %q, %v", got, err)
	}
}
