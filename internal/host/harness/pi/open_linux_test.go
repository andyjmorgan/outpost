package pi

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A Pi running in a conversation's folder has it open, unless Outpost started it.
func TestImportLiveIsAPiInTheFolder(t *testing.T) {
	agent, work := t.TempDir(), t.TempDir()
	dir := filepath.Join(agent, "sessions", "--work--")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "2026-12-11T10-00-00-000Z_c1.jsonl")
	body := `{"type":"session","version":3,"id":"c1","timestamp":"2026-12-11T10:00:00.000Z","cwd":"` + work + `"}` + "\n" +
		`{"type":"message","id":"m1","parentId":null,"timestamp":"2026-12-11T10:00:01.000Z","message":{"role":"user","content":"hi","timestamp":1796983201000}}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{Env: func() []string { return []string{"HOME=" + t.TempDir(), "PI_CODING_AGENT_DIR=" + agent} }}
	live := func() bool {
		t.Helper()
		one, err := a.ImportLookup(t.Context(), "c1")
		if err != nil || one == nil {
			t.Fatalf("lookup: %+v %v", one, err)
		}
		return one.Live
	}
	if live() {
		t.Fatal("live with no Pi running")
	}
	// A stand-in process named pi, as Pi names itself once started.
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	data, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(bin, data, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(env ...string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command(bin, "30")
		cmd.Dir, cmd.Env = work, append(os.Environ(), env...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return cmd
	}
	outpost := run("OUTPOST_PI_MCP=")
	if live() {
		t.Fatal("a Pi Outpost started counts as open elsewhere")
	}
	outpost.Process.Kill()
	outpost.Wait()
	theirs := run()
	if !live() {
		t.Fatal("not live with a Pi running in its folder")
	}
	ownStarted(theirs.Process.Pid)
	defer ownGone(theirs.Process.Pid)
	if live() {
		t.Fatal("a Pi this host started counts as open elsewhere")
	}
}
