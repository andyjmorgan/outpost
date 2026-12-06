//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The scope names a command checks are the ones keys carry.
func TestCommandScopesAreThePeerScopes(t *testing.T) {
	if ScopeSteer != peer.ScopeSteer || ScopeTerminal != peer.ScopeTerminal || ScopeFiles != peer.ScopeFiles {
		t.Fatal("the session service names scopes differently from the keys")
	}
}

// commandAs sends a command through the client API as a delegated key holding scopes: the
// Outpost MCP key.
func (r *rig) commandAs(scopes []string, cmd Command) (int64, error) {
	r.t.Helper()
	return r.commandFrom(rpc.Caller{Scopes: scopes, Delegated: true, Name: peer.MCPName}, cmd)
}

// commandFrom sends a command through the client API as caller.
func (r *rig) commandFrom(caller rpc.Caller, cmd Command) (int64, error) {
	r.t.Helper()
	router := rpc.NewRouter()
	r.svc.Register(router)
	h, _, ok := router.Lookup(wire.MethodCommand)
	if !ok {
		r.t.Fatal("command is not routed")
	}
	raw, _ := json.Marshal(cmd)
	res, err := h(&rpc.Call{Ctx: r.ctx, Method: wire.MethodCommand, Params: raw, Caller: caller})
	if err != nil {
		return 0, err
	}
	return res.(wire.CommandResult).Seq, nil
}

func forbidden(t *testing.T, what string, err error) {
	t.Helper()
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != 403 {
		t.Fatalf("%s: want a 403, got %v", what, err)
	}
}

var steerOnly = []string{peer.ScopeView, peer.ScopeSteer}

// A key without the terminal scope cannot put a session where its agent runs commands unasked,
// including by leaving the mode out (full access is the default). It can still talk to,
// answer and stop a session the owner put there.
func TestFullAccessNeedsTheTerminalScope(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest
	start := func(id string, args map[string]any) Command {
		args["sessionId"], args["harness"], args["cwd"] = id, "fake", "/work"
		return Command{ID: "start-" + id, Op: "session.start", Args: body(args)}
	}
	_, err := r.commandAs(steerOnly, start("ses-a", map[string]any{}))
	forbidden(t, "start with the mode left out", err)
	_, err = r.commandAs(steerOnly, start("ses-b", map[string]any{"mode": ModeFullAccess}))
	forbidden(t, "start in full access", err)
	if s, _ := r.store.Session(r.ctx, "ses-a"); s != nil {
		t.Fatal("a refused start made a session")
	}
	r.must(r.commandAs(steerOnly, start("ses-ask", map[string]any{"mode": ModeAsk})))
	// One of the owner's browsers that holds no terminal scope may change a mode, but not into
	// full access.
	browser := rpc.Caller{Scopes: steerOnly}
	_, err = r.commandFrom(browser, Command{ID: "cfg-1", SessionID: "ses-ask", Op: "session.configure", Args: body(map[string]any{"mode": ModeFullAccess})})
	forbidden(t, "configure into full access", err)
	r.must(r.commandFrom(browser, Command{ID: "cfg-2", SessionID: "ses-ask", Op: "session.configure", Args: body(map[string]any{"mode": ModeAuto})}))

	// A session the owner started in full access, the default.
	owned := finished(r, "build it")
	_, err = r.commandFrom(browser, Command{ID: "fork-1", SessionID: owned, Op: "session.fork", Args: body(map[string]any{"sessionId": "ses-fork"})})
	forbidden(t, "fork a full-access session", err)
	r.must(r.commandAs(steerOnly, Command{ID: "send-1", SessionID: owned, Op: "turn.send", Args: body(map[string]any{"text": "and test it"})}))
	r.must(r.commandFrom(browser, Command{ID: "cfg-3", SessionID: owned, Op: "session.configure", Args: body(map[string]any{"mode": ModeFullAccess, "plan": true})}))
	r.must(r.commandAs(steerOnly, Command{ID: "stop-1", SessionID: owned, Op: "turn.interrupt"}))

	// The owner's keys may, and a retry of a start that went through returns its first result
	// to anyone holding the id.
	all := []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeFiles, peer.ScopeTerminal, peer.ScopeAdmin}
	first := r.must(r.commandFrom(rpc.Caller{Scopes: all}, start("ses-full", map[string]any{})))
	if again, err := r.commandAs(steerOnly, start("ses-full", map[string]any{})); err != nil || again != first {
		t.Fatalf("a retry got %d, %v; want %d", again, err, first)
	}
	r.must(r.commandFrom(rpc.Caller{Scopes: all}, Command{ID: "cfg-4", SessionID: "ses-ask", Op: "session.configure", Args: body(map[string]any{"mode": ModeFullAccess})}))
}

