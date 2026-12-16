//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

type rig struct {
	hub    *hubtest.Hub
	host   *hubtest.Host
	client *conn.Client
	agent  *agent.Agent
	home   string
	ctx    context.Context
	runErr chan error
}

// sealedEnv is the children's environment in the tests: the temp home, and a PATH of the fakes
// (testdata/fakebin: codex, claude, pkill) and the system directories only, so no test ever
// reaches the real codex or claude of the machine running it. An API key is planted to check
// that claude.spawn strips it.
func sealedEnv(t *testing.T, home string) []string {
	t.Helper()
	fakes, err := filepath.Abs("testdata/fakebin")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=" + fakes + ":/usr/bin:/bin", "CODEX_INSTALL_DIR=" + fakes,
		"ANTHROPIC_API_KEY=sk-test-planted", "SHELL=/bin/sh", "LANG=C.UTF-8",
		// tmux keeps its sockets under the temp home, never the real /tmp/tmux-<uid>.
		"TMUX_TMPDIR=" + home}
	return env
}

func start(t *testing.T) *rig {
	t.Helper()
	home := testdir.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	hub := hubtest.New()
	env := sealedEnv(t, home)
	a := agent.New(agent.Options{DeviceID: "dev-test", Version: "test", Home: home, StateDir: filepath.Join(home, ".config", "outpost-host"),
		DetectTools: true, Env: func() []string { return append([]string(nil), env...) }})
	client := conn.New(conn.Config{
		URL: hub.URL, DeviceID: "dev-test", Router: a.Router, Hello: a.Hello,
		Backoff: []time.Duration{50 * time.Millisecond}, PingEvery: 200 * time.Millisecond, DeadAfter: 5 * time.Second,
		Logf: t.Logf,
	})
	r := &rig{hub: hub, client: client, agent: a, home: home, ctx: ctx, runErr: make(chan error, 1)}
	go func() { r.runErr <- client.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-r.runErr
		a.Shutdown(2 * time.Second)
		hub.Close()
	})
	r.host = r.next(t)
	return r
}

