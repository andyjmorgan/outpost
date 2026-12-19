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
	"github.com/andyjmorgan/outpost/internal/host/rpc"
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
	// alerts are the push alerts the machine sent for questions filed or asked again.
	alerts chan session.QuestionAlert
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
		Owner: "dev", Verifier: peer.DevVerifier{}, Directory: dir}
	dir.Changed = table.SiblingsChanged
	alerts := make(chan session.QuestionAlert, 32)
	a.Sessions2.NotifyQuestion = func(_ context.Context, al session.QuestionAlert) error {
		select {
		case alerts <- al:
		default:
		}
		return nil
	}
	c := conn.New(conn.Config{Wake: a.Sessions2.DeliverWake, URL: "ws" + strings.TrimPrefix(url, "http") + "/api/v1/hosts/connect", DeviceID: id, Peers: table, Directory: dir,
		Hello: a.SafeHello, Backoff: []time.Duration{50 * time.Millisecond}, PingEvery: 200 * time.Millisecond, Logf: t.Logf,
		Prove: func(p wire.HostProveParams) (*wire.HostProveResult, error) { return peer.Prove(static, id, "dev", p) }})
	a.Sessions2.ChangeWake = c.ChangeWake
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { c.Run(cctx); close(done) }()
	n := &node{id: id, home: home, a: a, table: table, dir: dir, stop: func() { cancel(); <-done }, alerts: alerts}
	t.Cleanup(n.stop)
	return n
}

type pair struct {
	t    *testing.T
	ctx  context.Context
	srv  *server.Server
	url  string
	a, b *node
}

func startPair(t *testing.T, siblingAccess bool, configure ...func(*server.Server)) *pair {
	t.Helper()
	// A stand-in Claude CLI that answers, so started sessions open and shut down promptly.
	fakeBin = "../host/harness/claudecode/testdata/fakecli"
	t.Cleanup(func() { fakeBin = "../host/agent/testdata/fakebin" })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	srv := &server.Server{Auth: server.DevAuth{}, Devices: &server.MemoryStore{}, AutoEnrol: true, LocalMCP: true, SiblingAccess: siblingAccess}
	for _, f := range configure {
		f(srv)
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	p := &pair{t: t, ctx: ctx, srv: srv, url: hs.URL}
	p.a, p.b = startNode(t, ctx, hs.URL, "box-a"), startNode(t, ctx, hs.URL, "box-b")
	waitFor(t, "both machines to be listed to each other", func() bool {
		return p.a.dir.Ready() && p.b.dir.Ready() && len(p.a.dir.Named()) == 1 && len(p.b.dir.Named()) == 1
	})
	p.vouch()
	return p
}

// vouch stands in for the owner's browser: it tells each machine the other's key, at terminal,
// so the level set on the server (which may only lower it) is the one that applies.
func (p *pair) vouch() {
	for _, n := range []*node{p.a, p.b} {
		var list []peer.Machine
		for _, s := range n.dir.Named() {
			list = append(list, peer.Machine{DeviceID: s.DeviceID, NoisePub: s.NoisePub, Level: "terminal"})
		}
		n.dir.SetTrusted(list)
	}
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
// steer once granted (full-access sessions, terminals and files included), and a lowered level
// closes the open channel.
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
	// included, and reach the terminal and file methods.
	p.setLevel("box-a", "steer", p.b)
	if err := c.Call(p.ctx, wire.MethodHostInfo, nil, &info); err == nil {
		t.Fatal("the channel opened at view stayed open after the level changed")
	}
	c = p.dial(p.a, p.b)
	must(t, sendCommand(p.ctx, c, "s-1", "session.start", startArgs(p.b, "ses_s", session.ModeFullAccess)))
	var procs json.RawMessage
	must(t, c.Call(p.ctx, wire.MethodProcessList, nil, &procs))
	if err := c.Call(p.ctx, wire.MethodTerminalOpen, map[string]any{}, nil); code(err) == peer.CodeForbidden {
		t.Fatalf("a terminal at steer: %v", err)
	}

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
}

// A sibling machine at steer level cannot list, add or cancel wakes on another machine's
// ordinary coding session, while named agents remain reachable.
func TestSiblingCannotTargetOrdinarySessionWakes(t *testing.T) {
	p := startPair(t, true)
	p.b.a.Sessions2.ChangeWake = func(context.Context, string, *time.Time) error { return nil }
	p.setLevel("box-a", "steer", p.b)
	c := p.dial(p.a, p.b)
	must(t, sendCommand(p.ctx, c, "ord-1", "session.start", startArgs(p.b, "ses_ord", session.ModeAsk)))

	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for name, call := range map[string]func() error{
		"getSchedule": func() error {
			return c.Call(p.ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: "ses_ord"}, nil)
		},
		"setWake add": func() error {
			return c.Call(p.ctx, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: "ses_ord", At: &at}, nil)
		},
		"setWake cancel": func() error {
			return c.Call(p.ctx, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: "ses_ord", Cancel: wire.Ptr(true)}, nil)
		},
	} {
		err := call()
		var we *wire.Error
		if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
			t.Fatalf("sibling %s on ordinary session: want 404, got %v", name, err)
		}
	}

	// Named agents on box-b remain reachable to box-a at steer level.
	if _, err := p.b.a.Sessions2.SaveAgent(p.ctx, "agent_sib_test", p.b.home, session.AgentSettings{Name: "Navi", Job: "Watch", Harness: "claude"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	var added wire.AgentsSetWakeResult
	must(t, c.Call(p.ctx, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: "agent_sib_test", At: &at}, &added))
	var st wire.AgentScheduleState
	must(t, c.Call(p.ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: "agent_sib_test"}, &st))
	if len(st.Wakes) != 1 || st.Wakes[0].ID != wire.Val(added.ID, "") {
		t.Fatalf("named agent wakes on sibling: %+v", st.Wakes)
	}
}

