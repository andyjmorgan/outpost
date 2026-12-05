package filelock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLockExcludesAnotherHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	first, second := open(), open()
	if err := Lock(first); err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() { got <- Lock(second) }()
	select {
	case err := <-got:
		t.Fatalf("a second holder took the lock while the first held it (%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := Unlock(first); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second holder never got the lock")
	}
	if err := Unlock(second); err != nil {
		t.Fatal(err)
	}
}
