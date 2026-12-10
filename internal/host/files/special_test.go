//go:build unix

package files

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Reading a pipe would wait for a writer that never comes; it is refused instead.
func TestReadRefusesAPipe(t *testing.T) {
	home := t.TempDir()
	pipe := filepath.Join(home, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	s := &Service{Fence: fence.New(home)}
	done := make(chan error, 1)
	go func() {
		_, err := s.Read(nil, &wire.FilesReadParams{Path: pipe})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was read")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a pipe blocked")
	}
}

// Pulling a pipe is refused the same way, before anything waits on it.
func TestPullRefusesAPipe(t *testing.T) {
	home := t.TempDir()
	pipe := filepath.Join(home, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no named pipes here:", err)
	}
	s := &Service{Fence: fence.New(home)}
	done := make(chan error, 1)
	go func() {
		_, err := s.Pull(nil, &wire.FilesPullParams{Path: pipe})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was pulled")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pulling a pipe blocked")
	}
}
