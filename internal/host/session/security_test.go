//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// inspectAs asks for a session's details through the client API as caller.
func (r *rig) inspectAs(caller rpc.Caller, params map[string]any) wire.SessionDetails {
	r.t.Helper()
	router := rpc.NewRouter()
	r.svc.Register(router)
	h, _, ok := router.Lookup(wire.MethodSessionInspect)
	if !ok {
		r.t.Fatal("session.inspect is not routed")
	}
	raw, _ := json.Marshal(params)
	res, err := h(&rpc.Call{Ctx: r.ctx, Method: wire.MethodSessionInspect, Params: raw, Caller: caller})
	if err != nil {
		r.t.Fatal(err)
	}
	out, _ := json.Marshal(res)
	var d wire.SessionDetails
	if err := json.Unmarshal(out, &d); err != nil {
		r.t.Fatal(err)
	}
	return d
}

// Looking at a session starts nothing for a caller who may only look: a view key is answered
// from the record, as if it had asked with ifRunning, whatever it sends. A key that may steer
// still starts the session's process to look.
func TestAViewKeyInspectingStartsNoHarness(t *testing.T) {
	if ScopeSteer != peer.ScopeSteer {
		t.Fatal("the session service names the steer scope differently from the keys")
	}
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	r.restart()

	view := rpc.Caller{Scopes: []string{peer.ScopeView}, Kind: rpc.CallerSibling, Device: "other-machine"}
	for _, params := range []map[string]any{{"sessionId": id}, {"sessionId": id, "ifRunning": false}} {
		d := r.inspectAs(view, params)
		if !wire.Val(d.Dormant, false) || r.fake.last() != nil {
			t.Fatalf("a view key inspecting with %v: dormant=%v, started=%v", params, wire.Val(d.Dormant, false), r.fake.last() != nil)
		}
	}
	d := r.inspectAs(rpc.Caller{Scopes: []string{peer.ScopeView, peer.ScopeSteer}}, map[string]any{"sessionId": id})
	if wire.Val(d.Dormant, false) || r.fake.last() == nil {
		t.Fatalf("a steer key inspecting: dormant=%v, started=%v", wire.Val(d.Dormant, false), r.fake.last() != nil)
	}
	// A process that is already running is still asked, whoever looks.
	started := r.fake.last()
	if d := r.inspectAs(view, map[string]any{"sessionId": id}); wire.Val(d.Dormant, false) || r.fake.last() != started {
		t.Fatalf("a view key inspecting a running session: dormant=%v", wire.Val(d.Dormant, false))
	}
}

// A harness whose approvals are launch arguments is started again when its session crosses the
// line between full access and every other mode, before the next turn: a session taken out of
// full access does not keep the process that asks about nothing. A change within the other
// modes, or on a harness that takes the mode with each turn, keeps the process.
func TestCrossingFullAccessReplacesAProcessWhoseApprovalsAreFixed(t *testing.T) {
	turn := func(r *rig, id, text string, not *fakeRuntime) *fakeRuntime {
		t.Helper()
		r.must(r.cmd(id, "turn.send", map[string]any{"text": text}))
		deadline := time.After(10 * time.Second)
		for {
			rt := r.fake.last()
			if rt != not && slices.Contains(rt.Calls(), "start:"+text) {
				return rt
			}
			select {
			case <-deadline:
				t.Fatalf("%q was never started (calls %v)", text, rt.Calls())
			case <-time.After(2 * time.Millisecond):
			}
		}
	}
	end := func(r *rig, id string, rt *fakeRuntime) {
		t.Helper()
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle && s.ActiveTurnID == nil })
	}

	r := newRig(t, false)
	r.fake.approvalsAtStart = true
	r.svc.LocalMCP = func() []string { return []string{"/opt/outpost-host", "mcp", "--socket", "/run/mcp.sock"} }
	id := r.start("first") // full access, the default
	first := r.untilCalls(1)
	if first.session.Mode != ModeFullAccess {
		t.Fatalf("started in %q", first.session.Mode)
	}
	end(r, id, first)
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeAsk}))
	asking := turn(r, id, "second", first)
	if asking.session.Mode != ModeAsk || !slices.Contains(first.Calls(), "close") {
		t.Fatalf("out of full access: the turn went to a process started in %q; the old one saw %v", asking.session.Mode, first.Calls())
	}
	end(r, id, asking)
	// Between two modes that both ask, the process stays.
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeAcceptEdits}))
	if same := turn(r, id, "third", nil); same != asking {
		t.Fatal("a change between modes that ask replaced the process")
	}
	end(r, id, asking)
	// And back into full access it is replaced again.
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeFullAccess}))
	if full := turn(r, id, "fourth", asking); full.session.Mode != ModeFullAccess {
		t.Fatalf("into full access: the turn went to a process started in %q", full.session.Mode)
	}

	// A harness that takes the mode with each turn is never restarted for it, and nor is one
	// that was given none of Outpost's tools: its launch arguments do not depend on the mode.
	for name, set := range map[string]func(*rig){
		"a harness that takes the mode with each turn": func(r *rig) {
			r.svc.LocalMCP = func() []string { return []string{"/opt/outpost-host", "mcp"} }
		},
		"a session without Outpost's tools": func(r *rig) { r.fake.approvalsAtStart = true },
	} {
		plain := newRig(t, false)
		set(plain)
		id = plain.start("first")
		rt := plain.untilCalls(1)
		end(plain, id, rt)
		plain.must(plain.cmd(id, "session.configure", map[string]any{"mode": ModeAsk}))
		if same := turn(plain, id, "second", nil); same != rt {
			t.Fatalf("%s was restarted for a mode change", name)
		}
	}

	// A harness whose full-access flag is a launch argument (FullAccessAtStart) restarts across
	// full-access even without Outpost's MCP servers, and keeps the process between restricted modes.
	fa := newRig(t, false)
	fa.fake.fullAccessAtStart = true
	id = fa.start("first")
	rt1 := fa.untilCalls(1)
	end(fa, id, rt1)
	fa.must(fa.cmd(id, "session.configure", map[string]any{"mode": ModeAsk}))
	rt2 := turn(fa, id, "second", rt1)
	if rt2.session.Mode != ModeAsk || !slices.Contains(rt1.Calls(), "close") {
		t.Fatalf("FullAccessAtStart did not restart leaving full-access: mode=%q calls=%v", rt2.session.Mode, rt1.Calls())
	}
	end(fa, id, rt2)
	fa.must(fa.cmd(id, "session.configure", map[string]any{"mode": ModeAcceptEdits}))
	if same := turn(fa, id, "third", nil); same != rt2 {
		t.Fatal("FullAccessAtStart restarted between two restricted modes")
	}
	end(fa, id, rt2)
	fa.must(fa.cmd(id, "session.configure", map[string]any{"mode": ModeFullAccess}))
	if rt3 := turn(fa, id, "fourth", rt2); rt3.session.Mode != ModeFullAccess {
		t.Fatalf("FullAccessAtStart did not restart entering full-access: mode=%q", rt3.session.Mode)
	}

	// A harness with modes that are launch flags (ModesAtStart) restarts into, out of and
	// between them, and keeps the process between two modes it takes live or for a plan.
	ms := newRig(t, false)
	ms.fake.modesAtStart = []string{ModeAcceptEdits, ModeAuto}
	id = ms.start("first") // full access, which this harness takes live
	live := ms.untilCalls(1)
	end(ms, id, live)
	ms.must(ms.cmd(id, "session.configure", map[string]any{"mode": ModeAsk, "plan": true}))
	if same := turn(ms, id, "second", nil); same != live {
		t.Fatal("ModesAtStart restarted between two modes taken live")
	}
	end(ms, id, live)
	prev := live
	for _, mode := range []string{ModeAcceptEdits, ModeAuto, ModeAsk} {
		ms.must(ms.cmd(id, "session.configure", map[string]any{"mode": mode, "plan": false}))
		next := turn(ms, id, "to "+mode, prev)
		if next.session.Mode != mode || !slices.Contains(prev.Calls(), "close") {
			t.Fatalf("ModesAtStart did not restart for %s: mode=%q calls=%v", mode, next.session.Mode, prev.Calls())
		}
		end(ms, id, next)
		prev = next
	}
}

