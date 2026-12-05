//go:build unix

package process

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// service is a process.* service over a temp home, with a fixed base environment standing in
// for the user's login environment.
type service struct {
	*Service
	home string
	conn *conn
	mux  *channel.Mux
}

func newService(t *testing.T, base ...string) *service {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	c := newConn()
	return &service{
		Service: &Service{Manager: manager(t), Fence: fence.New(home), Env: func() []string { return append([]string(nil), base...) }},
		home:    home, conn: c, mux: channel.NewMux(c),
	}
}

// spawn calls process.spawn and then lets the output start, as the connection does once it has
// written the answer.
func (s *service) spawn(t *testing.T, p wire.ProcessSpawnParams) (wire.ProcessSpawnResult, error) {
	t.Helper()
	call := &rpc.Call{Ctx: context.Background(), Method: wire.MethodProcessSpawn, Mux: s.mux}
	res, err := s.Spawn(call, &p)
	if err == nil {
		call.RunAfter()
	}
	return res, err
}

// stdout waits for the process to finish and returns what its stdout channel carried.
func (s *service) stdout(t *testing.T, res wire.ProcessSpawnResult) string {
	t.Helper()
	s.conn.until(t, "process.exited for "+res.ID, func() bool {
		for _, e := range s.conn.exits() {
			if e.ID == res.ID {
				return true
			}
		}
		return false
	})
	id := res.Channels.Stdout
	if id == nil {
		id = res.Channels.TTY
	}
	return s.conn.stream(t, id).data
}

func (s *service) env(t *testing.T, p wire.ProcessSpawnParams) map[string]string {
	t.Helper()
	p.ID, p.Argv = newID(), stand("env")
	res, err := s.spawn(t, p)
	must(t, err)
	var list []string
	must(t, json.Unmarshal([]byte(s.stdout(t, res)), &list))
	env := map[string]string{}
	for _, kv := range list {
		name, value, _ := strings.Cut(kv, "=")
		if _, dup := env[name]; dup {
			t.Fatalf("%s is set twice in the child's environment: %q", name, list)
		}
		env[name] = value
	}
	return env
}

// What a spawned process sees is the login environment with the caller's changes over it, and
// nothing else: not the agent's own environment, and nothing the caller did not name.
func TestSpawnBuildsTheEnvironmentFromTheLoginOneAndTheCallers(t *testing.T) {
	t.Setenv("OUTPOST_TEST_AGENT_SECRET", "hunter2")
	s := newService(t, "HOME=/home/someone", "KEEP=kept", "CHANGE=old", "DROP=dropped", "LANG=C.UTF-8")
	got := s.env(t, wire.ProcessSpawnParams{Env: map[string]*string{
		"CHANGE": wire.Ptr("new"), "DROP": nil, "ADDED": wire.Ptr("a b=c"), "NOT_THERE": nil, "EMPTY": wire.Ptr(""),
		// Names that could smuggle a second variable in are left out.
		"BAD=NAME": wire.Ptr("x"), "": wire.Ptr("x"), "NUL\x00NAME": wire.Ptr("x"),
	}})
	want := map[string]string{"HOME": "/home/someone", "KEEP": "kept", "CHANGE": "new", "ADDED": "a b=c", "EMPTY": "", "LANG": "C.UTF-8"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the child's environment is\n%q\nwant\n%q", got, want)
	}
	// With nothing asked for it is the login environment as it stands.
	got = s.env(t, wire.ProcessSpawnParams{})
	want = map[string]string{"HOME": "/home/someone", "KEEP": "kept", "CHANGE": "old", "DROP": "dropped", "LANG": "C.UTF-8"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the child's environment is\n%q\nwant\n%q", got, want)
	}
	// A terminal gets TERM, the caller's if it names one.
	pty := &wire.PtySize{Cols: 80, Rows: 24}
	if got := s.env(t, wire.ProcessSpawnParams{Pty: pty}); got["TERM"] != "xterm-256color" || len(got) != len(want)+1 {
		t.Fatalf("a terminal's environment: %q", got)
	}
	pty.Term = wire.Ptr("vt100")
	if got := s.env(t, wire.ProcessSpawnParams{Pty: pty, Env: map[string]*string{"TERM": wire.Ptr("ignored")}}); got["TERM"] != "vt100" {
		t.Fatalf("a terminal's TERM is %q", got["TERM"])
	}
}

