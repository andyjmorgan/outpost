//go:build unix

// They check callers by their Unix process ancestry, with shell children and file modes.

package localmcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/harness/codex"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// tree is a fake process table: pid -> parent, each with a start time.
type tree struct {
	mu     sync.Mutex
	parent map[int]int
	start  map[int]uint64
}

func (t *tree) Parent(pid int) (int, uint64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.parent[pid]
	if !ok {
		return 0, 0, errors.New("no such process")
	}
	return p, t.start[pid], nil
}

func (t *tree) set(pid, parent int, start uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.parent[pid], t.start[pid] = parent, start
}

// spawns tracks a claude session (pid 100, its MCP bridge 101 under it) and a terminal (200,
// a shell 201 under it); the connecting pid is whatever peer holds.
func spawns(peer *int) (*openurl.Service, *tree) {
	tr := &tree{parent: map[int]int{}, start: map[int]uint64{}}
	for pid, parent := range map[int]int{100: 10, 101: 100, 200: 10, 201: 200, 300: 10, 10: 1} {
		tr.set(pid, parent, uint64(pid))
	}
	s := &openurl.Service{Parent: tr.Parent, Peer: func(net.Conn) (int, error) { return *peer, nil }}
	s.Bind(s.Mint(localmcp.SessionHint+"abc"), 100)
	s.Bind(s.Mint("terminal:t1"), 200)
	return s, tr
}

func TestTheGuardAdmitsSessionsAndRefusesEverythingElse(t *testing.T) {
	var peer int
	sp, tr := spawns(&peer)
	var logs []string
	var lmu sync.Mutex
	srv := &localmcp.Server{Spawns: sp, Logf: func(f string, a ...any) {
		lmu.Lock()
		defer lmu.Unlock()
		logs = append(logs, f)
	}}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	// The session's own MCP bridge, a child of the session process.
	peer = 101
	if who, err := srv.Check(a); err != nil || who != localmcp.SessionHint+"abc" {
		t.Fatalf("a session's bridge: %q %v", who, err)
	}
	// A shell in an Outpost terminal, and a process the agent never started.
	for _, pid := range []int{201, 300} {
		peer = pid
		if _, err := srv.Check(a); !errors.Is(err, openurl.ErrRefused) {
			t.Fatalf("pid %d was let in: %v", pid, err)
		}
	}
	if srv.Refusals() != 2 || len(logs) != 2 || !strings.Contains(logs[0], "refused a caller") {
		t.Fatalf("refusals %d, logs %q", srv.Refusals(), logs)
	}
	// A pid reused by another process (a new start time) no longer counts as the session.
	tr.set(100, 10, 999)
	peer = 101
	if _, err := srv.Check(a); err == nil {
		t.Fatal("a reused pid was let in")
	}
}

// After the agent restarts it tracks the new session processes it starts; the session's
// harness restarting gets a new process under a new spawn, and is let in again.
func TestTheGuardFollowsRestarts(t *testing.T) {
	var peer int
	sp, tr := spawns(&peer)
	srv := &localmcp.Server{Spawns: sp}
	a, _ := net.Pipe()
	defer a.Close()
	// The harness restarts: pid 100 exits, 400 replaces it with a bridge 401.
	sp.RevokePID(100)
	tr.set(400, 10, 400)
	tr.set(401, 400, 401)
	sp.Bind(sp.Mint(localmcp.SessionHint+"abc"), 400)
	peer = 401
	if _, err := srv.Check(a); err != nil {
		t.Fatalf("after the harness restarted: %v", err)
	}
	peer = 101
	if _, err := srv.Check(a); err == nil {
		t.Fatal("the old process is still let in")
	}
	// A new agent process starts with nothing tracked: everything is refused until it spawns.
	fresh := &localmcp.Server{Spawns: &openurl.Service{Parent: tr.Parent, Peer: func(net.Conn) (int, error) { return 401, nil }}}
	if _, err := fresh.Check(a); err == nil {
		t.Fatal("a fresh agent let in a session it did not start")
	}
}

func TestTheGuardIsOffWithTheSwitch(t *testing.T) {
	var peer = 101
	sp, _ := spawns(&peer)
	on := false
	srv := &localmcp.Server{Spawns: sp, Enabled: func() bool { return on }}
	a, _ := net.Pipe()
	defer a.Close()
	if _, err := srv.Check(a); !errors.Is(err, localmcp.ErrOff) {
		t.Fatalf("with localMcp off: %v", err)
	}
	if srv.Launch("/bin/outpost-host") != nil {
		t.Fatal("named agents are given outpost-local before it listens")
	}
	_, path := listen(t, srv)
	if srv.Launch("/bin/outpost-host") != nil {
		t.Fatal("named agents are given outpost-local with localMcp off")
	}
	on = true
	if _, err := srv.Check(a); err != nil {
		t.Fatalf("with localMcp on: %v", err)
	}
	if got := srv.Launch("/bin/outpost-host"); !slices.Equal(got, localmcp.Command("/bin/outpost-host", path)) {
		t.Fatalf("launch: %v", got)
	}
}

