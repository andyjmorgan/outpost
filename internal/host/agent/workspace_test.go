//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestMetricsSnapshotShape(t *testing.T) {
	r := start(t)
	hello, err := r.host.WaitHello(r.ctx)
	must(t, err)
	if !contains(hello.Capabilities, "host.metrics") {
		t.Fatalf("capabilities lack host.metrics: %v", hello.Capabilities)
	}
	var m wire.HostMetrics
	must(t, r.host.Call(r.ctx, wire.MethodHostMetricsSnapshot, nil, &m))
	// Percentages are since the sample before, which the agent may have taken a moment ago:
	// too short a stretch for a small machine's clock to have ticked. Ask again until it has.
	for i := 0; i < 20 && m.CPU.User+m.CPU.System+m.CPU.Iowait+m.CPU.Idle <= 0; i++ {
		time.Sleep(100 * time.Millisecond)
		must(t, r.host.Call(r.ctx, wire.MethodHostMetricsSnapshot, nil, &m))
	}
	if _, err := time.Parse(time.RFC3339Nano, m.At); err != nil {
		t.Fatalf("at: %q", m.At)
	}
	if m.UptimeSeconds <= 0 || len(m.Load) != 3 || m.Processes <= 0 {
		t.Fatalf("uptime %d load %v processes %d", m.UptimeSeconds, m.Load, m.Processes)
	}
	if len(m.CPU.Cores) != runtime.NumCPU() {
		t.Fatalf("cores %d, want %d", len(m.CPU.Cores), runtime.NumCPU())
	}
	if sum := m.CPU.User + m.CPU.System + m.CPU.Iowait + m.CPU.Idle; sum <= 0 || sum > 100.5 {
		t.Fatalf("cpu percentages: %+v", m.CPU)
	}
	if m.Memory.Total <= 0 || m.Memory.Used <= 0 || m.Memory.Used > m.Memory.Total {
		t.Fatalf("memory: %+v", m.Memory)
	}
	if len(m.Disks) == 0 || m.Disks[0].Total <= 0 || m.Disks[0].FS == "" {
		t.Fatalf("disks: %+v", m.Disks)
	}
	for _, d := range m.Disks {
		if d.FS == "squashfs" || d.FS == "tmpfs" {
			t.Fatalf("pseudo filesystem listed: %+v", d)
		}
	}
	for _, n := range m.Net {
		if n.Iface == "lo" {
			t.Fatal("loopback listed")
		}
	}
	if len(m.Top) == 0 || len(m.Top) > 20 || m.Top[0].PID <= 0 || m.Top[0].Name == "" || m.Top[0].User == "" {
		t.Fatalf("top: %+v", m.Top)
	}
}

func TestMetricsSubscribeLifecycle(t *testing.T) {
	r := start(t)
	var sub wire.HostMetricsSubscribeResult
	must(t, r.host.Call(r.ctx, wire.MethodHostMetricsSubscribe, wire.HostMetricsSubscribeParams{IntervalSeconds: wire.Ptr[int64](0)}, &sub))
	if sub.IntervalSeconds != 1 || sub.SubscriptionID == "" {
		t.Fatalf("subscribe: %+v (interval floor is 1)", sub)
	}
	for range 2 {
		note, err := r.host.Notification(r.ctx, wire.MethodHostMetrics)
		must(t, err)
		if len(note.Params) < 100 {
			t.Fatalf("sample: %s", note.Params)
		}
	}
	if r.agent.Metrics.Active() != 1 {
		t.Fatalf("active subscriptions: %d", r.agent.Metrics.Active())
	}
	var ok wire.OkResult
	must(t, r.host.Call(r.ctx, wire.MethodHostMetricsUnsubscribe, wire.HostMetricsUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, &ok))
	if r.agent.Metrics.Active() != 0 {
		t.Fatal("still sampling after unsubscribe")
	}
	var we *wire.Error
	err := r.host.Call(r.ctx, wire.MethodHostMetricsUnsubscribe, wire.HostMetricsUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("unsubscribe twice: %v", err)
	}
	// Default interval; a dropped socket ends the subscription.
	must(t, r.host.Call(r.ctx, wire.MethodHostMetricsSubscribe, wire.HostMetricsSubscribeParams{}, &sub))
	if sub.IntervalSeconds != 5 {
		t.Fatalf("default interval: %d", sub.IntervalSeconds)
	}
	_, err = r.host.Notification(r.ctx, wire.MethodHostMetrics)
	must(t, err)
	r.host.Drop()
	r.next(t)
	deadline := time.Now().Add(5 * time.Second)
	for r.agent.Metrics.Active() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if r.agent.Metrics.Active() != 0 {
		t.Fatal("subscription outlived its socket")
	}
}