// Who answered a request is the key the answer came under. A delegated key cannot pass its
// answer off as the person's by leaving out or changing a name, and a browser's answer stays
// the person's whatever it sends.
func TestAnAnswerIsRecordedAsItsCallers(t *testing.T) {
	answered := func(caller rpc.Caller, args map[string]any) *Resolution {
		t.Helper()
		r := newRig(t, false)
		id := r.start("run ls")
		rt := r.untilCalls(1)
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-req-1", Kind: "command", Title: "Run ls",
			Options: []Option{{Decision: "accept", Label: "Allow"}, {Decision: "decline", Label: "Deny"}}}}
		s := r.until(id, "the request", func(s *Session) bool { return s.PendingRequest != nil })
		args["requestId"], args["decision"] = s.PendingRequest.ID, "accept"
		r.must(r.commandFrom(caller, Command{ID: "answer-1", SessionID: id, Op: "request.answer", Args: body(args)}))
		req, err := r.store.Request(r.ctx, s.PendingRequest.ID)
		if err != nil || req == nil || req.Resolution == nil {
			t.Fatalf("the answered request: %+v, %v", req, err)
		}
		return req.Resolution
	}
	mcp := rpc.Caller{Scopes: steerOnly, Delegated: true, Name: peer.MCPName}
	for _, args := range []map[string]any{{}, {"via": ""}, {"via": "the person"}} {
		if res := answered(mcp, args); res.By != "delegate" || res.Via != peer.MCPName {
			t.Fatalf("a delegated answer with %v is recorded as by %q via %q", args, res.By, res.Via)
		}
	}
	if res := answered(rpc.Caller{Scopes: steerOnly}, map[string]any{"via": "Outpost MCP"}); res.By != "user" || res.Via != "" {
		t.Fatalf("a browser's answer is recorded as by %q via %q", res.By, res.Via)
	}
}

// A key without the files scope cannot have the agent read files off the machine by naming
// them as images.
func TestImagesByPathNeedTheFilesScope(t *testing.T) {
	r := newRig(t, false)
	_, err := r.commandAs(steerOnly, Command{ID: "start-1", Op: "session.start",
		Args: body(map[string]any{"sessionId": "ses-a", "harness": "fake", "cwd": "/work", "mode": ModeAsk, "prompt": "look", "images": []string{"/etc/shadow"}})})
	forbidden(t, "start with images", err)
	r.must(r.commandAs(steerOnly, Command{ID: "start-2", Op: "session.start",
		Args: body(map[string]any{"sessionId": "ses-a", "harness": "fake", "cwd": "/work", "mode": ModeAsk, "prompt": "look"})}))
	_, err = r.commandAs(steerOnly, Command{ID: "send-1", SessionID: "ses-a", Op: "turn.send", Args: body(map[string]any{"images": []string{"/home/me/.ssh/id_ed25519"}})})
	forbidden(t, "send images", err)
	r.must(r.commandAs([]string{peer.ScopeSteer, peer.ScopeFiles}, Command{ID: "send-2", SessionID: "ses-a", Op: "turn.send",
		Args: body(map[string]any{"text": "this one", "images": []string{"/work/shot.png"}})}))
}

// nowhere is a connection that drops what it is sent.
type nowhere struct{}

func (nowhere) Notify(string, any) error { return nil }

// A subscription is cancelled only from the connection that opened it. Another client that
// knows its id is answered as if the id were unknown, and the subscription carries on.
func TestOnlyItsOwnConnectionCancelsASubscription(t *testing.T) {
	r := newRig(t, false)
	router := rpc.NewRouter()
	r.svc.Register(router)
	call := func(mux *channel.Mux, method string, params any) any {
		t.Helper()
		h, _, _ := router.Lookup(method)
		raw, _ := json.Marshal(params)
		c := &rpc.Call{Ctx: r.ctx, Method: method, Params: raw, Mux: mux}
		res, err := h(c)
		if err != nil {
			t.Fatal(err)
		}
		c.RunAfter()
		return res
	}
	open := func() int {
		r.svc.hub.mu.Lock()
		defer r.svc.hub.mu.Unlock()
		return len(r.svc.hub.subs)
	}
	mine, theirs := channel.NewMux(nowhere{}), channel.NewMux(nowhere{})
	defer mine.Close()
	defer theirs.Close()
	sub := call(mine, wire.MethodSessionsWatch, nil).(wire.SessionsWatchResult).Sub
	if open() != 1 {
		t.Fatalf("%d subscriptions open", open())
	}
	unknown, _ := json.Marshal(call(theirs, wire.MethodSubscriptionCancel, map[string]string{"sub": "sub-nope"}))
	other, _ := json.Marshal(call(theirs, wire.MethodSubscriptionCancel, map[string]string{"sub": sub}))
	if string(unknown) != string(other) {
		t.Fatalf("someone else's subscription was answered %s, an unknown one %s", other, unknown)
	}
	if open() != 1 {
		t.Fatal("another connection cancelled the subscription")
	}
	call(mine, wire.MethodSubscriptionCancel, map[string]string{"sub": sub})
	if open() != 0 {
		t.Fatal("its own connection could not cancel the subscription")
	}
}