// The real kernel lookup: this test process connects to itself, and is let in while it runs
// under a tracked session spawn (here, itself), and refused otherwise.
func TestTheGuardReadsTheKernel(t *testing.T) {
	sp := &openurl.Service{}
	srv, path := listen(t, &localmcp.Server{Spawns: sp, Router: rpc.NewRouter()})
	_ = srv
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	refused := readLine(t, c)
	if !strings.Contains(refused, "refused this caller") {
		t.Fatalf("an untracked process: %s", refused)
	}
	sp.Bind(sp.Mint(localmcp.SessionHint+"me"), os.Getpid())
	cs := connect(t, path)
	if _, err := cs.ListTools(context.Background(), nil); err != nil {
		t.Fatalf("a tracked session: %v", err)
	}
}

func readLine(t *testing.T, c net.Conn) string {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b, _ := io.ReadAll(c)
	return string(b)
}

func listen(t *testing.T, s *localmcp.Server) (*localmcp.Server, string) {
	t.Helper()
	// Unix socket paths are short; t.TempDir can be too long.
	dir, err := os.MkdirTemp("", "lmcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "run", "mcp.sock")
	if err := s.Listen(path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Serve(ctx)
	return s, path
}

// connect is a named agent's harness: it runs the bridge, and talks MCP over its stdio.
func connect(t *testing.T, path string) *mcp.ClientSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_ = localmcp.Bridge(path, inR, outW)
		outW.Close()
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "harness"}, nil).Connect(context.Background(), &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestNotifyOperatorOverStdio(t *testing.T) {
	var calls atomic.Int32
	_, path := listen(t, &localmcp.Server{NotifyOperator: func(context.Context, wire.HostNotifyOperatorParams) error {
		if calls.Add(1) == 1 {
			return nil
		}
		return errors.New("no Outpost device registered")
	}})
	cs := connect(t, path)
	for _, tc := range []struct {
		want    string
		isError bool
	}{{"Notification queued.", false}, {"no Outpost device registered", true}} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "notify_operator", Arguments: struct{}{}})
		if err != nil || res.IsError != tc.isError || len(res.Content) != 1 {
			t.Fatalf("notify_operator: %+v %v", res, err)
		}
		if got := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(got, tc.want) {
			t.Fatalf("notify_operator: %q, want %q", got, tc.want)
		}
	}
}

func TestNotifyOperatorMessageUsesCallingSession(t *testing.T) {
	const id = "ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"
	sp := &openurl.Service{}
	sp.Bind(sp.Mint(localmcp.SessionHint+id), os.Getpid())
	sent := make(chan wire.HostNotifyOperatorParams, 4)
	_, path := listen(t, &localmcp.Server{Spawns: sp, NotifyOperator: func(_ context.Context, p wire.HostNotifyOperatorParams) error {
		sent <- p
		return nil
	}})
	cs := connect(t, path)
	msg := strings.Repeat("🟢", 200)
	params := func(args map[string]string) *mcp.CallToolParams {
		return &mcp.CallToolParams{Name: "notify_operator", Arguments: args}
	}
	for _, args := range []map[string]string{{"message": msg}, {}} {
		if res, err := cs.CallTool(t.Context(), params(args)); err != nil || res.IsError {
			t.Fatalf("notify_operator: %+v %v", res, err)
		}
		p := <-sent
		// A caller that names no kind needs the user: it is never quietly made less urgent.
		if wire.Val(p.SessionID, "") != id || wire.Val(p.Message, "") != args["message"] || wire.Val(p.Kind, "") != wire.NoticeKindSteer {
			t.Fatalf("unexpected notification: %+v", p)
		}
	}
	for _, kind := range []wire.NoticeKind{wire.NoticeKindInfo, wire.NoticeKindSteer} {
		if res, err := cs.CallTool(t.Context(), params(map[string]string{"message": "Nightly job finished.", "kind": string(kind)})); err != nil || res.IsError {
			t.Fatalf("notify_operator: %+v %v", res, err)
		}
		if p := <-sent; wire.Val(p.Kind, "") != kind {
			t.Fatalf("kind %s arrived as %+v", kind, p)
		}
	}
	if res, err := cs.CallTool(t.Context(), params(map[string]string{"kind": "loud"})); err == nil && !res.IsError {
		t.Fatal("an unknown kind was accepted")
	}
	for _, args := range []map[string]string{{"sessionId": id}, {"hostId": "other"}, {"message": msg + "!"}, {"message": " "}, {"message": "a\nb"}} {
		if res, err := cs.CallTool(t.Context(), params(args)); err == nil && !res.IsError {
			t.Fatal("invalid notification accepted")
		}
	}
	if len(sent) != 0 {
		t.Fatal("invalid call reached the relay")
	}
}

