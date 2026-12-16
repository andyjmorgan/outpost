// Package e2e runs the real host agent against the real server and drives it with the
// reference client: pairing, scopes, a Claude session, and a relay that misbehaves.
package e2e

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
	"github.com/andyjmorgan/outpost/internal/server"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

const canary = "PLAINTEXT-CANARY-outpost-e2e"

type rig struct {
	t      *testing.T
	ctx    context.Context
	srv    *server.Server
	url    string
	home   string
	store  *peer.Store
	table  *peer.Table
	hostID string
}

// fakeBin is where the stand-in harness CLIs come from. The default set is the inherited one;
// the session contract's tests point it at the stand-in that speaks Claude's stream-json.
var fakeBin = "../host/agent/testdata/fakebin"

func newAgent(t *testing.T, home, promptURL string) *agent.Agent {
	fakes, err := filepath.Abs(fakeBin)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "FAKE_CLAUDE_LOG=" + filepath.Join(home, "cli.log"), "PATH=" + fakes + ":/usr/bin:/bin", "CODEX_INSTALL_DIR=" + fakes, "SHELL=/bin/sh", "LANG=C.UTF-8", "TMUX_TMPDIR=" + home}
	a := agent.New(agent.Options{DeviceID: "host-e2e", Version: "test", Home: home, StateDir: filepath.Join(home, ".config", "outpost-host"),
		Env: func() []string { return append([]string(nil), env...) }})
	t.Cleanup(func() { a.Shutdown(2 * time.Second) })
	return a
}

func start(t *testing.T, configure ...func(*agent.Agent, *conn.Client, *server.Server)) *rig {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	srv := &server.Server{Auth: server.DevAuth{}, Devices: &server.MemoryStore{}, AutoEnrol: true, Canary: []byte(canary), TestHooks: true}
	hs := httptest.NewServer(srv.Handler())
	home := testdir.New(t)
	if err := os.Mkdir(filepath.Join(home, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := newAgent(t, home, hs.URL+"/api/v1/agents/stable-prompt")
	store := &peer.Store{Dir: filepath.Join(home, ".config", "outpost-host")}
	static, err := store.Identity()
	if err != nil {
		t.Fatal(err)
	}
	table := &peer.Table{HostID: "host-e2e", Static: static, Store: store, Router: a.Router, Info: a.Hello, Logf: t.Logf,
		Owner: "alice", Verifier: fakeIssuer{}}
	ws := "ws" + strings.TrimPrefix(hs.URL, "http")
	// The production wiring: no Router for the control plane, clients through Peers.
	c := conn.New(conn.Config{Wake: a.Sessions2.DeliverWake, PingEvery: 200 * time.Millisecond, URL: ws + "/api/v1/hosts/connect", DeviceID: "host-e2e", Peers: table, Hello: a.SafeHello,
		Backoff: []time.Duration{50 * time.Millisecond}, Logf: t.Logf,
		Announce: func(notify func(string, any) error) {
			_ = notify(wire.MethodHostKey, map[string]string{"publicKey": hex.EncodeToString(static.Public)})
		}})
	for _, f := range configure {
		f(a, c, srv)
	}
	a.Sessions2.ChangeWake = c.ChangeWake
	a.Sessions2.CanWake = peer.CanWake(store, nil)
	a.Sessions2.StartScheduleTimers()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		hs.Close()
	})
	for c.Connects() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	return &rig{t: t, ctx: ctx, srv: srv, url: hs.URL, home: home, store: store, table: table, hostID: "host-e2e"}
}

func (r *rig) dial(static noiseKey, pattern string, mod ...func(*client.Options)) (*client.Conn, error) {
	o := client.Options{Server: r.url, Token: "dev", HostID: r.hostID, HostKey: r.table.Static.Public, Static: static, Pattern: pattern}
	for _, m := range mod {
		m(&o)
	}
	return client.Dial(r.ctx, o)
}

// fakeIssuer stands in for the identity provider: a token is "<subject>|<nonce>", and anything
// else does not verify.
type fakeIssuer struct{}

