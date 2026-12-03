package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/server"
)

// node is one of the owner's machines running the real agent, channel table, directory and
// connection, as outpost-host wires them.
type node struct {
	id    string
	home  string
	a     *agent.Agent
	table *peer.Table
	dir   *peer.Directory
	stop  context.CancelFunc
}

func startNode(t *testing.T, ctx context.Context, url, id string) *node {
	t.Helper()
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newAgent(t, home, url+"/api/v1/agents/stable-prompt")
	store := &peer.Store{Dir: filepath.Join(home, ".config", "outpost-host")}
	static, err := store.Identity()
	must(t, err)
	dir := &peer.Directory{Dir: store.Dir, Owner: "dev", DeviceID: id}
	table := &peer.Table{HostID: id, Static: static, Store: store, Router: a.Router, Info: a.Hello, Logf: t.Logf,
		Owner: "dev", Verifier: peer.DevVerifier{}, Directory: dir, AccessEvery: 50 * time.Millisecond}
	dir.Changed = table.SiblingsChanged
	c := conn.New(conn.Config{URL: "ws" + strings.TrimPrefix(url, "http") + "/api/v1/hosts/connect", DeviceID: id, Peers: table, Directory: dir,
		Hello: a.SafeHello, Backoff: []time.Duration{50 * time.Millisecond}, PingEvery: 200 * time.Millisecond, Logf: t.Logf,
		Prove: func(p wire.HostProveParams) (*wire.HostProveResult, error) { return peer.Prove(static, id, "dev", p) }})
	table.Report = c.Notify
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { c.Run(cctx); close(done) }()
	n := &node{id: id, home: home, a: a, table: table, dir: dir, stop: func() { cancel(); <-done }}
	t.Cleanup(n.stop)
	return n
}

type pair struct {
	t      *testing.T
	ctx    context.Context
	srv    *server.Server
	url    string
	a, b   *node
	before map[string]int64
}

func startPair(t *testing.T, siblingAccess bool) *pair {
	t.Helper()
	// A stand-in Claude CLI that answers, so started sessions open and shut down promptly.
	fakeBin = "../host/harness/claudecode/testdata/fakecli"
	t.Cleanup(func() { fakeBin = "../host/agent/testdata/fakebin" })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	srv := &server.Server{Auth: server.DevAuth{}, Devices: &server.MemoryStore{}, AutoEnrol: true, LocalMCP: true, SiblingAccess: siblingAccess,
		AccessFlush: 50 * time.Millisecond}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	p := &pair{t: t, ctx: ctx, srv: srv, url: hs.URL}
	p.a, p.b = startNode(t, ctx, hs.URL, "box-a"), startNode(t, ctx, hs.URL, "box-b")
	waitFor(t, "both machines to see each other", func() bool {
		return p.a.dir.Ready() && p.b.dir.Ready() && len(p.a.dir.Siblings()) == 1 && len(p.b.dir.Siblings()) == 1
	})
	return p
}