// A named agent reaches this machine's tools with no sign-in, acting as the local caller.
func TestANamedAgentUsesTheToolsWithNoSignIn(t *testing.T) {
	router := rpc.NewRouter()
	var seen rpc.Caller
	var mu sync.Mutex
	router.Handle(wire.MethodCommand, func(c *rpc.Call) (any, error) {
		mu.Lock()
		seen = c.Caller
		mu.Unlock()
		return map[string]any{}, nil
	}, true)
	// An admin-scoped method, as the account's settings are.
	router.Handle(wire.MethodGrantsList, func(*rpc.Call) (any, error) { return map[string]any{}, nil }, true)
	srv := &localmcp.Server{Router: router, DeviceID: "box1", Version: "test",
		Hello: func() wire.HostHelloParams {
			return wire.HostHelloParams{Hostname: "studio", OS: "linux", Arch: "amd64"}
		}}
	_, path := listen(t, srv)
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode: %v %v", fi.Mode(), err)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("socket dir mode: %v %v", fi.Mode(), err)
	}
	cs := connect(t, path)
	ctx := context.Background()
	if name := cs.InitializeResult().ServerInfo.Name; name != mcptools.LocalName {
		t.Fatalf("server name %q", name)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	if !slices.Contains(names, "machines_list") || !slices.Contains(names, "agent_wake") {
		t.Fatalf("device tools: %v", names)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "machines_list", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("machines_list: %v %+v", err, res)
	}
	var out mcptools.Machines
	raw, _ := json.Marshal(res.StructuredContent)
	json.Unmarshal(raw, &out)
	if len(out.Machines) != 1 || out.Machines[0].ID != "box1" || out.Machines[0].Name != "studio" || out.Machines[0].Error != "" {
		t.Fatalf("machines: %+v", out)
	}
	if out.Machines[0].Access != mcptools.AccessGranted || !slices.Contains(out.Machines[0].Scopes, "terminal") {
		t.Fatalf("machine access: %+v", out.Machines[0])
	}
	// Routed methods run as the local caller.
	c := srv.Dial()
	defer c.Close()
	if err := c.Call(ctx, wire.MethodCommand, map[string]any{"kind": "noop"}, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen.Kind != rpc.CallerLocal || seen.Device != "box1" || seen.Has("admin") || !seen.Has("steer") {
		t.Fatalf("the call ran as %+v", seen)
	}
	// Admin methods are refused to the local caller.
	if err := c.Call(ctx, wire.MethodGrantsList, nil, nil); err == nil || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("an admin method: %v", err)
	}
}

func TestASecondAgentDoesNotStealTheSocket(t *testing.T) {
	_, path := listen(t, &localmcp.Server{Router: rpc.NewRouter()})
	if err := (&localmcp.Server{}).Listen(path); err == nil {
		t.Fatal("a second agent took over a live socket")
	}
	// A stale socket (nobody serving) is replaced.
	dir, _ := os.MkdirTemp("", "lmcp")
	defer os.RemoveAll(dir)
	stale := filepath.Join(dir, "mcp.sock")
	ln, _ := net.Listen("unix", stale)
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	s := &localmcp.Server{}
	if err := s.Listen(stale); err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
}

func TestTheBridgeSaysWhenNothingIsServing(t *testing.T) {
	err := localmcp.Bridge(filepath.Join(t.TempDir(), "none.sock"), bytes.NewReader(nil), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("%v", err)
	}
}

func TestTheSocketIsPerStateDirectory(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	a, b := localmcp.SocketPath("/home/u/.config/outpost-host"), localmcp.SocketPath("/tmp/test-agent")
	if a == b {
		t.Fatalf("two agents share %s", a)
	}
	if cmd := localmcp.Command("/bin/outpost-host", a); !slices.Equal(cmd, []string{"/bin/outpost-host", "mcp", "--socket", a}) {
		t.Fatalf("command: %v", cmd)
	}
}

// A client already connected to local MCP sees each new account choice, including the
// default when it connects to an older server with no OpenCode field.
func TestLocalMCPOpenCodeUsesAccountChoice(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	_, path := listen(t, &localmcp.Server{Router: rpc.NewRouter(), DeviceID: "box1", Directory: d, Hello: func() wire.HostHelloParams {
		return wire.HostHelloParams{Opencode: &wire.ToolVersion{Version: "1.19.6", PermissionModes: []wire.SessionMode{wire.SessionModeAsk}}}
	}})
	cs := connect(t, path)
	for _, on := range []*bool{nil, wire.Ptr(true), wire.Ptr(false), wire.Ptr(true), nil} {
		if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", OpenCode: on, LocalMCP: true}); err != nil {
			t.Fatal(err)
		}
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "machines_list", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("machines: %v %+v", err, res)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		var out mcptools.Machines
		if err := json.Unmarshal(raw, &out); err != nil || len(out.Machines) != 1 {
			t.Fatalf("machines: %s", raw)
		}
		if slices.Contains(out.Machines[0].Harnesses, "opencode") != (on != nil && *on) {
			t.Fatalf("discovery: %s", raw)
		}
	}
}

// Pi follows its own account choice, also under an open connection, and is off when an older
// server leaves the field out. A CLI too old to report modes is never offered.
func TestLocalMCPPiUsesAccountChoice(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	modes := []wire.SessionMode{wire.SessionModeAsk}
	_, path := listen(t, &localmcp.Server{Router: rpc.NewRouter(), DeviceID: "box1", Directory: d, Hello: func() wire.HostHelloParams {
		return wire.HostHelloParams{Pi: &wire.ToolVersion{Version: "1.9.1", PermissionModes: modes}}
	}})
	cs := connect(t, path)
	harnesses := func() []string {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "machines_list", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("machines: %v %+v", err, res)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		var out mcptools.Machines
		if err := json.Unmarshal(raw, &out); err != nil || len(out.Machines) != 1 {
			t.Fatalf("machines: %s", raw)
		}
		return out.Machines[0].Harnesses
	}
	for _, step := range []struct{ pi, openCode *bool }{
		{nil, nil}, {wire.Ptr(true), nil}, {wire.Ptr(false), wire.Ptr(true)}, {wire.Ptr(true), wire.Ptr(false)}, {nil, wire.Ptr(true)},
	} {
		if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Pi: step.pi, OpenCode: step.openCode, LocalMCP: true}); err != nil {
			t.Fatal(err)
		}
		if got := harnesses(); slices.Contains(got, "pi") != (step.pi != nil && *step.pi) {
			t.Fatalf("discovery with pi %v: %v", step.pi, got)
		}
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Pi: wire.Ptr(true), LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	modes = nil
	if got := harnesses(); slices.Contains(got, "pi") {
		t.Fatalf("a CLI without modes is offered: %v", got)
	}
}