func (r *rig) next(t *testing.T) *hubtest.Host {
	t.Helper()
	host, err := r.hub.Next(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.WaitHello(r.ctx); err != nil {
		t.Fatal(err)
	}
	return host
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestHelloAndPing(t *testing.T) {
	r := start(t)
	hello, err := r.host.WaitHello(r.ctx)
	must(t, err)
	if hello.DeviceID != "dev-test" || hello.Protocol != 1 || hello.Home != r.home || hello.InstanceID == "" {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	if !contains(hello.Capabilities, wire.MethodProcessSpawn) || !contains(hello.Capabilities, wire.MethodTerminalOpen) {
		t.Fatalf("capabilities missing methods: %v", hello.Capabilities)
	}
	// The channel answers these itself; host.ping and host.auth belong to the control plane's socket.
	for _, m := range []string{wire.MethodHostInfo, wire.MethodAuthToken, wire.MethodGrantsList, wire.MethodMcpSet} {
		if !contains(hello.Capabilities, m) {
			t.Fatalf("capabilities missing %s: %v", m, hello.Capabilities)
		}
	}
	for _, m := range []string{wire.MethodHostPing, wire.MethodHostAuth} {
		if contains(hello.Capabilities, m) {
			t.Fatalf("capabilities list %s, which a client cannot call: %v", m, hello.Capabilities)
		}
	}
	if r.host.Header.Get("X-Device-Id") != "dev-test" || r.host.Header.Get("Authorization") != "" {
		t.Fatalf("headers: device %q, auth set %v", r.host.Header.Get("X-Device-Id"), r.host.Header.Get("Authorization") != "")
	}
	deadline := time.Now().Add(3 * time.Second)
	for r.host.Pings.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if r.host.Pings.Load() < 2 {
		t.Fatalf("expected pings, got %d", r.host.Pings.Load())
	}
	// The hub can ping the agent too.
	var pong wire.HostPingResult
	must(t, r.host.Call(r.ctx, wire.MethodHostPing, wire.HostPingParams{At: "now"}, &pong))
	if pong.At == "" {
		t.Fatal("empty pong")
	}
	// Unavailable and unknown methods are -32601.
	if wire.Val(hello.Codex, wire.ToolVersion{}).Version != "0.99.1" || wire.Val(hello.Claude, wire.ToolVersion{}).Version != "2.1.300" {
		t.Fatalf("tool versions in hello: codex %+v claude %+v", hello.Codex, hello.Claude)
	}
	err = r.host.Call(r.ctx, wire.MethodHostUpdate, map[string]any{"version": "x"}, nil)
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeMethodNotFound {
		t.Fatalf("host.update: %v", err)
	}
	err = r.host.Call(r.ctx, "nope.nothing", nil, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeMethodNotFound {
		t.Fatalf("unknown method: %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestProcessSpawnStdinAndReattachAfterDrop(t *testing.T) {
	r := start(t)
	var res wire.ProcessSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{
		ID: "p1", Argv: []string{"sh", "-c", "echo one; read x; echo two; read y; echo got:$y; echo err >&2"},
		Stdin: wire.Ptr(true),
	}, &res))
	if res.Channels.Stdout == nil || res.Channels.Stderr == nil || res.Channels.Stdin == nil || res.PID == 0 {
		t.Fatalf("channels: %+v", res)
	}
	out := r.host.Chan(*res.Channels.Stdout)
	_, err := out.WaitFor(r.ctx, "one\n")
	must(t, err)
	// Release the first read, then drop the socket before the hub sees "two".
	in := r.host.Chan(*res.Channels.Stdin)
	must(t, in.Send(r.ctx, []byte("go\n")))
	must(t, in.WaitAcked(r.ctx))
	st, err := out.WaitFor(r.ctx, "two\n")
	must(t, err)
	seen := st.Next - 4 // pretend "two\n" never arrived: replay must resend it
	r.host.Drop()

	host := r.next(t)
	var list wire.ProcessListResult
	must(t, host.Call(r.ctx, wire.MethodProcessList, nil, &list))
	if len(list.Processes) != 1 || !list.Processes[0].Running || list.Processes[0].ID != "p1" {
		t.Fatalf("process.list after drop: %+v", list)
	}
	var re wire.ProcessReattachResult
	must(t, host.Call(r.ctx, wire.MethodProcessReattach, wire.ProcessReattachParams{ID: "p1",
		Offsets: &wire.ProcessOffsets{Stdout: wire.Ptr(seen)}}, &re))
	if !re.Running || re.Channels.Stdin == nil || wire.Val(re.Offsets.Stdout, -1) != seen || wire.Val(re.Offsets.Stdin, -1) != 3 {
		t.Fatalf("reattach: %+v", re)
	}
	out2 := host.Chan(*re.Channels.Stdout)
	st, err = out2.WaitFor(r.ctx, "two\n")
	must(t, err)
	if st.Base != seen || string(st.Data) != "two\n" {
		t.Fatalf("replay base %d data %q", st.Base, st.Data)
	}
	in2 := host.Chan(*re.Channels.Stdin)
	in2.SetOutOffset(*re.Offsets.Stdin)
	must(t, in2.Send(r.ctx, []byte("hello\n")))
	must(t, in2.EOF())
	data, err := out2.ReadAll(r.ctx)
	must(t, err)
	if !strings.HasSuffix(string(data), "got:hello\n") {
		t.Fatalf("stdout after reattach: %q", data)
	}
	errData, err := host.Chan(*re.Channels.Stderr).ReadAll(r.ctx)
	must(t, err)
	if string(errData) != "err\n" {
		t.Fatalf("stderr: %q", errData)
	}
	note, err := host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)
	if !strings.Contains(string(note.Params), `"exitCode":0`) {
		t.Fatalf("process.exited: %s", note.Params)
	}
	// A full replay from 0 after exit still works, then reports the exit again.
	must(t, host.Call(r.ctx, wire.MethodProcessReattach, wire.ProcessReattachParams{ID: "p1"}, &re))
	if re.Running || wire.Val(re.ExitCode, -1) != 0 {
		t.Fatalf("reattach after exit: %+v", re)
	}
	full, err := host.Chan(*re.Channels.Stdout).ReadAll(r.ctx)
	must(t, err)
	if string(full) != "one\ntwo\ngot:hello\n" {
		t.Fatalf("full replay: %q", full)
	}
}

func TestProcessErrors(t *testing.T) {
	r := start(t)
	var we *wire.Error
	err := r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: "missing"}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("kill missing: %v", err)
	}
	must(t, r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{ID: "s", Argv: []string{"sleep", "30"}}, nil))
	err = r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{ID: "s", Argv: []string{"true"}}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("duplicate id: %v", err)
	}
	err = r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{ID: "x", Argv: []string{"true"}, Cwd: wire.Ptr("/")}, nil)
	if !errors.As(err, &we) || we.Code != wire.CodeBadParams {
		t.Fatalf("cwd outside home: %v", err)
	}
	must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: "s", Signal: wire.Ptr("KILL")}, nil))
	note, err := r.host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)
	if !strings.Contains(string(note.Params), `"signal":"KILL"`) {
		t.Fatalf("exit after kill: %s", note.Params)
	}
}

