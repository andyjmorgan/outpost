//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Claude Code writes a session's transcript on its first user message, so resuming a session
// that never ran a turn fails ("No conversation found"); the agent starts it with --session-id.
func TestClaudeResumeWithoutTranscript(t *testing.T) {
	if raceDetector {
		t.Skip("process.exited can arrive before the session is freed, which the slower race build exposes: https://github.com/andyjmorgan/outpost/issues/545")
	}
	r := start(t)
	work := filepath.Join(r.home, "work")
	must(t, os.Mkdir(work, 0o755))

	spawn := func(p wire.ClaudeSpawnParams) (wire.ClaudeSpawnResult, string) {
		t.Helper()
		var res wire.ClaudeSpawnResult
		must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, p, &res))
		st, err := r.host.Chan(*res.Channels.Stdout).WaitFor(r.ctx, "\n")
		must(t, err)
		argv := strings.Join(toStrings(lines(t, st)[0]["argv"]), " ")
		must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: res.ProcessID}, nil))
		_, err = r.host.Notification(r.ctx, wire.MethodProcessExited)
		must(t, err)
		return res, argv
	}
	view := func(id string) wire.ClaudeSession {
		t.Helper()
		var got wire.ClaudeSessionResult
		must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: id}, &got))
		return got.Session
	}

	// New session: unchanged.
	res, argv := spawn(wire.ClaudeSpawnParams{Cwd: "work"})
	id := res.SessionID
	if res.Resumed || !strings.Contains(argv, "--session-id "+id) || strings.Contains(argv, "--resume") {
		t.Fatalf("new: resumed %v argv %q", res.Resumed, argv)
	}
	if s := view(id); s.HasTranscript == nil || *s.HasTranscript {
		t.Fatalf("hasTranscript before any turn: %v", s.HasTranscript)
	}

	// Resume without a transcript: started under its id, resumed false.
	res, argv = spawn(wire.ClaudeSpawnParams{Cwd: "work", SessionID: &id, Resume: wire.Ptr(true)})
	if res.Resumed || res.SessionID != id || !strings.Contains(argv, "--session-id "+id) || strings.Contains(argv, "--resume") {
		t.Fatalf("resume without transcript: resumed %v argv %q", res.Resumed, argv)
	}

	// Resume with a transcript: --resume, resumed true.
	writeLines(t, filepath.Join(r.home, ".claude", "projects", "-work", id+".jsonl"),
		`{"type":"user","cwd":"`+work+`","message":{"role":"user","content":"hi"}}`)
	if s := view(id); !wire.Val(s.HasTranscript, false) {
		t.Fatal("hasTranscript false with a transcript on disk")
	}
	res, argv = spawn(wire.ClaudeSpawnParams{Cwd: "work", SessionID: &id, Resume: wire.Ptr(true)})
	if !res.Resumed || !strings.Contains(argv, "--resume "+id) || strings.Contains(argv, "--session-id") {
		t.Fatalf("resume with transcript: resumed %v argv %q", res.Resumed, argv)
	}
	var list wire.ClaudeSessionsResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsList, nil, &list))
	if len(list.Sessions) != 1 || !wire.Val(list.Sessions[0].HasTranscript, false) {
		t.Fatalf("list: %+v", list.Sessions)
	}
}
