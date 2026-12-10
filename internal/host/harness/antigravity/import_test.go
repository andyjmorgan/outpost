//go:build unix

package antigravity

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestImportableLeavesOutThrowawayRuns(t *testing.T) {
	a := fixture(t)
	list, err := a.Importable(t.Context(), session.ImportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].NativeID != "newer" || list[1].NativeID != "older" || list[1].Title != "Fix the login page" || list[1].Cwd != "/work/a" {
		t.Fatalf("list: %+v", list)
	}
	if found, err := a.Importable(t.Context(), session.ImportQuery{Search: "fix THE"}); err != nil || len(found) != 1 || found[0].NativeID != "older" {
		t.Fatalf("search: %+v %v", found, err)
	}
	if one, err := a.ImportLookup(t.Context(), "scratch"); err != nil || one != nil {
		t.Fatalf("a throwaway run: %+v %v", one, err)
	}
	got, err := a.ImportHistory(t.Context(), list[1], 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"user: Fix the login page", "assistant: Looking. Done.", "user: Thanks", "assistant: Welcome."}
	var have []string
	for _, m := range got {
		have = append(have, m.Role+": "+m.Text)
	}
	// The reasoning is left out, and the reply streamed in two parts is one message.
	if strings.Join(have, "|") != strings.Join(want, "|") {
		t.Fatalf("history: %q", have)
	}
}

func TestTemporary(t *testing.T) {
	for dir, want := range map[string]bool{"/tmp": true, "/tmp/op1/x": true, os.TempDir() + "/y": true, "/tmpx": false, "/home/a": false, "": false} {
		if temporary(dir) != want {
			t.Errorf("%q: want %v", dir, want)
		}
	}
}

func TestImportLiveIsAnOpenDatabase(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("open files are seen on Linux")
	}
	a := &Adapter{Env: harnesstest.Env(t, "testdata/fakecli")}
	dir := filepath.Join(hostenv.HomeOf(a.Env()), ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "older.db")
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a.live("older") || a.live("newer") {
		t.Fatal("live with nothing open")
	}
	// Another process with the database open, as Antigravity has while the conversation is.
	holder := exec.Command("/bin/sh", "-c", `exec 3<"$1"; echo ready; exec sleep 60`, "sh", db)
	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("holder: %q", line)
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
	if _, err := a.ImportHistory(t.Context(), session.Importable{NativeID: "older", Cwd: "/work/a"}, 0); err == nil {
		t.Fatal("read a conversation that is open")
	}
}