// usage_read reports limits with no switch. A snapshot that says otherwise changes nothing.
// The provider seat is not part of the answer.
func TestLocalMCPUsageDoesNotFollowASwitch(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	r := rpc.NewRouter()
	r.Handle(wire.MethodUsageRead, rpc.Typed(func(_ *rpc.Call, p *wire.HarnessParams) (wire.UsageReadResult, error) {
		return wire.UsageReadResult{AccountKey: wire.Ptr("seat-secret"), Plan: wire.Ptr("max"), FetchedAt: "2026-12-01T00:00:00Z",
			Limits: []wire.CatalogLimit{{ID: "five_hour", Label: "Session", UsedPercent: 12, ResetsAt: wire.Ptr("2026-12-02T00:00:00Z")}}}, nil
	}), false)
	_, path := listen(t, &localmcp.Server{Router: r, DeviceID: "box1", Directory: d, Hello: func() wire.HostHelloParams {
		return wire.HostHelloParams{Hostname: "box", Claude: &wire.ToolVersion{Version: "2.1.0", Profiles: []string{"work"}}}
	}})
	cs := connect(t, path)
	call := func() (string, bool) {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "usage_read", Arguments: map[string]any{"harness": "claude"}})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(res)
		return string(raw), res.IsError
	}
	listed, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(listed.Tools))
	for i, tl := range listed.Tools {
		names[i] = tl.Name
	}
	if !slices.Contains(names, "usage_read") {
		t.Fatal("usage_read is not listed")
	}
	body, isErr := call()
	if isErr || strings.Contains(body, "seat-secret") || strings.Contains(body, "accountKey") || !strings.Contains(body, `"plan":"max"`) || !strings.Contains(body, `"profile":"work"`) || !strings.Contains(body, `"name":"Session"`) {
		t.Fatalf("before a snapshot: %s", body)
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", MCPUsage: wire.Ptr(false), LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	body, isErr = call()
	if isErr || strings.Contains(body, "seat-secret") || !strings.Contains(body, `"plan":"max"`) {
		t.Fatalf("snapshot false: %s", body)
	}
}

func TestHandoffDiscoveryFollowsLabsOnOpenConnections(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	sp := &openurl.Service{}
	sp.Bind(sp.Mint(localmcp.SessionHint+"ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"), os.Getpid())
	_, path := listen(t, &localmcp.Server{DeviceID: "box1", Directory: d, Spawns: sp,
		Handoff: func(context.Context, string, func(wire.Session, func() error) error) error { return nil },
	})
	cs := connect(t, path)
	for _, on := range []*bool{nil, wire.Ptr(true), wire.Ptr(false)} {
		if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", AgentMigration: on, LocalMCP: true}); err != nil {
			t.Fatal(err)
		}
		list, err := cs.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "session_handoff" }) != wire.Val(on, false) {
			t.Errorf("wrong handoff visibility for %v", on)
		}
	}
}

// Turning the switch off stops tool calls on connections already open.
func TestTurningTheSwitchOffStopsOpenConnections(t *testing.T) {
	var on atomic.Bool
	on.Store(true)
	_, path := listen(t, &localmcp.Server{Router: rpc.NewRouter(), DeviceID: "box1", Enabled: on.Load})
	cs := connect(t, path)
	ctx := context.Background()
	if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "machines_list", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Fatalf("on: %v %+v", err, res)
	}
	on.Store(false)
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "machines_list", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatal("a tool call ran with localMcp off")
	}
}

// Named agents see the account's other machines (reached machine to machine), who they are,
// and the account's GitHub repositories, all with no sign-in.
func TestTheDeviceServerReachesSiblingsWhoamiAndGitHub(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 1, LocalMCP: true, Relay: wire.Ptr(true), SiblingAccess: true,
		Siblings: []wire.DirectorySibling{{DeviceID: "box2", Name: "studio", NoisePub: strings.Repeat("ab", 32), Level: "view"}}}); err != nil {
		t.Fatal(err)
	}
	var dialled string
	var asked wire.GithubListParams
	srv := &localmcp.Server{Router: rpc.NewRouter(), DeviceID: "box1", Owner: "alice", Directory: d,
		Dialer: func(_ context.Context, id, _ string) (mcptools.Conn, error) {
			dialled = id
			return nil, errors.New("studio is offline")
		},
		GitHub: func(_ context.Context, p wire.GithubListParams) (json.RawMessage, error) {
			asked = p
			return json.RawMessage(`{"repos":[{"fullName":"acme/widget"}]}`), nil
		}}
	_, path := listen(t, srv)
	cs := connect(t, path)
	ctx := context.Background()
	call := func(name string, args any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			raw, _ := json.Marshal(res)
			t.Fatalf("%s: %v %s", name, err, raw)
		}
		var out map[string]any
		raw, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(raw, &out)
		return out
	}
	machines, _ := json.Marshal(call("machines_list", map[string]any{})["machines"])
	if !strings.Contains(string(machines), `"studio"`) || !strings.Contains(string(machines), "studio is offline") || dialled != "box2" {
		t.Fatalf("machines: %s (dialled %q)", machines, dialled)
	}
	if who := call("whoami", map[string]any{}); who["subject"] != "alice" || who["keyId"] != "local:box1" {
		t.Fatalf("whoami: %v", who)
	}
	call("github_repos_list", map[string]any{"query": "wid"})
	if asked.Kind != wire.KindRepos || wire.Val(asked.Query, "") != "wid" {
		t.Fatalf("github asked %+v", asked)
	}
	// With machine-to-machine access off, only this machine is listed.
	d.Apply(wire.DirectorySnapshotParams{Owner: "alice", Revision: 2, LocalMCP: true})
	machines, _ = json.Marshal(call("machines_list", map[string]any{})["machines"])
	if strings.Contains(string(machines), "studio") {
		t.Fatalf("listed a sibling with the switch off: %s", machines)
	}
}