func TestFlowControl(t *testing.T) {
	r := start(t)
	r.hub.AutoAck.Store(false)
	const total = 3 * 1024 * 1024
	var res wire.ProcessSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{
		ID: "big", Argv: []string{"head", "-c", "3145728", "/dev/zero"}}, &res))
	out := r.host.Chan(*res.Channels.Stdout)
	_, err := out.Wait(r.ctx, func(st hubtest.State) bool { return st.Next >= wire.StreamWindow })
	must(t, err)
	time.Sleep(300 * time.Millisecond)
	if st := out.State(); st.Next != wire.StreamWindow {
		t.Fatalf("sender passed the window without acks: %d bytes in flight", st.Next)
	}
	// Ack as it arrives from here on.
	out.SetAutoAck(true)
	out.Ack(out.State().Next)
	data, err := out.ReadAll(r.ctx)
	must(t, err)
	if len(data) != total {
		t.Fatalf("received %d bytes, want %d", len(data), total)
	}

	// The agent acks what the hub sends, and refuses more than the window unacknowledged.
	r.hub.AutoAck.Store(true)
	must(t, r.host.Call(r.ctx, wire.MethodProcessSpawn, wire.ProcessSpawnParams{
		ID: "cat", Argv: []string{"sh", "-c", "sleep 2; cat >/dev/null"}, Stdin: wire.Ptr(true)}, &res))
	in := r.host.Chan(*res.Channels.Stdin)
	must(t, in.SendUnbounded(make([]byte, 2*wire.StreamWindow)))
	st, err := in.Wait(r.ctx, func(st hubtest.State) bool { return st.Err != "" })
	must(t, err)
	if !strings.Contains(st.Err, "flow control") {
		t.Fatalf("expected a flow-control error, got %q", st.Err)
	}
}

func TestFilesPushPullRoundTrip(t *testing.T) {
	r := start(t)
	payload := make([]byte, 700*1024+13)
	_, _ = rand.Read(payload)
	sum := sha256.Sum256(payload)
	want := hex.EncodeToString(sum[:])

	var push wire.FilesPushResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesPush, wire.FilesPushParams{Path: "sub/dir/blob.bin", Size: int64(len(payload)),
		Sha256: want, Mkdirs: wire.Ptr(true)}, &push))
	ch := r.host.Chan(push.Channel)
	must(t, ch.Send(r.ctx, payload))
	must(t, ch.EOF())
	note, err := r.host.Notification(r.ctx, wire.MethodFilesPushDone)
	must(t, err)
	if !strings.Contains(string(note.Params), `"ok":true`) || !strings.Contains(string(note.Params), want) {
		t.Fatalf("push done: %s", note.Params)
	}
	onDisk, err := os.ReadFile(filepath.Join(r.home, "sub/dir/blob.bin"))
	must(t, err)
	if !bytes.Equal(onDisk, payload) {
		t.Fatal("pushed file differs")
	}

	var pull wire.FilesPullResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesPull, wire.FilesPullParams{Path: "~/sub/dir/blob.bin"}, &pull))
	if pull.Sha256 != want || pull.Size != int64(len(payload)) {
		t.Fatalf("pull: %+v", pull)
	}
	got, err := r.host.Chan(pull.Channel).ReadAll(r.ctx)
	must(t, err)
	gotSum := sha256.Sum256(got)
	if hex.EncodeToString(gotSum[:]) != want {
		t.Fatal("pulled bytes differ")
	}

	// A wrong checksum lands nothing.
	must(t, r.host.Call(r.ctx, wire.MethodFilesPush, wire.FilesPushParams{Path: "bad.bin", Size: 3, Sha256: strings.Repeat("0", 64)}, &push))
	ch = r.host.Chan(push.Channel)
	must(t, ch.Send(r.ctx, []byte("abc")))
	must(t, ch.EOF())
	note, err = r.host.Notification(r.ctx, wire.MethodFilesPushDone)
	must(t, err)
	if !strings.Contains(string(note.Params), `"ok":false`) || !strings.Contains(string(note.Params), "sha256 mismatch") {
		t.Fatalf("bad push: %s", note.Params)
	}
	if _, err := os.Stat(filepath.Join(r.home, "bad.bin")); !os.IsNotExist(err) {
		t.Fatal("a failed push left a file")
	}
}

