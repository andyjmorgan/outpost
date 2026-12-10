//go:build unix

package grok

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestImportableListsNewestFirst(t *testing.T) {
	a := fixture(t)
	list, err := a.Importable(t.Context(), session.ImportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, imp := range list {
		ids = append(ids, imp.NativeID)
	}
	// The id that is not one is left out; the order is by when each was last changed.
	if strings.Join(ids, ",") != "newer,middle,older" {
		t.Fatalf("order: %v", ids)
	}
	older := list[2]
	if older.Title != "Fix the login page" || older.Branch != "login-fix" || older.Cwd != "/work/a" || older.Live ||
		!older.UpdatedAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("mapped: %+v", older)
	}
	if list[0].Title != "" || list[0].Branch != "" || list[0].UpdatedAt.Nanosecond() != 5e8 {
		t.Fatalf("untitled: %+v", list[0])
	}
	found, err := a.Importable(t.Context(), session.ImportQuery{Search: "LOGIN", Limit: 1})
	if err != nil || len(found) != 1 || found[0].NativeID != "middle" {
		t.Fatalf("search: %+v %v", found, err)
	}
	if one, err := a.ImportLookup(t.Context(), "older"); err != nil || one == nil || one.Branch != "login-fix" {
		t.Fatalf("lookup: %+v %v", one, err)
	}
	for _, id := range []string{"missing", "../escape", ""} {
		if one, err := a.ImportLookup(t.Context(), id); err != nil || one != nil {
			t.Fatalf("lookup %q: %+v %v", id, one, err)
		}
	}
	if _, err := fixture(t, "FAKE_GROK_SIGNED_OUT=1").Importable(t.Context(), session.ImportQuery{}); err == nil || !strings.Contains(err.Error(), "signed out") {
		t.Fatalf("signed out: %v", err)
	}
}

func TestImportHistoryMergesChunks(t *testing.T) {
	a := fixture(t)
	got, err := a.ImportHistory(t.Context(), session.Importable{NativeID: "older", Cwd: "/work/a"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []session.ImportedMessage{
		{Role: "user", Text: "Fix the login page", At: time.UnixMilli(1796904190405).UTC()},
		{Role: "assistant", Text: "Looking at it.\n\nFixed.", At: time.UnixMilli(1796904190600).UTC()},
		{Role: "user", Text: "Thanks", At: time.UnixMilli(1796904191000).UTC()},
		{Role: "assistant", Text: "You're welcome.", At: time.UnixMilli(1796904191100).UTC()},
	}
	if len(got) != len(want) {
		t.Fatalf("history: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("message %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	last, err := a.ImportHistory(t.Context(), session.Importable{NativeID: "older", Cwd: "/work/a"}, 2)
	if err != nil || len(last) != 2 || last[0].Text != "Thanks" {
		t.Fatalf("last two: %+v %v", last, err)
	}
	// Held by another process after all: Grok refuses, and says so plainly.
	if _, err := a.ImportHistory(t.Context(), session.Importable{NativeID: "newer", Cwd: "/work/a"}, 0); err == nil || err.Error() != "This conversation is open in another Grok process." {
		t.Fatalf("held: %v", err)
	}
}

func TestImportLiveIsTheLease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("locks are seen on Linux")
	}
	home := t.TempDir()
	a := &Adapter{Env: harnesstest.Env(t, "testdata/fakecli", "GROK_HOME="+home)}
	leases := filepath.Join(home, "agent-host", "session-leases")
	if err := os.MkdirAll(leases, 0o700); err != nil {
		t.Fatal(err)
	}
	// A lease left behind by a process that has closed the conversation is not a lock.
	path := filepath.Join(leases, "older.lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a.live("older") || a.live("middle") {
		t.Fatal("live without a lock")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	list, err := a.Importable(t.Context(), session.ImportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range list {
		if imp.Live != (imp.NativeID == "older") {
			t.Fatalf("live: %+v", imp)
		}
	}
	if _, err := a.ImportHistory(t.Context(), list[2], 0); err == nil {
		t.Fatal("read a conversation that is open")
	}
}