// What a Codex session outside full access calls without being asked is exactly the tools this
// server marks as only reading, and notify_operator. A tool that acts (starts, steers, answers
// or stops a session, or changes a named agent) is never on that list, and a new tool is asked
// about until it is placed on it.
func TestCodexOutsideFullAccessIsAskedAboutEveryToolThatActs(t *testing.T) {
	// With the account's Inbox on, so the question tools are served too.
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", LocalMCP: true, Inbox: wire.Ptr(true)}); err != nil {
		t.Fatal(err)
	}
	_, path := listen(t, &localmcp.Server{Directory: d, NotifyOperator: func(context.Context, wire.HostNotifyOperatorParams) error { return nil }})
	tools, err := connect(t, path).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	approved := codex.AutoApproved()
	// These act, but reach nobody but the owner.
	ownerOnly := []string{"notify_operator", "question_ask", "question_withdraw"}
	served := map[string]bool{}
	for _, tl := range tools.Tools {
		served[tl.Name] = true
		reads := tl.Annotations != nil && tl.Annotations.ReadOnlyHint
		switch auto := slices.Contains(approved, tl.Name); {
		case auto && !reads && !slices.Contains(ownerOnly, tl.Name):
			t.Errorf("%s acts, and Codex would call it without asking", tl.Name)
		case !auto && reads:
			t.Errorf("%s only reads, and Codex would ask before it", tl.Name)
		}
	}
	for _, name := range []string{"session_start", "session_send", "session_answer", "session_stop", "session_complete",
		"agent_create", "agent_profile", "agent_schedule", "agent_wake", "agent_delete"} {
		if !served[name] || slices.Contains(approved, name) {
			t.Errorf("%s: served %v, approved unasked %v", name, served[name], slices.Contains(approved, name))
		}
	}
	for _, name := range approved {
		if !served[name] {
			t.Errorf("%s is approved for Codex and is not a tool here", name)
		}
	}
}

type noopAdapter struct{}

func (noopAdapter) Harness() string                    { return "fake" }
func (noopAdapter) Capabilities() session.Capabilities { return session.Capabilities{} }
func (noopAdapter) Open(context.Context, session.Session) (session.Runtime, error) {
	return nil, errors.New("unused")
}

