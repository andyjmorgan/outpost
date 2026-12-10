//go:build linux

package liveness

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLockedSeesAFlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if held, err := Locked(path); err != nil || held {
		t.Fatalf("before: %v %v", held, err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if held, err := Locked(path); err != nil || !held {
		t.Fatalf("held: %v %v", held, err)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if held, err := Locked(path); err != nil || held {
		t.Fatalf("after: %v %v", held, err)
	}
	if held, err := Locked(filepath.Join(t.TempDir(), "none")); err != nil || held {
		t.Fatalf("missing: %v %v", held, err)
	}
}

func TestOpenIgnoresThisProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if open, err := Open(path); err != nil || open {
		t.Fatalf("own fd counted: %v %v", open, err)
	}
}