func TestClaudeSessionsRemove(t *testing.T) {
	r := start(t)
	projects := filepath.Join(r.home, ".claude", "projects", "-home-u-app")
	idle := filepath.Join(projects, "idle-2.jsonl")
	other := filepath.Join(projects, "other-1.jsonl")
	writeLines(t, idle, `{"type":"user","cwd":"/home/u/app","message":{"role":"user","content":"hi"}}`)
	writeLines(t, other, `{"type":"user","cwd":"/home/u/app","message":{"role":"user","content":"hi"}}`)
	writeLines(t, filepath.Join(projects, "busy-2.jsonl"), `{"type":"user","cwd":"/home/u/app","message":{"role":"user","content":"hi"}}`)
	writeLines(t, filepath.Join(r.home, ".claude", "sessions", "1.json"), `{"sessionId":"busy-2","pid":`+itoa(os.Getpid())+`}`)

	var we *wire.Error
	err := r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: "busy-2", DeleteTranscript: wire.Ptr(true)}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("remove a terminal session: %v", err)
	}
	// One of ours, running: refused.
	must(t, os.Mkdir(filepath.Join(r.home, "work"), 0o755))
	var spawned wire.ClaudeSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, &spawned))
	err = r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: spawned.SessionID}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("remove a running session: %v", err)
	}
	must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: spawned.ProcessID}, nil))
	_, err = r.host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)

	// Imported, removed without the transcript: the file stays.
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsImport, wire.ClaudeImportParams{SessionID: "idle-2"}, nil))
	var res wire.ClaudeRemoveResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: "idle-2"}, &res))
	if !res.Removed || res.TranscriptDeleted {
		t.Fatalf("remove: %+v", res)
	}
	if _, err := os.Stat(idle); err != nil {
		t.Fatal("transcript deleted without being asked")
	}
	err = r.host.Call(r.ctx, wire.MethodClaudeSessionsGet, wire.ClaudeSessionRef{SessionID: "idle-2"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("still in the registry: %v", err)
	}
	// Not in the registry, transcript deleted when asked.
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: "other-1", DeleteTranscript: wire.Ptr(true)}, &res))
	if res.Removed || !res.TranscriptDeleted {
		t.Fatalf("remove transcript: %+v", res)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatal("transcript not deleted")
	}
	// The exited spawn is removed with its registry entry (it had no transcript).
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: spawned.SessionID, DeleteTranscript: wire.Ptr(true)}, &res))
	if !res.Removed || res.TranscriptDeleted {
		t.Fatalf("remove exited spawn: %+v", res)
	}
	err = r.host.Call(r.ctx, wire.MethodClaudeSessionsRemove, wire.ClaudeRemoveParams{SessionID: "nobody-1"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("remove unknown: %v", err)
	}
}

func TestGitInfoWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := start(t)
	repo := filepath.Join(r.home, "repo")
	must(t, os.MkdirAll(filepath.Join(repo, "sub"), 0o755))
	gitIn := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitIn(repo, "init", "-q")
	must(t, os.WriteFile(filepath.Join(repo, "sub", "a.txt"), []byte("a\n"), 0o644))
	gitIn(repo, "add", ".")
	gitIn(repo, "commit", "-q", "-m", "one")
	linked := filepath.Join(repo, ".claude", "worktrees", "s1")
	gitIn(repo, "worktree", "add", "-q", "-b", "claude/s1", linked)

	var info wire.GitInfoResult
	must(t, r.host.Call(r.ctx, wire.MethodGitInfo, wire.GitPathParams{Path: "repo/sub"}, &info))
	if info.Worktree != nil || wire.Val(info.MainWorktree, "") != repo || wire.Val(info.Branch, "") != "main" {
		t.Fatalf("main checkout: worktree %v main %v", info.Worktree, info.MainWorktree)
	}
	info = wire.GitInfoResult{}
	must(t, r.host.Call(r.ctx, wire.MethodGitInfo, wire.GitPathParams{Path: "repo/.claude/worktrees/s1/sub"}, &info))
	if wire.Val(info.Worktree, "") != linked || wire.Val(info.MainWorktree, "") != repo || wire.Val(info.Branch, "") != "claude/s1" {
		t.Fatalf("linked worktree: worktree %v main %v branch %v", info.Worktree, info.MainWorktree, info.Branch)
	}
}

func TestProcessListKindsAndTerminalIdle(t *testing.T) {
	r := start(t)
	must(t, os.MkdirAll(filepath.Join(r.home, "work", "deep"), 0o755))
	must(t, r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{ID: "p", Argv: []string{"sleep", "30"}, Cwd: wire.Ptr("work")}, nil))
	var term wire.TerminalOpenResult
	must(t, r.host.Call(r.ctx, wire.MethodTerminalOpen, wire.TerminalOpenParams{Cols: 80, Rows: 24, Cwd: wire.Ptr("work/deep"), Shell: wire.Ptr("/bin/sh")}, &term))
	var cl wire.ClaudeSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, &cl))
	var list wire.ProcessListResult
	must(t, r.host.Call(r.ctx, wire.MethodProcessList, nil, &list))
	kinds := map[string]wire.ProcessInfo{}
	for _, p := range list.Processes {
		kinds[p.Kind] = p
	}
	if kinds["process"].ID != "p" || kinds["process"].Cwd != filepath.Join(r.home, "work") {
		t.Fatalf("process: %+v", kinds["process"])
	}
	if kinds["terminal"].ID != term.ID || kinds["terminal"].Cwd != filepath.Join(r.home, "work", "deep") || !kinds["terminal"].Pty {
		t.Fatalf("terminal: %+v", kinds["terminal"])
	}
	if kinds["claude"].ID != cl.ProcessID || kinds["claude"].Cwd != filepath.Join(r.home, "work") {
		t.Fatalf("claude: %+v", kinds["claude"])
	}

	// Idle close: only terminals, only past the limit.
	if r.agent.Processes.TerminalIdle != 24*time.Hour {
		t.Fatalf("default terminal idle: %s", r.agent.Processes.TerminalIdle)
	}
	if closed := r.agent.Processes.SweepIdle(time.Now().Add(time.Hour)); len(closed) != 0 {
		t.Fatalf("closed too early: %v", closed)
	}
	closed := r.agent.Processes.SweepIdle(time.Now().Add(25 * time.Hour))
	if len(closed) != 1 || closed[0] != term.ID {
		t.Fatalf("idle sweep closed %v, want only %s", closed, term.ID)
	}
	proc, err := r.agent.Processes.Get(term.ID)
	must(t, err)
	select {
	case <-proc.Exited():
	case <-time.After(10 * time.Second):
		t.Fatal("idle terminal still running")
	}
	if p, _ := r.agent.Processes.Get("p"); !p.Running() {
		t.Fatal("the sweep ended a plain process")
	}
}