// An ordinary coding session connected over outpost-local can add, list and cancel its own
// wakes by omitting machine and session, while partial targets, other ordinary sessions,
// unattributed callers and recurring schedule edits are refused.
func TestOrdinarySessionSelfWakesOverLocalSocket(t *testing.T) {
	store, err := session.Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	svc := session.New(store, noopAdapter{})
	var tmu sync.Mutex
	timers := map[string]time.Time{}
	svc.ChangeWake = func(_ context.Context, token string, at *time.Time) error {
		tmu.Lock()
		defer tmu.Unlock()
		if at == nil {
			delete(timers, token)
		} else {
			timers[token] = *at
		}
		return nil
	}
	router := rpc.NewRouter()
	svc.Register(router)
	ctx := t.Context()

	startOrdinary := func(id string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work", "mode": session.ModeAsk})
		if _, err := svc.Execute(ctx, session.Command{ID: "start-" + id, Op: "session.start", Args: raw}); err != nil {
			t.Fatal(err)
		}
	}
	const selfID = "ses_ordinary_a"
	const otherID = "ses_ordinary_b"
	const namedID = "agent_navi"
	startOrdinary(selfID)
	startOrdinary(otherID)
	if _, err := svc.SaveAgent(ctx, namedID, "/work", session.AgentSettings{Name: "Navi", Job: "Watch", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}

	sp := &openurl.Service{}
	sp.Bind(sp.Mint(localmcp.SessionHint+selfID), os.Getpid())
	_, path := listen(t, &localmcp.Server{Router: router, DeviceID: "box1", Spawns: sp})
	cs := connect(t, path)

	callOK := func(c *mcp.ClientSession, name string, args any, out any) {
		t.Helper()
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			raw, _ := json.Marshal(res)
			t.Fatalf("%s(%v): %v %s", name, args, err, raw)
		}
		if out != nil {
			raw, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s unmarshal: %v", name, err)
			}
		}
	}
	callErr := func(c *mcp.ClientSession, name string, args any) string {
		t.Helper()
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return err.Error()
		}
		if !res.IsError {
			raw, _ := json.Marshal(res)
			t.Fatalf("%s(%v) unexpectedly succeeded: %s", name, args, raw)
		}
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok {
				return tc.Text
			}
		}
		return "error"
	}

	at1 := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	at2 := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)

	// Add two self-wakes with both machine and session omitted.
	var w1, w2 mcptools.AgentWakeResult
	callOK(cs, "agent_wake", map[string]any{"at": at1, "message": "check build"}, &w1)
	callOK(cs, "agent_wake", map[string]any{"at": at2, "message": "check deploy"}, &w2)
	if w1.ID == "" || w2.ID == "" || w1.ID == w2.ID {
		t.Fatalf("unexpected wake ids: %+v %+v", w1, w2)
	}

	// List self-wakes with both machine and session omitted.
	var listed mcptools.AgentScheduleResult
	callOK(cs, "agent_schedule", map[string]any{"action": "get"}, &listed)
	if listed.Schedule != nil || listed.Revision != "" || len(listed.Wakes) != 2 || listed.Wakes[0].ID != w1.ID || listed.Wakes[0].Message != "check build" || listed.Wakes[1].ID != w2.ID {
		t.Fatalf("self list: %+v", listed)
	}

	// Cancel one by ID, then cancel remaining, with both target fields omitted.
	var cancelled mcptools.AgentWakeResult
	callOK(cs, "agent_wake", map[string]any{"cancel": true, "id": w1.ID}, &cancelled)
	if cancelled.Cancelled == nil || *cancelled.Cancelled != 1 {
		t.Fatalf("cancel one: %+v", cancelled)
	}
	callOK(cs, "agent_wake", map[string]any{"cancel": true}, &cancelled)
	if cancelled.Cancelled == nil || *cancelled.Cancelled != 1 {
		t.Fatalf("cancel all remaining: %+v", cancelled)
	}

	// Explicit self-target also works for add, list and cancel.
	var wSelf mcptools.AgentWakeResult
	callOK(cs, "agent_wake", map[string]any{"machine": "box1", "session": selfID, "at": at1, "message": "explicit self"}, &wSelf)
	callOK(cs, "agent_schedule", map[string]any{"machine": "box1", "session": selfID, "action": "get"}, &listed)
	if len(listed.Wakes) != 1 || listed.Wakes[0].ID != wSelf.ID {
		t.Fatalf("explicit self list: %+v", listed)
	}
	callOK(cs, "agent_wake", map[string]any{"machine": "box1", "session": selfID, "cancel": true}, &cancelled)

	// Explicit named agent target still works for wakes and recurring schedules.
	var wNamed mcptools.AgentWakeResult
	callOK(cs, "agent_wake", map[string]any{"machine": "box1", "session": namedID, "at": at1, "message": "named wake"}, &wNamed)
	var namedSched mcptools.AgentScheduleResult
	callOK(cs, "agent_schedule", map[string]any{"machine": "box1", "session": namedID, "action": "set", "revision": "", "schedule": map[string]any{"kind": "daily", "time": "09:00", "zone": "UTC"}}, &namedSched)
	if namedSched.Schedule == nil || len(namedSched.Wakes) != 1 {
		t.Fatalf("named schedule: %+v", namedSched)
	}

	// Partial targets must be refused on agent_wake and agent_schedule get.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"agent_wake", map[string]any{"machine": "box1", "at": at1}},
		{"agent_wake", map[string]any{"session": selfID, "at": at1}},
		{"agent_wake", map[string]any{"machine": "box1", "cancel": true}},
		{"agent_wake", map[string]any{"session": selfID, "cancel": true}},
		{"agent_schedule", map[string]any{"machine": "box1", "action": "get"}},
		{"agent_schedule", map[string]any{"session": selfID, "action": "get"}},
	} {
		msg := callErr(cs, tc.tool, tc.args)
		if !strings.Contains(msg, "omit both") {
			t.Fatalf("partial %s(%v): %q", tc.tool, tc.args, msg)
		}
	}

	// Recurring edits on ordinary sessions (omitted or explicit) must be refused.
	daily := map[string]any{"kind": "daily", "time": "09:00", "zone": "UTC"}
	for _, args := range []map[string]any{
		{"action": "set", "schedule": daily},
		{"action": "cancel"},
		{"machine": "box1", "session": selfID, "action": "set", "schedule": daily},
		{"machine": "box1", "session": selfID, "action": "cancel"},
	} {
		callErr(cs, "agent_schedule", args)
	}

	// Targeting another ordinary session must be refused by the host.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"agent_wake", map[string]any{"machine": "box1", "session": otherID, "at": at1}},
		{"agent_wake", map[string]any{"machine": "box1", "session": otherID, "cancel": true}},
		{"agent_schedule", map[string]any{"machine": "box1", "session": otherID, "action": "get"}},
	} {
		msg := callErr(cs, tc.tool, tc.args)
		if !strings.Contains(msg, "own wakes") {
			t.Fatalf("wrong session %s: %q", tc.tool, msg)
		}
	}

	// Unattributed local caller (Spawns == nil): self-target and explicit ordinary target refused;
	// explicit named agent target still works.
	_, unattrPath := listen(t, &localmcp.Server{Router: router, DeviceID: "box1"})
	unattr := connect(t, unattrPath)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"agent_wake", map[string]any{"at": at1}},
		{"agent_wake", map[string]any{"cancel": true}},
		{"agent_schedule", map[string]any{"action": "get"}},
		{"agent_wake", map[string]any{"machine": "box1", "session": selfID, "at": at1}},
		{"agent_wake", map[string]any{"machine": "box1", "session": selfID, "cancel": true}},
		{"agent_schedule", map[string]any{"machine": "box1", "session": selfID, "action": "get"}},
	} {
		callErr(unattr, tc.tool, tc.args)
	}
	callOK(unattr, "agent_schedule", map[string]any{"machine": "box1", "session": namedID, "action": "get"}, &namedSched)
	if len(namedSched.Wakes) != 1 {
		t.Fatalf("unattributed named target failed: %+v", namedSched)
	}
}