func TestFilesInline(t *testing.T) {
	r := start(t)
	var w wire.FilesWriteResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesWrite, wire.FilesWriteParams{Path: "notes/a.txt", Mkdirs: wire.Ptr(true),
		Data: base64.StdEncoding.EncodeToString([]byte("hello\n"))}, &w))
	if w.Written != 6 {
		t.Fatalf("write: %+v", w)
	}
	var rd wire.FilesReadResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "notes/a.txt"}, &rd))
	if !rd.Exists || rd.Content != "hello\n" || rd.Truncated {
		t.Fatalf("read: %+v", rd)
	}
	must(t, r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "notes/a.txt", MaxBytes: wire.Ptr[int64](2)}, &rd))
	if rd.Content != "he" || !rd.Truncated {
		t.Fatalf("truncated read: %+v", rd)
	}
	must(t, r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "nope.txt"}, &rd))
	if rd.Exists {
		t.Fatal("missing file exists")
	}
	var ls wire.FilesListResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesList, wire.FilesListParams{Path: "~"}, &ls))
	// The agent keeps its own state under ~/.config, and on macOS its sockets under ~/Library;
	// everything else in the home is the test's.
	var mine []wire.FileEntry
	for _, e := range ls.Entries {
		if e.Name != ".config" && e.Name != "Library" {
			mine = append(mine, e)
		}
	}
	if len(mine) != 1 || mine[0].Name != "notes" || !mine[0].IsDir {
		t.Fatalf("list: %+v", ls)
	}
	var stat wire.FilesStatResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesStat, wire.FilesPathParams{Path: "notes/a.txt"}, &stat))
	if !stat.Exists || stat.Size != 6 || stat.Mode != "-rw-r--r--" {
		t.Fatalf("stat: %+v", stat)
	}
	var mk wire.FilesMkdirResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesMkdir, wire.FilesMkdirParams{Path: "x/y/z"}, &mk))
	if !mk.Created {
		t.Fatal("mkdir did not create")
	}
	var rn wire.FilesRenameResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesRename, wire.FilesRenameParams{Path: "x/y", Name: "w"}, &rn))
	if !strings.HasSuffix(rn.To, "/x/w") {
		t.Fatalf("rename: %+v", rn)
	}
	var rm wire.FilesRemoveResult
	var we *wire.Error
	err := r.host.Call(r.ctx, wire.MethodFilesRemove, wire.FilesRemoveParams{Path: "x"}, &rm)
	if !errors.As(err, &we) || we.Code != wire.CodeConflict {
		t.Fatalf("remove non-empty dir without recursive: %v", err)
	}
	must(t, r.host.Call(r.ctx, wire.MethodFilesRemove, wire.FilesRemoveParams{Path: "x", Recursive: wire.Ptr(true)}, &rm))
	if !rm.Existed {
		t.Fatal("remove: did not exist")
	}
	// The fence: outside home is refused unless allowed; symlinks out are caught.
	err = r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "/etc/hostname"}, &rd)
	if !errors.As(err, &we) || we.Code != wire.CodeBadParams || !strings.Contains(we.Message, "outside the home") {
		t.Fatalf("fence: %v", err)
	}
	must(t, os.Symlink("/etc", filepath.Join(r.home, "etc-link")))
	err = r.host.Call(r.ctx, wire.MethodFilesList, wire.FilesListParams{Path: "etc-link"}, &ls)
	if !errors.As(err, &we) || we.Code != wire.CodeBadParams {
		t.Fatalf("fence through symlink: %v", err)
	}
	must(t, r.host.Call(r.ctx, wire.MethodFilesList, wire.FilesListParams{Path: "/", AllowOutsideHome: wire.Ptr(true)}, &ls))
	var real wire.FilesRealpathResult
	must(t, r.host.Call(r.ctx, wire.MethodFilesRealpath, wire.FilesPathParams{Path: "notes/../notes/a.txt"}, &real))
	if !real.Exists || !strings.HasSuffix(real.Path, "/notes/a.txt") {
		t.Fatalf("realpath: %+v", real)
	}
}