// Each child carries its own login-link token, and it is the agent's, whatever the caller says.
func TestTheLoginLinkTokenIsTheAgentsToGive(t *testing.T) {
	links := &openurl.Service{Parent: func(pid int) (int, uint64, error) { return 1, 1, nil }}
	s := newService(t, "KEEP=kept", openurl.EnvToken+"=from-the-login-environment")
	s.Links = links
	seen := map[string]bool{}
	for name, override := range map[string]map[string]*string{
		"left alone":         nil,
		"replaced by caller": {openurl.EnvToken: wire.Ptr("chosen-by-the-caller")},
		"removed by caller":  {openurl.EnvToken: nil},
	} {
		got := s.env(t, wire.ProcessSpawnParams{Env: override})
		token := got[openurl.EnvToken]
		if len(token) < 32 || token == "chosen-by-the-caller" || token == "from-the-login-environment" {
			t.Fatalf("%s: the child's token is %q", name, token)
		}
		if seen[token] {
			t.Fatalf("%s: two children were given the same token", name)
		}
		seen[token] = true
		if got["KEEP"] != "kept" || len(got) != 2 {
			t.Fatalf("%s: the child's environment is %q", name, got)
		}
	}
	// A spawn that fails leaves no token behind to be claimed.
	live := links.Active()
	_, err := s.spawn(t, wire.ProcessSpawnParams{ID: newID(), Argv: []string{filepath.Join(s.home, "no-such-binary")}})
	wantCode(t, err, wire.CodeBadParams, "a missing binary")
	if links.Active() != live {
		t.Fatalf("%d tokens are live after a failed spawn, %d before", links.Active(), live)
	}
	// Without the link service there is no token at all, even if the login environment has one
	// (that one is the user's own business).
	s.Links = nil
	if got := s.env(t, wire.ProcessSpawnParams{}); got[openurl.EnvToken] != "from-the-login-environment" {
		t.Fatalf("with links off the child's token is %q", got[openurl.EnvToken])
	}
}

func TestSpawnChecksWhatItIsAsked(t *testing.T) {
	s := newService(t)
	argv := stand("cwd")
	for _, tc := range []struct {
		what string
		p    wire.ProcessSpawnParams
		code int
	}{
		{"no id", wire.ProcessSpawnParams{Argv: argv}, wire.CodeBadParams},
		{"no argv", wire.ProcessSpawnParams{ID: "x"}, wire.CodeBadParams},
		{"an empty argv", wire.ProcessSpawnParams{ID: "x", Argv: []string{}}, wire.CodeBadParams},
		{"an empty command", wire.ProcessSpawnParams{ID: "x", Argv: []string{""}}, wire.CodeBadParams},
		{"a pty with no columns", wire.ProcessSpawnParams{ID: "x", Argv: argv, Pty: &wire.PtySize{Rows: 24}}, wire.CodeBadParams},
		{"a pty with no rows", wire.ProcessSpawnParams{ID: "x", Argv: argv, Pty: &wire.PtySize{Cols: 80}}, wire.CodeBadParams},
		{"a pty with a negative size", wire.ProcessSpawnParams{ID: "x", Argv: argv, Pty: &wire.PtySize{Cols: -80, Rows: 24}}, wire.CodeBadParams},
		{"a directory outside home", wire.ProcessSpawnParams{ID: "x", Argv: argv, Cwd: wire.Ptr("/")}, wire.CodeBadParams},
		{"a directory above home", wire.ProcessSpawnParams{ID: "x", Argv: argv, Cwd: wire.Ptr("~/..")}, wire.CodeBadParams},
	} {
		_, err := s.spawn(t, tc.p)
		wantCode(t, err, tc.code, tc.what)
	}
	if got := s.Manager.List(); len(got) != 0 || s.mux.Len() != 0 || len(s.conn.all()) != 0 {
		t.Fatalf("refused spawns left %d processes and %d channels", len(got), s.mux.Len())
	}

	// By default a process runs in the home directory, and its output starts only after the
	// answer that names its channels.
	call := &rpc.Call{Ctx: context.Background(), Mux: s.mux}
	res, err := s.Spawn(call, &wire.ProcessSpawnParams{ID: "home", Argv: argv})
	must(t, err)
	p, err := s.Manager.Get("home")
	must(t, err)
	if res.ID != "home" || res.PID != int64(p.PID) || res.Channels.Stdout == nil || res.Channels.Stderr == nil || res.Channels.Stdin != nil || res.Channels.TTY != nil {
		t.Fatalf("the answer is %+v", res)
	}
	waitExit(t, p)
	output(t, p, Stdout)
	if got := s.conn.all(); len(got) != 0 {
		t.Fatalf("output went out before the answer: %s", s.conn.summary())
	}
	call.RunAfter()
	if got := strings.TrimSpace(s.stdout(t, res)); got != s.home {
		t.Fatalf("the process ran in %q, want the home directory %s", got, s.home)
	}
	// Outside home only when the caller says so.
	outside, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	res, err = s.spawn(t, wire.ProcessSpawnParams{ID: "outside", Argv: argv, Cwd: &outside, AllowOutsideHome: wire.Ptr(true)})
	must(t, err)
	if got := strings.TrimSpace(s.stdout(t, res)); got != outside {
		t.Fatalf("the process ran in %q, want %s", got, outside)
	}
}