// The group tools go through the machine's own connection (groups.*), and read the control
// plane's refusals: its codes, and with 409 the group as it is.
func TestTheDeviceServerReachesTheAccountsGroups(t *testing.T) {
	const canary = "CANARY-grp-31e0aa"
	group := map[string]any{"id": "grp_1", "name": canary, "revision": "rev_1", "createdAt": "2026-12-01T00:00:00Z", "updatedAt": "2026-12-01T00:00:00Z"}
	var asked []string
	off, stale := false, false
	srv := &localmcp.Server{Router: rpc.NewRouter(), DeviceID: "box1", Owner: "alice",
		Groups: func(_ context.Context, method string, params any) (json.RawMessage, error) {
			raw, _ := json.Marshal(params)
			asked = append(asked, method+" "+string(raw))
			if off {
				return nil, wire.Errorf(404, "groups are off for this account")
			}
			switch method {
			case wire.MethodGroupsList:
				return json.Marshal(map[string]any{"groups": []any{group}, "members": []any{map[string]string{"groupId": "grp_1", "hostId": "box1", "sessionId": "ses_1"}}})
			case wire.MethodGroupsRename:
				if stale {
					// As it arrives off the socket: data decoded into a map.
					return nil, &wire.Error{Code: 409, Message: "the group has changed", Data: group}
				}
				return json.Marshal(map[string]any{"id": "grp_1", "name": "Renamed", "revision": "rev_2"})
			case wire.MethodGroupsMember:
				return json.RawMessage(`{}`), nil
			}
			return nil, wire.Errorf(wire.CodeMethodNotFound, "method not found: %s", method)
		}}
	_, path := listen(t, srv)
	cs := connect(t, path)
	ctx := context.Background()
	call := func(name string, args any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			text, _ := json.Marshal(res.Content)
			return string(text), false
		}
		raw, _ := json.Marshal(res.StructuredContent)
		return string(raw), true
	}
	if out, ok := call("groups_list", map[string]any{}); !ok || !strings.Contains(out, `"sessions":[{"machine":`) || !strings.Contains(out, `"machineId":"box1","sessionId":"ses_1"`) {
		t.Fatalf("list: %s", out)
	}
	if out, ok := call("group_rename", map[string]any{"id": "grp_1", "name": "Renamed"}); !ok || out != `{"id":"grp_1","name":"Renamed"}` {
		t.Fatalf("rename: %s", out)
	}
	if out, ok := call("session_group", map[string]any{"machine": "box1", "session": "ses_1"}); !ok {
		t.Fatalf("take out: %s", out)
	}
	if want := `groups.member {"hostId":"box1","sessionId":"ses_1","groupId":null}`; asked[len(asked)-1] != want {
		t.Fatalf("asked %q, want %q", asked[len(asked)-1], want)
	}
	stale = true
	if out, ok := call("group_rename", map[string]any{"id": "grp_1", "name": "Again"}); ok || !strings.Contains(out, "changed") || strings.Contains(out, canary) {
		t.Fatalf("stale: %s", out)
	}
	off = true
	if out, ok := call("group_create", map[string]any{"name": "New"}); ok || !strings.Contains(out, "This server does not keep groups.") {
		t.Fatalf("off: %s", out)
	}
	// An older control plane does not know the calls.
	off = false
	if out, ok := call("group_create", map[string]any{"name": "New"}); ok || !strings.Contains(out, "does not keep groups") {
		t.Fatalf("old server: %s", out)
	}
}

func TestSessionStartReplyFollowsLabsOnOpenConnections(t *testing.T) {
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	sp := &openurl.Service{}
	sp.Bind(sp.Mint(localmcp.SessionHint+"ses_9da6c920-0d50-4fc6-8d01-dee465e4f184"), os.Getpid())
	_, path := listen(t, &localmcp.Server{DeviceID: "box1", Directory: d, Spawns: sp, SessionReply: d.SessionReplyEnabled})
	cs := connect(t, path)
	for _, on := range []*bool{nil, wire.Ptr(true), wire.Ptr(false)} {
		if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", SessionReply: on, LocalMCP: true}); err != nil {
			t.Fatal(err)
		}
		list, err := cs.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list.Tools, func(tool *mcp.Tool) bool { return tool.Name == "session_start" })
		if i < 0 {
			t.Fatal("session_start is not listed")
		}
		raw, _ := json.Marshal(list.Tools[i].InputSchema)
		if strings.Contains(string(raw), `"reply"`) != wire.Val(on, false) || !strings.Contains(string(raw), `"prompt"`) {
			t.Errorf("session_start schema with sessionReply %v: %s", on, raw)
		}
	}
	// Off, a caller that passes reply anyway is refused before anything starts.
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "session_start", Arguments: map[string]any{
		"machine": "box1", "agent": "claude", "folder": "/tmp", "prompt": "go", "reply": true}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(res); !res.IsError || !strings.Contains(string(raw), "Labs") {
		t.Fatalf("reply while off: %s", raw)
	}
}