func TestTerminalOpenResize(t *testing.T) {
	r := start(t)
	var term wire.TerminalOpenResult
	must(t, r.host.Call(r.ctx, wire.MethodTerminalOpen, wire.TerminalOpenParams{Cols: 80, Rows: 24, Shell: wire.Ptr("/bin/sh")}, &term))
	tty := r.host.Chan(term.Channel)
	must(t, tty.Send(r.ctx, []byte("stty size; echo done-1\n")))
	_, err := tty.WaitFor(r.ctx, "24 80")
	must(t, err)
	var ok wire.OkResult
	must(t, r.host.Call(r.ctx, wire.MethodProcessResize, wire.ProcessResizeParams{ID: term.ID, Cols: 120, Rows: 40}, &ok))
	must(t, tty.Send(r.ctx, []byte("stty size\n")))
	_, err = tty.WaitFor(r.ctx, "40 120")
	must(t, err)

	// Reattach the terminal on a new connection: the screen so far is replayed.
	r.host.Drop()
	host := r.next(t)
	var re wire.ProcessReattachResult
	must(t, host.Call(r.ctx, wire.MethodProcessReattach, wire.ProcessReattachParams{ID: term.ID}, &re))
	if re.Channels.TTY == nil {
		t.Fatalf("terminal reattach: %+v", re)
	}
	tty2 := host.Chan(*re.Channels.TTY)
	_, err = tty2.WaitFor(r.ctx, "40 120")
	must(t, err)
	tty2.SetOutOffset(wire.Val(re.Offsets.Stdin, 0))
	must(t, tty2.Send(r.ctx, []byte("exit\n")))
	_, err = tty2.ReadAll(r.ctx)
	must(t, err)
	_, err = host.Notification(r.ctx, wire.MethodProcessExited)
	must(t, err)
}

func TestGitStatusDiffBranchesWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := start(t)
	repo := filepath.Join(r.home, "repo")
	must(t, os.MkdirAll(repo, 0o755))
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("init", "-q")
	must(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644))
	gitRun("add", "a.txt")
	gitRun("commit", "-q", "-m", "first")
	must(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\ntwo\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(repo, "new.txt"), []byte("new\n"), 0o644))

	var st wire.GitStatusResult
	must(t, r.host.Call(r.ctx, wire.MethodGitStatus, wire.GitCwdParams{Cwd: "repo"}, &st))
	if !st.IsRepo || wire.Val(st.Branch, "") != "main" || wire.Val(st.Clean, true) || len(st.Files) != 2 {
		t.Fatalf("status: %+v", st)
	}
	if st.Files[0].Path != "a.txt" || st.Files[0].Worktree != "M" || st.Files[1].Path != "new.txt" || st.Files[1].Index != "?" {
		t.Fatalf("status files: %+v", st.Files)
	}
	if !strings.Contains(wire.Val(st.Status, ""), " M a.txt") {
		t.Fatalf("status text: %q", wire.Val(st.Status, ""))
	}
	var diff wire.GitDiffResult
	must(t, r.host.Call(r.ctx, wire.MethodGitDiff, wire.GitDiffParams{Cwd: "repo", Path: wire.Ptr("a.txt")}, &diff))
	if !strings.Contains(wire.Val(diff.Diff, ""), "+two") {
		t.Fatalf("diff: %+v", diff)
	}
	var info wire.GitInfoResult
	must(t, r.host.Call(r.ctx, wire.MethodGitInfo, wire.GitPathParams{Path: "repo/a.txt"}, &info))
	if !info.IsRepo || wire.Val(info.Repo, "") != "repo" {
		t.Fatalf("info: %+v", info)
	}
	var wt wire.GitWorktreeResult
	must(t, r.host.Call(r.ctx, wire.MethodGitWorktreeCreate, wire.GitWorktreeCreateParams{Repo: "repo", Branch: "feature",
		Path: "repo-feature"}, &wt))
	if !wt.Success {
		t.Fatalf("worktree create: %+v", wt)
	}
	var br wire.GitBranchesResult
	must(t, r.host.Call(r.ctx, wire.MethodGitBranches, wire.GitCwdParams{Cwd: "repo"}, &br))
	if !contains(br.Branches, "feature") || wire.Val(br.Current, "") != "main" {
		t.Fatalf("branches: %+v", br)
	}
	must(t, r.host.Call(r.ctx, wire.MethodGitWorktreeRemove, wire.GitWorktreeRemoveParams{Path: "repo-feature"}, &wt))
	if !wt.Success {
		t.Fatalf("worktree remove: %+v", wt)
	}
	must(t, r.host.Call(r.ctx, wire.MethodGitStatus, wire.GitCwdParams{Cwd: "~"}, &st))
	if st.IsRepo {
		t.Fatal("home is not a repo")
	}
}