// setLevel sets what id's agents may do to the owner's other machines, as the Machines page
// does, and waits for the other machine to have it.
func (p *pair) setLevel(id, level string, other *node) {
	p.t.Helper()
	req, _ := http.NewRequest(http.MethodPut, p.url+"/api/v1/devices/"+id+"/level", strings.NewReader(`{"level":"`+level+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	must(p.t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		p.t.Fatalf("set level: %d", resp.StatusCode)
	}
	waitFor(p.t, other.id+" to have "+id+" at "+level, func() bool {
		s := other.dir.SiblingByID(id)
		return s != nil && s.Level == level
	})
}

func (p *pair) dial(from, to *node) *peer.SiblingConn {
	p.t.Helper()
	c, err := from.table.DialSibling(p.ctx, to.id)
	must(p.t, err)
	p.t.Cleanup(c.Close)
	return c
}

func forbidden(t *testing.T, what string, err error) {
	t.Helper()
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != peer.CodeForbidden {
		t.Fatalf("%s: want a 403, got %v", what, err)
	}
}

func startArgs(n *node, id, mode string) map[string]any {
	return map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(n.home, "work"), "mode": mode, "prompt": "hello"}
}

func sendCommand(ctx context.Context, c interface {
	Call(context.Context, string, any, any) error
}, id, op string, args any) error {
	raw, _ := json.Marshal(args)
	return c.Call(ctx, wire.MethodCommand, session.Command{ID: id, Op: op, Args: raw}, nil)
}

// One machine reaches another through the relay at the level its owner set: view by default,
// steer once granted (full-access sessions included), never a terminal below terminal, and a
// lowered level closes the open channel.
func TestMachinesReachEachOtherAtTheirLevel(t *testing.T) {
	p := startPair(t, true)
	c := p.dial(p.a, p.b)
	var info wire.HostInfoResult
	must(t, c.Call(p.ctx, wire.MethodHostInfo, nil, &info))
	if info.HostID != "box-b" || strings.Join(info.Scopes, ",") != "view" || info.Host == nil {
		t.Fatalf("host.info at view: %+v", info)
	}
	var folders json.RawMessage
	must(t, c.Call(p.ctx, wire.MethodSessionsFolders, map[string]any{}, &folders))
	forbidden(t, "a session start at view", sendCommand(p.ctx, c, "v-1", "session.start", startArgs(p.b, "ses_v", session.ModeAsk)))
	forbidden(t, "a terminal at view", c.Call(p.ctx, wire.MethodTerminalOpen, map[string]any{}, nil))
	forbidden(t, "login links at view", c.Call(p.ctx, wire.MethodSessionSubscribe, map[string]any{"sessionId": "x"}, nil))

	// Steer: the open channel closes, and a new one may start and drive sessions, full access
	// included, and still no terminal.
	p.setLevel("box-a", "steer", p.b)
	if err := c.Call(p.ctx, wire.MethodHostInfo, nil, &info); err == nil {
		t.Fatal("the channel opened at view stayed open after the level changed")
	}
	c = p.dial(p.a, p.b)
	must(t, sendCommand(p.ctx, c, "s-1", "session.start", startArgs(p.b, "ses_s", session.ModeFullAccess)))
	forbidden(t, "a terminal at steer", c.Call(p.ctx, wire.MethodTerminalOpen, map[string]any{}, nil))
	forbidden(t, "a file write at steer", c.Call(p.ctx, wire.MethodFilesWrite, map[string]any{}, nil))
	forbidden(t, "deleting a session at steer", sendCommand(p.ctx, c, "s-2", "session.delete", map[string]any{}))

	// Terminal: a full-access start, and the terminal methods get past the level.
	p.setLevel("box-a", "terminal", p.b)
	c = p.dial(p.a, p.b)
	must(t, sendCommand(p.ctx, c, "t-1", "session.start", startArgs(p.b, "ses_t", session.ModeFullAccess)))
	var procs json.RawMessage
	must(t, c.Call(p.ctx, wire.MethodProcessList, nil, &procs))

	// Lowered mid-channel: closed, and the next channel is judged at view.
	p.setLevel("box-a", "view", p.b)
	if err := c.Call(p.ctx, wire.MethodProcessList, nil, &procs); err == nil {
		t.Fatal("the channel stayed open after the level was lowered")
	}
	c = p.dial(p.a, p.b)
	forbidden(t, "a session start after lowering", sendCommand(p.ctx, c, "v-2", "session.start", startArgs(p.b, "ses_v2", session.ModeFullAccess)))

	// Levels go one way: box-b never got more than view on box-a.
	back := p.dial(p.b, p.a)
	forbidden(t, "the reverse direction", sendCommand(p.ctx, back, "r-1", "session.start", startArgs(p.a, "ses_r", session.ModeAsk)))

	// Each decision is counted for the Activity tab.
	waitFor(t, "the access events", func() bool {
		events := accessEvents(t, p.url)
		return hasEvent(events, "box-a", "box-b", "command:session.start", "allowed") &&
			hasEvent(events, "box-a", "box-b", wire.MethodTerminalOpen, "refused:level") &&
			hasEvent(events, "box-b", "box-a", "command:session.start", "refused:level")
	})
}

// The local caller (a named agent on this machine through outpost-local) may start a
// full-access session on its own machine, whatever any level says.
func TestALocalFullAccessStartIsAllowed(t *testing.T) {
	p := startPair(t, true)
	local := (&localmcp.Server{Router: p.a.a.Router, DeviceID: "box-a"}).Dial()
	defer local.Close()
	must(t, sendCommand(p.ctx, local, "l-1", "session.start", startArgs(p.a, "ses_l", session.ModeFullAccess)))
}

type accessEvent struct {
	Source, Target, Method, Outcome string
	Count                           int
}

func accessEvents(t *testing.T, url string) []accessEvent {
	t.Helper()
	resp, err := http.Get(url + "/api/v1/access-events")
	must(t, err)
	defer resp.Body.Close()
	var out struct{ Events []accessEvent }
	json.NewDecoder(resp.Body).Decode(&out)
	return out.Events
}

func hasEvent(events []accessEvent, source, target, method, outcome string) bool {
	for _, e := range events {
		if e.Source == source && e.Target == target && e.Method == method && e.Outcome == outcome && e.Count > 0 {
			return true
		}
	}
	return false
}

// With the server's siblingAccess switch off, machines refuse to dial and the relay refuses a
// dial that is sent anyway.
func TestSiblingAccessOffRefusesDials(t *testing.T) {
	p := startPair(t, false)
	if _, err := p.a.table.DialSibling(p.ctx, "box-b"); !errors.Is(err, peer.ErrSiblingOff) {
		t.Fatalf("dial with the switch off: %v", err)
	}
}

// A machine's key is no browser key: it cannot open a browser's channel, and a browser's key
// cannot pass for a machine.
func TestAMachineKeyCannotOpenABrowsersChannel(t *testing.T) {
	p := startPair(t, true)
	static, err := p.a.table.Store.Identity()
	must(t, err)
	var hosts struct {
		Hosts []struct {
			HostID  string `json:"hostId"`
			HostKey string `json:"hostKey"`
		}
	}
	resp, err := http.Get(p.url + "/api/v1/hosts")
	must(t, err)
	json.NewDecoder(resp.Body).Decode(&hosts)
	resp.Body.Close()
	var key []byte
	for _, h := range hosts.Hosts {
		if h.HostID == "box-b" {
			key = mustHex(t, h.HostKey)
		}
	}
	c, err := client.Dial(p.ctx, client.Options{Server: p.url, Token: "dev", HostID: "box-b", HostKey: key, Static: static, Pattern: "IK"})
	if err == nil {
		// The handshake can finish before the refusal lands: the first call then fails.
		defer c.Close()
		err = c.Call(p.ctx, wire.MethodHostInfo, nil, nil)
	}
	var ce *client.CloseError
	if !errors.As(err, &ce) || ce.Reason != "unknown_client" {
		t.Fatalf("a machine's key on a browser's channel: %v", err)
	}
}

// A removed machine is no longer reachable, and no longer in the directory.
func TestARemovedMachineIsRefused(t *testing.T) {
	p := startPair(t, true)
	if code := deleteDevice(t, p.url, "box-b"); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	waitFor(t, "the removal to reach box-a", func() bool { return len(p.a.dir.Siblings()) == 0 })
	if _, err := p.a.table.DialSibling(p.ctx, "box-b"); err == nil {
		t.Fatal("dialled a removed machine")
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	must(t, err)
	return b
}