// The local caller (a named agent on this machine through outpost-local) may start a
// full-access session on its own machine, whatever any level says.
func TestALocalFullAccessStartIsAllowed(t *testing.T) {
	p := startPair(t, true)
	local := (&localmcp.Server{Router: p.a.a.Router, DeviceID: "box-a"}).Dial()
	defer local.Close()
	must(t, sendCommand(p.ctx, local, "l-1", "session.start", startArgs(p.a, "ses_l", session.ModeFullAccess)))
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

// A question handed to an agent on another machine: that machine's agent says which of its
// sessions is calling, and only the one the person named may answer, and only that question.
func TestAQuestionIsAnsweredByTheAgentItWasHandedToOnAnotherMachine(t *testing.T) {
	const asker = "agent_sib_asker"
	const scout = "agent_" + "5c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c00"
	const other = "agent_" + "0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef"
	p := startPair(t, true)
	p.setLevel("box-a", "steer", p.b)
	sessions := p.b.a.Sessions2
	if _, err := sessions.SaveAgent(p.ctx, asker, p.b.home, session.AgentSettings{Name: "LLMOps", Job: "Evals", Harness: "claude"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	ask := func(key string) wire.QuestionsAskResult {
		t.Helper()
		res, err := sessions.AskQuestion(p.ctx, rpc.LocalSessionCaller("box-b", asker, []string{peer.ScopeView, peer.ScopeSteer}), &wire.QuestionsAskParams{
			Key: key, Title: "Move the evals?", Options: []wire.QuestionOption{{ID: "switch", Label: "Switch"}, {ID: "stay", Label: "Stay"}}})
		must(t, err)
		return res
	}
	handed, kept := ask("evals"), ask("retire")
	// The person, from their own browser, hands one of the two to Scout on box-a.
	to, _ := json.Marshal(map[string]any{"questionId": handed.ID, "to": map[string]string{"hostId": "box-a", "sessionId": scout, "name": "Scout"}})
	_, err := sessions.ExecuteAs(p.ctx, session.Command{ID: "hand-1", SessionID: asker, Op: "question.delegate", Args: to}, session.Everything)
	must(t, err)

	answer := func(c *peer.SiblingConn, id string, q wire.QuestionsAskResult) error {
		raw, _ := json.Marshal(map[string]any{"questionId": q.ID, "revision": q.Revision, "option": "stay"})
		return c.Call(p.ctx, wire.MethodCommand, session.Command{ID: id, SessionID: asker, Op: "question.answer", Args: raw}, nil)
	}
	// What a machine says of its own session is all that counts: a session id written into
	// the command by the caller is replaced.
	forged := p.dial(p.a, p.b).For(other)
	raw, _ := json.Marshal(map[string]any{"questionId": handed.ID, "revision": handed.Revision, "option": "stay"})
	forbidden(t, "another session claiming to be Scout", forged.Call(p.ctx, wire.MethodCommand,
		map[string]any{"id": "f-1", "sessionId": asker, "op": "question.answer", "args": json.RawMessage(raw), "callerSession": scout}, nil))
	forbidden(t, "box-a for no session", answer(p.dial(p.a, p.b), "n-1", handed))
	// No machine hands a question over, and Scout answers only the one it was handed.
	asScout := p.dial(p.a, p.b).For(scout)
	forbidden(t, "a machine handing a question over", asScout.Call(p.ctx, wire.MethodCommand, session.Command{ID: "d-1", SessionID: asker, Op: "question.delegate", Args: to}, nil))
	forbidden(t, "Scout answering a question it was not handed", answer(asScout, "k-1", kept))

	var read wire.Question
	must(t, asScout.Call(p.ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: handed.ID}, &read))
	if read.State != wire.QuestionStateOpen || read.Delegate == nil || read.Delegate.HostID != "box-a" || read.Delegate.SessionID != scout || read.Delegate.Name != "Scout" {
		t.Fatalf("before the answer: %+v, delegate %+v", read, read.Delegate)
	}
	must(t, answer(asScout, "a-1", handed))
	must(t, asScout.Call(p.ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: handed.ID}, &read))
	if r := read.Resolution; read.State != wire.QuestionStateAnswered || r == nil || r.By != "delegate" || wire.Val(r.Via, "") != "Scout" || r.Option == nil || r.Option.ID != "stay" {
		t.Fatalf("after the answer: %+v, resolution %+v", read, read.Resolution)
	}
	must(t, asScout.Call(p.ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: kept.ID}, &read))
	if read.State != wire.QuestionStateOpen {
		t.Fatalf("the other question: %+v", read)
	}
}
