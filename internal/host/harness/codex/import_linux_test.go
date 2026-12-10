package codex

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A thread another Codex process has open: it holds the writer lock on its lock file.
func TestImportableMarksAThreadOpenElsewhereLive(t *testing.T) {
	r := newImportRig(t)
	path := filepath.Join(r.home, "thread-writer-locks", thrPrompt+".lock")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// An unlocked lock file is left behind by every closed thread: not live.
	if found, err := r.a.ImportLookup(importCtx(t), thrPrompt); err != nil || found == nil || found.Live {
		t.Fatalf("unlocked: %+v %v", found, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	list, err := r.a.Importable(importCtx(t), session.ImportQuery{Limit: 10})
	if err != nil || len(list) != 2 || list[0].Live || !list[1].Live {
		t.Fatalf("list: %+v %v", list, err)
	}
	if found, err := r.a.ImportLookup(importCtx(t), thrPrompt); err != nil || found == nil || !found.Live {
		t.Fatalf("locked: %+v %v", found, err)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if found, _ := r.a.ImportLookup(importCtx(t), thrPrompt); found == nil || found.Live {
		t.Fatalf("unlocked again: %+v", found)
	}
}