func TestCloseCodes(t *testing.T) {
	r := start(t)
	// 4401: the agent reconnects.
	must(t, r.host.Close(4401, "token refused"))
	host := r.next(t)
	// 4409: the agent stops.
	must(t, host.Close(4409, "replaced"))
	select {
	case err := <-r.runErr:
		if !errors.Is(err, conn.ErrReplaced) {
			t.Fatalf("after 4409: %v", err)
		}
		r.runErr <- err // for cleanup
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not stop after 4409")
	}
}

// The agent hands its state directory to the fence: the trust records and the host key are out
// of reach of the file methods.
func TestFilesRefuseTheAgentsState(t *testing.T) {
	r := start(t)
	var rd wire.FilesReadResult
	err := r.host.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "~/.config/outpost-host/sessions.db"}, &rd)
	if err == nil || !strings.Contains(err.Error(), "state directory") {
		t.Fatalf("read of the state directory: %v", err)
	}
}

// An agent CLI installed after the agent started shows up in the next hello, without a restart.
func TestHelloFindsLateInstalledCLI(t *testing.T) {
	home := testdir.New(t)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "PATH=" + bin}
	a := agent.New(agent.Options{DeviceID: "dev-test", Version: "test", Home: home,
		DetectTools: true, Env: func() []string { return append([]string(nil), env...) }})
	t.Cleanup(func() { a.Shutdown(2 * time.Second) })
	if h := a.Hello(); h.Codex != nil {
		t.Fatalf("codex before install = %+v", h.Codex)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho 'codex-cli 9.8.7'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent.SetProbeEvery(t, 0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		h := a.Hello()
		if h.Codex != nil && h.Codex.Version == "9.8.7" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("codex after install = %+v", h.Codex)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An agent CLI installed into a directory the user's shell put on PATH only after the agent
// started (OpenCode's installer edits ~/.bashrc) shows up once the login environment is
// captured again, without a restart.
func TestHelloFindsCLIOnPathAddedAfterStart(t *testing.T) {
	home := testdir.New(t)
	bin, late := filepath.Join(home, "bin"), filepath.Join(home, ".opencode", "bin")
	for _, d := range []string{bin, late} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	env := []string{"HOME=" + home, "PATH=" + bin}
	refreshed := 0
	a := agent.New(agent.Options{DeviceID: "dev-test", Version: "test", Home: home, DetectTools: true,
		Env: func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), env...) },
		RefreshEnv: func() {
			mu.Lock()
			defer mu.Unlock()
			refreshed++
			env = []string{"HOME=" + home, "PATH=" + bin + ":" + late}
		}})
	t.Cleanup(func() { a.Shutdown(2 * time.Second) })
	if err := os.WriteFile(filepath.Join(late, "opencode"), []byte("#!/bin/sh\necho '1.19.6'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent.SetProbeEvery(t, 0)
	agent.SetRefreshEvery(t, 0)
	deadline := time.Now().Add(5 * time.Second)
	for {
		h := a.Hello()
		if h.Opencode != nil && h.Opencode.Version == "1.19.6" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("opencode after PATH change = %+v", h.Opencode)
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if refreshed == 0 {
		t.Fatal("login environment never captured again")
	}
}