// A message cannot name a file the fence keeps every client out of as an image, however the
// path is written, nor a path that is not absolute: the adapter would read it and send it to the
// model. Other files stay attachable, outside home included.
func TestImagesInTheStateDirectoryAreRefused(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".config", "outpost-host")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(state, "noise.json")
	if err := os.WriteFile(secret, []byte(`{"private":"key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, filepath.Join(home, "pictures")); err != nil {
		t.Fatal(err)
	}
	f := fence.New(home).Protect(state)
	r := newRig(t, false)
	r.svc.Attachment = AttachmentCheck(&f)
	owner := rpc.Caller{Scopes: []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeFiles, peer.ScopeTerminal}}
	start := func(n string, images []string) error {
		_, err := r.commandFrom(owner, Command{ID: "start-" + n, Op: "session.start",
			Args: body(map[string]any{"sessionId": "ses-" + n, "harness": "fake", "cwd": "/work", "prompt": "look", "images": images})})
		return err
	}
	forbidden(t, "an image in the state directory", start("a", []string{secret}))
	forbidden(t, "an image reached through a symlink", start("b", []string{filepath.Join(home, "pictures", "noise.json")}))
	forbidden(t, "a protected image behind an allowed one", start("c", []string{"/work/shot.png", secret}))
	if err := start("d", []string{"shot.png"}); err == nil {
		t.Fatal("a relative image path was accepted")
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		if s, _ := r.store.Session(r.ctx, "ses-"+n); s != nil {
			t.Fatalf("refused start %s made a session", n)
		}
	}
	if err := start("ok", []string{"/work/shot.png", filepath.Join(home, "shot.png")}); err != nil {
		t.Fatalf("an ordinary image: %v", err)
	}
	_, err := r.commandFrom(owner, Command{ID: "send-1", SessionID: "ses-ok", Op: "turn.send", Args: body(map[string]any{"text": "and this", "images": []string{secret}})})
	forbidden(t, "sending an image in the state directory", err)
}

// A permission mode this build does not know is refused wherever a caller can name one. It is
// never taken for full access, the default a start falls back to only when no mode is given.
func TestAnUnknownModeIsRefusedNotTakenAsFullAccess(t *testing.T) {
	r := newRig(t, false)
	for i, mode := range []string{"yolo", "Full-Access", "full_access", "bypassPermissions", " "} {
		id := "ses-" + string(rune('a'+i))
		_, err := r.svc.Execute(r.ctx, Command{ID: "start-" + id, Op: "session.start",
			Args: body(map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work", "mode": mode})})
		if code(err) != "invalid" {
			t.Fatalf("starting in mode %q: %v", mode, err)
		}
		if s, _ := r.store.Session(r.ctx, id); s != nil {
			t.Fatalf("mode %q made a session in %q", mode, s.Mode)
		}
	}
	id := r.start("first")
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeAsk}))
	if _, err := r.cmd(id, "session.configure", map[string]any{"mode": "yolo"}); code(err) != "invalid" {
		t.Fatalf("configuring an unknown mode: %v", err)
	}
	if s, _ := r.store.Session(r.ctx, id); s == nil || s.Mode != ModeAsk {
		t.Fatalf("a refused mode change left the session in %+v", s)
	}
}