func (fakeIssuer) Verify(_ context.Context, token string) (peer.Identity, error) {
	sub, nonce, ok := strings.Cut(token, "|")
	if !ok || sub == "" {
		return peer.Identity{}, errors.New("bad signature")
	}
	return peer.Identity{Subject: sub, Nonce: nonce, Name: sub + "'s browser"}, nil
}

// tokenFor is the token the issuer would give subject when they sign in on the browser
// holding key.
func tokenFor(subject string, key noiseKey) string { return subject + "|" + peer.KeyNonce(key.Public) }

// signIn makes a new browser key and has the machine trust it, as the owner signing in does.
func (r *rig) signIn() noiseKey {
	r.t.Helper()
	key, _ := sc.GenerateKeypair()
	c, err := r.dial(key, "IK")
	must(r.t, err)
	defer c.Close()
	must(r.t, c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": tokenFor("alice", key)}, nil))
	return key
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func reason(err error) string {
	var ce *client.CloseError
	if errors.As(err, &ce) {
		return ce.Reason
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return ""
}

func code(err error) int {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Code
	}
	return 0
}

func TestNamedAgentDefinitionOnTheHomeMachine(t *testing.T) {
	var enabled atomic.Bool
	r := start(t, func(a *agent.Agent, _ *conn.Client, _ *server.Server) {
		a.Sessions2.AgentMigration = enabled.Load
	})
	c, err := r.dial(r.signIn(), "KK")
	must(t, err)
	id := wire.NewUUID()
	for _, private := range []string{"Watch the current release.", "  " + canary + "\n\n  Keep this indentation.\n"} {
		must(t, c.Call(r.ctx, wire.MethodAgentsSaveDefinition, map[string]string{"id": id, "prompt": private}, nil))
		var saved struct{ Prompt string }
		must(t, c.Call(r.ctx, wire.MethodAgentsReadDefinition, map[string]string{"id": id}, &saved))
		if saved.Prompt != private {
			t.Fatal("editable prompt changed on the round trip")
		}
		file, err := os.ReadFile(filepath.Join(r.home, ".config", "outpost-host", "agents", id, "AGENT.md"))
		must(t, err)
		if !bytes.HasPrefix(file, []byte("You are a named agent in Outpost.")) || !bytes.HasSuffix(file, []byte("\n\n"+private)) {
			t.Fatal("local definition is missing its server prompt or exact standing prompt")
		}
	}
	fields := map[string]string{"id": id, "name": "Navi", "job": "Release coordinator", "harness": "codex", "prompt": canary}
	var agentSession session.Session
	must(t, c.Call(r.ctx, wire.MethodAgentsSaveProfile, fields, &agentSession))
	if agentSession.ID != id || agentSession.Agent == nil || agentSession.Agent.Revision == "" {
		t.Fatal("profile is missing its permanent chat")
	}
	if agentSession.Cwd != r.home {
		t.Fatalf("default folder %s", agentSession.Cwd)
	}
	fields["revision"] = agentSession.Agent.Revision
	fields["cwd"] = t.TempDir()
	if err := c.Call(r.ctx, wire.MethodAgentsSaveProfile, fields, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("changing folders with Labs off: %v", err)
	}
	for _, method := range []string{wire.MethodAgentsBackup, wire.MethodAgentsRestore, wire.MethodAgentsFinishMove, wire.MethodAgentsApplyTimers} {
		if err := c.Call(r.ctx, method, map[string]string{"id": id}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("%s with Labs off: %v", method, err)
		}
	}
	enabled.Store(true)
	fields["cwd"] = filepath.Join(r.home, ".config", "outpost-host")
	if err := c.Call(r.ctx, wire.MethodAgentsSaveProfile, fields, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("protected folder: %v", err)
	}
	fields["cwd"] = t.TempDir()
	must(t, c.Call(r.ctx, wire.MethodAgentsSaveProfile, fields, &agentSession))
	var profile wire.AgentProfile
	must(t, c.Call(r.ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: id}, &profile))
	if wire.Val(profile.Cwd, "") != fields["cwd"] || agentSession.Cwd != fields["cwd"] {
		t.Fatal("working folder did not round trip")
	}
	fields["revision"] = "stale"
	fields["name"] = "Outdated"
	if err := c.Call(r.ctx, wire.MethodAgentsSaveProfile, fields, nil); code(err) != wire.CodeConflict {
		t.Fatalf("stale profile edit: %v", err)
	}
	if r.srv.Stats.CanaryHits.Load() != 0 {
		t.Fatal("relay saw the private prompt")
	}
}

func TestSignInThenDriveAClaudeSession(t *testing.T) {
	needsUnixCLIs(t)
	r := start(t)
	key := r.signIn()

	// Trusted: from now on the stored key is enough, with no token.
	c, err := r.dial(key, "KK")
	must(t, err)
	var info struct {
		HostID string
		Scopes []string
		Host   wire.HostHelloParams
	}
	must(t, c.Call(r.ctx, wire.MethodHostInfo, nil, &info))
	if info.HostID != r.hostID || len(info.Scopes) != len(peer.AllScopes) || info.Host.Home != r.home {
		t.Fatalf("host.info: %+v", info)
	}

	var spawn wire.ClaudeSpawnResult
	must(t, c.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work", Name: wire.Ptr(canary)}, &spawn))
	if spawn.SessionID == "" || spawn.Channels.Stdin == nil || spawn.Channels.Stdout == nil {
		t.Fatalf("spawn: %+v", spawn)
	}
	out := c.Stream(*spawn.Channels.Stdout)
	_, err = out.Wait(r.ctx, c, func(d []byte, _ bool) bool { return bytes.Contains(d, []byte(`"subtype": "init"`)) })
	must(t, err)
	prompt := `{"type":"user","message":{"role":"user","content":"` + canary + `"}}` + "\n"
	must(t, c.Write(*spawn.Channels.Stdin, 0, []byte(prompt), true))
	data, err := out.Wait(r.ctx, c, func(d []byte, eof bool) bool { return eof })
	must(t, err)
	if !bytes.Contains(data, []byte(canary)) || !bytes.Contains(data, []byte(`"type": "result"`)) {
		t.Fatalf("session output: %s", data)
	}

	// A large result crosses in many records and arrives intact.
	big := bytes.Repeat([]byte("0123456789abcdef"), 40_000) // 640 KB
	must(t, os.WriteFile(filepath.Join(r.home, "work", "big.txt"), big, 0o644))
	var read wire.FilesReadResult
	must(t, c.Call(r.ctx, wire.MethodFilesRead, wire.FilesReadParams{Path: "work/big.txt"}, &read))
	if got := read.Content; len(got) < len(big) {
		t.Fatalf("files.read returned %d bytes of content for a %d byte file", len(got), len(big))
	}
	c.Close()

	st := &r.srv.Stats
	if st.TransportFrames.Load() == 0 || st.CanaryHits.Load() != 0 {
		t.Fatalf("the relay saw plaintext: %d records, %d canary hits", st.TransportFrames.Load(), st.CanaryHits.Load())
	}
	if max := st.MaxFrame.Load(); max > sc.MaxPlaintextRecord+16 {
		t.Fatalf("a %d byte frame crossed the relay", max)
	}
}

// Positive control for the canary: the scan does fire on plaintext.
func TestCanaryScanFires(t *testing.T) {
	s := &server.Server{Canary: []byte(canary)}
	s.Observe(sc.KindTransport, []byte("xx"+canary))
	if s.Stats.CanaryHits.Load() != 1 {
		t.Fatal("the scan missed a plaintext canary")
	}
}

func TestOnlyTheOwnersBrowsersAreTrusted(t *testing.T) {
	r := start(t)
	key, _ := sc.GenerateKeypair()

	if _, err := r.dial(key, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("an unknown key: %v", err)
	}
	// A completed handshake opens no method until the owner has proven themselves.
	c, err := r.dial(key, "IK")
	must(t, err)
	if err := c.Call(r.ctx, wire.MethodClaudeSessionsList, nil, nil); reason(err) != sc.ReasonApprovalRequired {
		t.Fatalf("a call before signing in: %v", err)
	}
	other, _ := sc.GenerateKeypair()
	refused := map[string]string{
		"a token that does not verify":         "not-a-token",
		"another account's token for this key": tokenFor("bob", key),
		"the owner's token for another key":    tokenFor("alice", other),
		"no token":                             "",
	}
	for name, token := range refused {
		c, err := r.dial(key, "IK")
		must(t, err)
		err = c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": token}, nil)
		if code(err) != peer.CodeForbidden && reason(err) != sc.ReasonNotTrusted {
			t.Fatalf("%s: %v", name, err)
		}
		<-c.Done()
		if r.store.Lookup(sc.ClientID(key.Public)) != nil {
			t.Fatalf("%s got the key trusted", name)
		}
	}

	// The owner's token for this key: trusted at once, and remembered.
	c, err = r.dial(key, "IK")
	must(t, err)
	must(t, c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": tokenFor("alice", key)}, nil))
	must(t, c.Call(r.ctx, wire.MethodClaudeSessionsList, nil, nil))
	c.Close()
	c, err = r.dial(key, "KK")
	must(t, err)
	must(t, c.Call(r.ctx, wire.MethodClaudeSessionsList, nil, nil))
	c.Close()

	// A key trusted with fewer scopes is held to them.
	limited, _ := sc.GenerateKeypair()
	_, err = r.store.Add(sc.ClientID(limited.Public), limited.Public, "viewer", []string{peer.ScopeView})
	must(t, err)
	c, err = r.dial(limited, "KK")
	must(t, err)
	must(t, c.Call(r.ctx, wire.MethodClaudeSessionsList, nil, nil))
	for _, method := range []string{wire.MethodAgentsSaveProfile, wire.MethodAgentsReadDefinition, wire.MethodAgentsSaveDefinition} {
		if err := c.Call(r.ctx, method, map[string]string{"id": "navi"}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("%s with only the view scope: %v", method, err)
		}
	}
	if err := c.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("spawn with only the view scope: %v", err)
	}
	if err := c.Call(r.ctx, wire.MethodTerminalOpen, nil, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("terminal with only the view scope: %v", err)
	}
}

// A machine that is not enrolled to an account trusts nobody.
func TestAnUnenrolledMachineTrustsNobody(t *testing.T) {
	r := start(t)
	r.table.Owner = ""
	key, _ := sc.GenerateKeypair()
	c, err := r.dial(key, "IK")
	must(t, err)
	if err := c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": tokenFor("", key)}, nil); err == nil {
		t.Fatal("a machine with no owner trusted a browser")
	}
}

func TestWrongKeysAndTamperingAreRefused(t *testing.T) {
	r := start(t)
	key := r.signIn()
	wrong, _ := sc.GenerateKeypair()

	for _, pattern := range []string{"IK", "KK"} {
		_, err := r.dial(key, pattern, func(o *client.Options) { o.HostKey = wrong.Public })
		if reason(err) != sc.ReasonHandshakeFailed {
			t.Fatalf("%s with the wrong host key: %v", pattern, err)
		}
	}
	if _, err := r.dial(key, "KK", func(o *client.Options) { o.PrologueHostID = "another-host" }); reason(err) != sc.ReasonHandshakeFailed {
		t.Fatalf("mismatched prologue: %v", err)
	}

	c, err := r.dial(key, "KK", func(o *client.Options) { o.Tamper = "flip-c2h:1" })
	must(t, err)
	if err := c.Call(r.ctx, wire.MethodHostInfo, nil, nil); reason(err) != sc.ReasonDecryptFailed {
		t.Fatalf("bit flip towards the host: %v", err)
	}
	c, err = r.dial(key, "KK", func(o *client.Options) { o.Tamper = "flip-h2c:1" })
	must(t, err)
	if err := c.Call(r.ctx, wire.MethodHostInfo, nil, nil); err == nil || !strings.Contains(err.Error(), "decrypt") {
		t.Fatalf("bit flip towards the client: %v", err)
	}
	c, err = r.dial(key, "KK", func(o *client.Options) { o.Tamper = "replay-c2h:1" })
	must(t, err)
	_ = c.Call(r.ctx, wire.MethodHostInfo, nil, nil)
	select {
	case <-c.Done():
	case <-r.ctx.Done():
		t.Fatal("a replayed record did not end the channel")
	}
	if reason(c.Err()) != sc.ReasonDecryptFailed {
		t.Fatalf("replayed record: %v", c.Err())
	}

	// Forgetting a browser on the host closes its live channel and its stored key stops working.
	c, err = r.dial(key, "KK")
	must(t, err)
	must(t, c.Call(r.ctx, wire.MethodHostInfo, nil, nil))
	must(t, r.table.Revoke(sc.ClientID(key.Public)))
	<-c.Done()
	if reason(c.Err()) != sc.ReasonRevoked {
		t.Fatalf("after revoke: %v", c.Err())
	}
	if _, err := r.dial(key, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("KK after revoke: %v", err)
	}
}

// The control plane has a socket to the host and no method on it.
func TestTheControlPlaneCannotCallTheHost(t *testing.T) {
	hub := hubtest.New()
	defer hub.Close()
	home := testdir.New(t)
	a := newAgent(t, home, "")
	store := &peer.Store{}
	static, _ := store.Identity()
	table := &peer.Table{HostID: "host-e2e", Static: static, Store: store, Router: a.Router}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := conn.New(conn.Config{URL: hub.URL, DeviceID: "host-e2e", Peers: table, Hello: a.SafeHello, Backoff: []time.Duration{50 * time.Millisecond}})
	go c.Run(ctx)
	host, err := hub.Next(ctx)
	must(t, err)
	hello, err := host.WaitHello(ctx)
	must(t, err)
	if hello.Hostname != "" || hello.User != "" || hello.Home != "" || len(hello.Capabilities) != 0 {
		t.Fatalf("host.hello names the machine or its user: %+v", hello)
	}
	for _, method := range []string{wire.MethodClaudeSessionsList, wire.MethodProcessSpawn, wire.MethodTerminalOpen, wire.MethodFilesRead, wire.MethodHostInfo} {
		if err := host.Call(ctx, method, map[string]any{"path": "/etc/passwd", "argv": []string{"id"}}, nil); code(err) != wire.CodeMethodNotFound {
			t.Fatalf("the control plane called %s: %v", method, err)
		}
	}
}

// The session contract, from a client's side, through the relay: start a session, watch it
// stream, approve a command, and pick it up again from a second device.
func TestTheSessionContractThroughTheRelay(t *testing.T) {
	needsUnixCLIs(t)
	fakeBin = "../host/harness/claudecode/testdata/fakecli"
	defer func() { fakeBin = "../host/agent/testdata/fakebin" }()
	r := start(t)
	key := r.signIn()
	c, err := r.dial(key, "KK")
	must(t, err)

	var watch struct {
		Sub      string
		Seq      int64
		Sessions []session.Session
	}
	must(t, c.Call(r.ctx, wire.MethodSessionsWatch, nil, &watch))
	if len(watch.Sessions) != 0 || watch.Sub == "" {
		t.Fatalf("watch on a new machine: %+v", watch)
	}
	command := func(conn *client.Conn, id, sessionID, op string, args any) error {
		raw, _ := json.Marshal(args)
		return conn.Call(r.ctx, wire.MethodCommand, session.Command{ID: id, SessionID: sessionID, Op: op, Args: raw}, nil)
	}
	sid := "ses_e2e_1"
	start := map[string]any{"sessionId": sid, "harness": "claude", "cwd": filepath.Join(r.home, "work"), "mode": session.ModeAsk, "prompt": canary}
	must(t, command(c, "start-1", "", "session.start", start))
	// Sent again, as after a dropped connection: accepted, and nothing happens twice.
	must(t, command(c, "start-1", "", "session.start", start))

	// next returns the events of the next notification of a kind.
	next := func(conn *client.Conn, method string) []session.Event {
		for {
			select {
			case msg := <-conn.Notifications:
				if msg.Method != method {
					continue
				}
				var p struct{ Events []session.Event }
				_ = json.Unmarshal(msg.Params, &p)
				return p.Events
			case <-r.ctx.Done():
				t.Fatalf("no %s arrived", method)
			}
		}
	}
	// The list of sessions updates by itself until this one is waiting on an approval.
	var row session.Session
	for row.Status != session.StatusWaiting {
		for _, e := range next(c, wire.MethodSessionsEvents) {
			_ = json.Unmarshal(e.Entity, &row)
		}
	}
	if row.ID != sid || row.PendingRequest == nil {
		t.Fatalf("the waiting session: %+v", row)
	}

	// A second device signs in and opens the same session: it gets where things stand.
	other := r.signIn()
	c2, err := r.dial(other, "KK")
	must(t, err)
	var sub struct {
		Sub      string
		Mode     string
		Snapshot session.Snapshot
	}
	must(t, c2.Call(r.ctx, wire.MethodSessionSubscribe, map[string]any{"sessionId": sid}, &sub))
	if sub.Mode != "snapshot" || sub.Snapshot.Session.Status != session.StatusWaiting || len(sub.Snapshot.Requests) != 1 || len(sub.Snapshot.Items) < 3 {
		t.Fatalf("the second device's snapshot: mode %s, %d items, %d requests", sub.Mode, len(sub.Snapshot.Items), len(sub.Snapshot.Requests))
	}
	req := sub.Snapshot.Requests[0]

	// It approves; the first device's answer then loses, and is told what was decided.
	must(t, command(c2, "answer-1", sid, "request.answer", map[string]any{"requestId": req.ID, "decision": "accept"}))
	err = command(c, "answer-2", sid, "request.answer", map[string]any{"requestId": req.ID, "decision": "decline"})
	if code(err) != wire.CodeConflict {
		t.Fatalf("a second answer: %v", err)
	}
	// The second device sees the rest of the turn live.
	done := false
	for !done {
		for _, e := range next(c2, wire.MethodSessionEvents) {
			if e.Seq <= sub.Snapshot.Seq {
				t.Fatalf("an event the snapshot already covered was sent again: %d", e.Seq)
			}
			if e.Type == session.EventSessionUpdated {
				var s session.Session
				_ = json.Unmarshal(e.Entity, &s)
				done = done || s.Status == session.StatusIdle
			}
		}
	}

	// A key with only the view scope can watch and cannot act.
	viewer, _ := sc.GenerateKeypair()
	_, err = r.store.Add(sc.ClientID(viewer.Public), viewer.Public, "viewer", []string{peer.ScopeView})
	must(t, err)
	c3, err := r.dial(viewer, "KK")
	must(t, err)
	must(t, c3.Call(r.ctx, wire.MethodSessionSubscribe, map[string]any{"sessionId": sid}, nil))
	if err := command(c3, "viewer-1", sid, "turn.send", map[string]any{"text": "hello"}); code(err) != peer.CodeForbidden {
		t.Fatalf("a view-only key sent a message: %v", err)
	}

	// The relay carried all of it and saw none of it.
	if st := &r.srv.Stats; st.TransportFrames.Load() == 0 || st.CanaryHits.Load() != 0 {
		t.Fatalf("the relay saw plaintext: %d records, %d canary hits", st.TransportFrames.Load(), st.CanaryHits.Load())
	}
}

// A key the machine does not trust yet can have it hold no more than a token's worth: a large
// message ends the channel. Once the owner has signed in on it, the same channel takes one.
func TestAStrangerCannotMakeTheMachineHoldALargeMessage(t *testing.T) {
	r := start(t)
	big := strings.Repeat("x", 200<<10)

	key, _ := sc.GenerateKeypair()
	c, err := r.dial(key, "IK")
	must(t, err)
	if err := c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": big}, nil); reason(err) != sc.ReasonDecryptFailed {
		t.Fatalf("a large message from a stranger: %v", err)
	}
	<-c.Done()
	if r.store.Lookup(sc.ClientID(key.Public)) != nil {
		t.Fatal("the stranger's key was trusted")
	}

	c, err = r.dial(key, "IK")
	must(t, err)
	defer c.Close()
	must(t, c.Call(r.ctx, wire.MethodAuthToken, map[string]string{"idToken": tokenFor("alice", key)}, nil))
	// Unknown parameters are ignored, so this is only a large message to a method that answers.
	must(t, c.Call(r.ctx, wire.MethodClaudeSessionsList, map[string]string{"pad": big}, nil))
}