// A named agent files a question over outpost-local. The asking session is the one the machine
// attributes the calling process to, the tools follow the account's Inbox switch on connections
// already open, and a coding session is refused.
func TestANamedAgentFilesAQuestionOverLocalSocket(t *testing.T) {
	store, err := session.Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	svc := session.New(store, noopAdapter{})
	d := &peer.Directory{Owner: "alice", DeviceID: "box1"}
	svc.Questions = d.InboxEnabled
	alerts := make(chan session.QuestionAlert, 4)
	svc.NotifyQuestion = func(_ context.Context, a session.QuestionAlert) error {
		alerts <- a
		return nil
	}
	router := rpc.NewRouter()
	svc.Register(router)
	ctx := t.Context()
	const namedID, workerID = "agent_llmops", "ses_worker"
	if _, err := svc.SaveAgent(ctx, namedID, "/work", session.AgentSettings{Name: "LLMOps", Job: "Evals", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"sessionId": workerID, "harness": "fake", "cwd": "/work", "mode": session.ModeAsk})
	if _, err := svc.Execute(ctx, session.Command{ID: "start-worker", Op: "session.start", Args: raw}); err != nil {
		t.Fatal(err)
	}
	serve := func(sessionID string) *mcp.ClientSession {
		sp := &openurl.Service{}
		sp.Bind(sp.Mint(localmcp.SessionHint+sessionID), os.Getpid())
		_, path := listen(t, &localmcp.Server{Router: router, DeviceID: "box1", Spawns: sp, Directory: d})
		return connect(t, path)
	}
	call := func(cs *mcp.ClientSession, name string, args any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out, _ := json.Marshal(res)
		return string(out), !res.IsError
	}
	listed := func(cs *mcp.ClientSession) int {
		t.Helper()
		list, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, tool := range list.Tools {
			if slices.Contains(mcptools.QuestionTools, tool.Name) {
				n++
			}
		}
		return n
	}
	question := map[string]any{"key": "evals-4bit", "title": "Move nightly evals to the 4-bit build?", "body": "Three nights are in.",
		"resume": "If switch: flip the job.", "recommended": "switch", "message": "LLMOps has a question",
		"options": []map[string]any{{"id": "switch", "label": "Switch tonight"}, {"id": "stay", "label": "Stay on 8-bit"}}}

	agent := serve(namedID)
	// Inbox off for the account: the tools are not offered, and a call is refused.
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", LocalMCP: true}); err != nil {
		t.Fatal(err)
	}
	if n := listed(agent); n != 0 {
		t.Fatalf("%d question tools listed with Inbox off", n)
	}
	if out, ok := call(agent, "question_ask", question); ok || !strings.Contains(out, "Inbox is not turned on") {
		t.Fatalf("question_ask with Inbox off: %s", out)
	}
	if err := d.Apply(wire.DirectorySnapshotParams{Owner: "alice", LocalMCP: true, Inbox: wire.Ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if n := listed(agent); n != len(mcptools.QuestionTools) {
		t.Fatalf("%d question tools listed with Inbox on", n)
	}

	out, ok := call(agent, "question_ask", question)
	if !ok || !strings.Contains(out, `"created":true`) {
		t.Fatalf("question_ask: %s", out)
	}
	alert := <-alerts
	if alert.SessionID != namedID || alert.Message != "LLMOps has a question" || alert.Title != question["title"] ||
		!strings.Contains(alert.Body, "1. **Switch tonight** (recommended)") {
		t.Fatalf("alert: %+v", alert)
	}
	if again, ok := call(agent, "question_ask", question); !ok || !strings.Contains(again, `"created":false`) || len(alerts) != 0 {
		t.Fatalf("the same question again: %s", again)
	}
	list, ok := call(agent, "questions_list", map[string]any{})
	if !ok || !strings.Contains(list, `"agent":"LLMOps"`) || !strings.Contains(list, `"id":"`+alert.QuestionID+`"`) || strings.Contains(list, "If switch") {
		t.Fatalf("questions_list: %s", list)
	}
	// The agent that asked reads its own note back. A coding session reads the question
	// without it, and may neither file nor withdraw one.
	read := map[string]any{"machine": "box1", "id": alert.QuestionID}
	if out, ok := call(agent, "question_read", read); !ok || !strings.Contains(out, "If switch: flip the job.") || !strings.Contains(out, `"type":"alerted"`) {
		t.Fatalf("question_read as the asker: %s", out)
	}
	worker := serve(workerID)
	if out, ok := call(worker, "question_read", read); !ok || strings.Contains(out, "If switch") || !strings.Contains(out, "Three nights are in.") {
		t.Fatalf("question_read as another session: %s", out)
	}
	if out, ok := call(worker, "question_ask", question); ok || !strings.Contains(out, "named agent") {
		t.Fatalf("a coding session asked: %s", out)
	}
	if out, ok := call(worker, "question_withdraw", map[string]any{"id": alert.QuestionID}); ok {
		t.Fatalf("a coding session withdrew: %s", out)
	}
	if out, ok := call(agent, "question_withdraw", map[string]any{"key": "evals-4bit"}); !ok || !strings.Contains(out, `"state":"withdrawn"`) {
		t.Fatalf("question_withdraw: %s", out)
	}
	if list, ok := call(agent, "questions_list", map[string]any{}); !ok || strings.Contains(list, alert.QuestionID) {
		t.Fatalf("a withdrawn question is still listed as open: %s", list)
	}
}