func TestTheOtherMethodsNameAProcessThatExists(t *testing.T) {
	s := newService(t)
	call := &rpc.Call{Ctx: context.Background(), Mux: s.mux}
	_, err := s.Kill(call, &wire.ProcessKillParams{ID: "nobody"})
	wantCode(t, err, wire.CodeNotFound, "process.kill")
	_, err = s.Stdin(call, &wire.ProcessStdinParams{ID: "nobody", Data: b64("x")})
	wantCode(t, err, wire.CodeNotFound, "process.stdin")
	_, err = s.StdinClose(call, &wire.ProcessRef{ID: "nobody"})
	wantCode(t, err, wire.CodeNotFound, "process.stdin.close")
	_, err = s.Resize(call, &wire.ProcessResizeParams{ID: "nobody", Cols: 80, Rows: 24})
	wantCode(t, err, wire.CodeNotFound, "process.resize")
	_, err = s.Reattach(call, &wire.ProcessReattachParams{ID: "nobody"})
	wantCode(t, err, wire.CodeNotFound, "process.reattach")
	if list, err := s.List(call, nil); err != nil || list.Processes == nil || len(list.Processes) != 0 {
		t.Fatalf("process.list with nothing running: %+v, %v", list, err)
	}

	res, err := s.spawn(t, wire.ProcessSpawnParams{ID: "cat", Argv: stand("cat"), Stdin: wire.Ptr(true)})
	must(t, err)
	term, err := s.spawn(t, wire.ProcessSpawnParams{ID: "term", Argv: stand("tty"), Pty: &wire.PtySize{Cols: 80, Rows: 24}})
	must(t, err)
	if term.Channels.TTY == nil || term.Channels.Stdout != nil || term.Channels.Stdin != nil {
		t.Fatalf("a terminal's channels: %+v", term.Channels)
	}

	// Bad arguments are refused and change nothing.
	for _, sig := range []string{"0", "-9", "NOPE", "9;15"} {
		_, err = s.Kill(call, &wire.ProcessKillParams{ID: "cat", Signal: &sig})
		wantCode(t, err, wire.CodeBadParams, "process.kill with signal "+sig)
	}
	_, err = s.Stdin(call, &wire.ProcessStdinParams{ID: "cat", Data: "not base64!"})
	wantCode(t, err, wire.CodeBadParams, "process.stdin with bad data")
	_, err = s.Stdin(call, &wire.ProcessStdinParams{ID: "cat", Data: b64("x"), Offset: wire.Ptr[int64](5)})
	wantCode(t, err, wire.CodeBadParams, "process.stdin past the stream")
	for _, size := range [][2]int64{{0, 24}, {80, 0}, {-1, 24}, {65536, 24}, {80, 65536}, {1 << 40, 1 << 40}} {
		_, err = s.Resize(call, &wire.ProcessResizeParams{ID: "term", Cols: size[0], Rows: size[1]})
		wantCode(t, err, wire.CodeBadParams, "process.resize to an impossible size")
	}
	_, err = s.Resize(call, &wire.ProcessResizeParams{ID: "cat", Cols: 80, Rows: 24})
	wantCode(t, err, wire.CodeConflict, "process.resize without a pty")
	_, err = s.Reattach(call, &wire.ProcessReattachParams{ID: "cat", Offsets: &wire.ProcessOffsets{Stdout: wire.Ptr[int64](99)}})
	wantCode(t, err, wire.CodeBadParams, "process.reattach past the end")
	cat, _ := s.Manager.Get("cat")
	if !cat.Running() || cat.StdinPos() != 0 || !cat.Attached() {
		t.Fatalf("refused calls changed the process: running %v, stdin %d, attached %v", cat.Running(), cat.StdinPos(), cat.Attached())
	}

	// The good ones do what they say.
	in, err := s.Stdin(call, &wire.ProcessStdinParams{ID: "cat", Data: b64("hello\n")})
	if err != nil || in.Applied != 6 || in.Offset != 6 {
		t.Fatalf("process.stdin: %+v, %v", in, err)
	}
	in, err = s.Stdin(call, &wire.ProcessStdinParams{ID: "cat", Data: b64("hello\nbye\n"), Offset: wire.Ptr[int64](0), EOF: wire.Ptr(true)})
	if err != nil || in.Applied != 4 || in.Offset != 10 {
		t.Fatalf("process.stdin resent with more: %+v, %v", in, err)
	}
	if got := s.stdout(t, res); got != "hello\nbye\neof after 10\n" {
		t.Fatalf("the child read %q", got)
	}
	if ok, err := s.Resize(call, &wire.ProcessResizeParams{ID: "term", Cols: 65535, Rows: 1}); err != nil || !ok.Ok {
		t.Fatalf("process.resize: %v", err)
	}
	list, err := s.List(call, nil)
	must(t, err)
	_, err = s.Stdin(call, &wire.ProcessStdinParams{ID: "term", Data: b64("size?\n")})
	must(t, err)
	s.conn.until(t, "the terminal to report its size", func() bool {
		return strings.Contains(s.conn.stream(t, term.Channels.TTY).data, `got "size?" at 65535x1`)
	})
	var ids []string
	for _, info := range list.Processes {
		ids = append(ids, info.ID)
		if info.ID == "term" && (!info.Running || !info.Pty || !info.Attached || info.ExitCode != nil) {
			t.Fatalf("the terminal is listed as %+v", info)
		}
		if info.ID == "cat" && (info.Running || wire.Val(info.ExitCode, -1) != 0 || info.Attached) {
			t.Fatalf("the finished process is listed as %+v", info)
		}
	}
	sort.Strings(ids)
	if !reflect.DeepEqual(ids, []string{"cat", "term"}) {
		t.Fatalf("process.list names %v", ids)
	}
	if ok, err := s.Kill(call, &wire.ProcessKillParams{ID: "term", Signal: wire.Ptr("SIGHUP")}); err != nil || !ok.Ok {
		t.Fatalf("process.kill: %v", err)
	}
	s.stdout(t, term)
	for _, e := range s.conn.exits() {
		if e.ID == "term" && (e.ExitCode != -1 || wire.Val(e.Signal, "") != "HUP") {
			t.Fatalf("the terminal's exit: %+v", e)
		}
	}
	// Killing what has already exited is fine, and reattaching to it replays and reports again.
	if _, err := s.Kill(call, &wire.ProcessKillParams{ID: "term", Signal: wire.Ptr("KILL")}); err != nil {
		t.Fatalf("process.kill on an exited process: %v", err)
	}
	again := &rpc.Call{Ctx: context.Background(), Mux: s.mux}
	re, err := s.Reattach(again, &wire.ProcessReattachParams{ID: "cat", Offsets: &wire.ProcessOffsets{Stdout: wire.Ptr[int64](6)}})
	must(t, err)
	if re.Running || wire.Val(re.ExitCode, -1) != 0 || wire.Val(re.Offsets.Stdout, -1) != 6 || re.Channels.Stdout == nil || re.Channels.Stdin != nil {
		t.Fatalf("process.reattach after exit: %+v", re)
	}
	again.RunAfter()
	s.conn.until(t, "the replay to finish", func() bool { return s.conn.stream(t, re.Channels.Stdout).eof })
	if got := s.conn.stream(t, re.Channels.Stdout); got.data != "bye\neof after 10\n" || got.base != 6 {
		t.Fatalf("the replay carried %+v", got)
	}
}
