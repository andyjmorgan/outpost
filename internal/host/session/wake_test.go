//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const notice = "<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>\n\n"

// timers stands in for the control plane's wake timers.
type timers map[string]time.Time

func (tm timers) change(_ context.Context, token string, at *time.Time) error {
	if at == nil {
		delete(tm, token)
	} else {
		tm[token] = *at
	}
	return nil
}

func newAgent(t *testing.T, r *rig, id string) {
	t.Helper()
	if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Navi", Job: "Check changes", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) tokenOf(wakeID string) string {
	r.t.Helper()
	var token string
	if err := r.store.db.QueryRow("SELECT token FROM agent_pending_wakes WHERE id=?", wakeID).Scan(&token); err != nil {
		r.t.Fatal(err)
	}
	return token
}

func (r *rig) makeDue(token string) {
	r.t.Helper()
	if _, err := r.store.db.Exec("UPDATE agent_pending_wakes SET due_at=? WHERE token=?", ts(time.Now().Add(-time.Minute)), token); err != nil {
		r.t.Fatal(err)
	}
}

// texts are the messages in a chat, oldest first.
func (r *rig) texts(id string) []string {
	r.t.Helper()
	items, err := r.store.Items(r.ctx, id, 0, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		var m struct{ Text string }
		if json.Unmarshal(it.Body, &m) == nil && m.Text != "" {
			out = append(out, m.Text)
		}
	}
	return out
}

func TestAWakeDeliversItsMessageAfterTheNotice(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	newAgent(t, r, id)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	at := time.Now().Add(time.Hour)
	message := "Check the release.\n\n<b>Not markup</b> & **not markdown**"
	with, err := r.svc.AddWake(r.ctx, id, at, message, "")
	if err != nil {
		t.Fatal(err)
	}
	without, err := r.svc.AddWake(r.ctx, id, at.Add(time.Minute), "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []Wake{with, without} {
		r.makeDue(r.tokenOf(w.ID))
	}
	for _, w := range []Wake{with, without} {
		if err := r.svc.DeliverWake(r.ctx, r.tokenOf(w.ID)); err != nil {
			t.Fatal(err)
		}
	}
	got := r.texts(id)
	want := []string{notice + message, notice + wakeMessage}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivered %q, want %q", got, want)
	}
	if len(tm) != 2 {
		t.Fatalf("cloud timers: %v", tm)
	}
	if _, err := r.svc.AddWake(r.ctx, id, at, strings.Repeat("x", MaxWakeMessage+1), ""); err == nil {
		t.Fatal("accepted a message over 4 KiB")
	}
	if _, err := r.svc.AddWake(r.ctx, id, at, "\xff", ""); err == nil {
		t.Fatal("accepted a message that is not text")
	}
	if _, err := r.svc.AddWake(r.ctx, id, at, strings.Repeat("é", MaxWakeMessage/2), ""); err != nil {
		t.Fatal("refused a 4 KiB message", err)
	}
}

func TestAnAgentKeepsSeveralWakes(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	newAgent(t, r, id)
	tm := timers{}
	var fail bool
	r.svc.ChangeWake = func(ctx context.Context, token string, at *time.Time) error {
		if fail {
			return errors.New("cloud unavailable")
		}
		return tm.change(ctx, token, at)
	}
	base := time.Now().Add(time.Hour)
	var added []Wake
	for i, msg := range []string{"first", "second", "third"} {
		w, err := r.svc.AddWake(r.ctx, id, base.Add(time.Duration(2-i)*time.Minute), msg, "granted")
		if err != nil || w.ID == "" {
			t.Fatal(err)
		}
		added = append(added, w)
	}
	if again, err := r.svc.AddWake(r.ctx, id, added[0].At, "first", "granted"); err != nil || again.ID != added[0].ID || len(tm) != 3 {
		t.Fatal("a retried add made a second wake", err, again)
	}
	fail = true
	if _, err := r.svc.AddWake(r.ctx, id, base, "fourth", "granted"); err == nil {
		t.Fatal("reported success before the cloud accepted")
	}
	fail = false
	state, err := r.svc.schedule(r.ctx, id, nil, "")
	if err != nil || len(state.Wakes) != 3 || state.Wakes[0].ID != added[2].ID || state.Wakes[0].Message != "third" || state.Wakes[2].ID != added[0].ID {
		t.Fatalf("listed soonest first: %+v, %v", state.Wakes, err)
	}
	// Cancelling one leaves the others and their timers.
	gone := r.tokenOf(added[1].ID)
	if n, err := r.svc.CancelWakes(r.ctx, id, added[1].ID); err != nil || n != 1 {
		t.Fatal("cancel by id", n, err)
	}
	if _, ok := tm[gone]; ok || len(tm) != 2 {
		t.Fatalf("cloud timers after cancelling one: %v", tm)
	}
	if _, err := r.svc.CancelWakes(r.ctx, id, added[1].ID); err == nil || !strings.Contains(err.Error(), "no pending wake") {
		t.Fatal("cancelled a wake twice", err)
	}
	if err := r.svc.DeliverWake(r.ctx, gone); err != nil || len(r.texts(id)) != 0 {
		t.Fatal("a cancelled wake ran", err)
	}
	// The cancelled wake's id is not another agent's to cancel.
	const other = "scout"
	newAgent(t, r, other)
	if _, err := r.svc.CancelWakes(r.ctx, other, added[0].ID); err == nil {
		t.Fatal("cancelled another agent's wake")
	}
	if n, err := r.svc.CancelWakes(r.ctx, id, ""); err != nil || n != 2 || len(tm) != 0 {
		t.Fatal("cancel all", n, err, tm)
	}
	if n, err := r.svc.CancelWakes(r.ctx, id, ""); err != nil || n != 0 {
		t.Fatal("cancel all with none pending", n, err)
	}
	if _, err := r.svc.AddWake(r.ctx, id, time.Now().Add(-time.Minute), "", ""); err == nil {
		t.Fatal("accepted a past wake")
	}
	for i := range maxWakes {
		if _, err := r.svc.AddWake(r.ctx, id, base.Add(time.Duration(i)*time.Second), "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.svc.AddWake(r.ctx, id, base.Add(time.Hour), "", ""); err == nil {
		t.Fatal("accepted more than the pending limit")
	}
	if _, err := r.svc.AddWake(r.ctx, r.start(""), base, "", ""); err == nil || !strings.Contains(err.Error(), "named") {
		t.Fatal("registered a wake on an ordinary session", err)
	}
}

func TestWakesNeedTheirGrantAndRunOnceEach(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	newAgent(t, r, id)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = func(key string) bool { return key == "granted" }
	later := time.Now().Add(time.Hour)
	a, err := r.svc.AddWake(r.ctx, id, later, "from the granted key", "granted")
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.svc.AddWake(r.ctx, id, later, "from a revoked key", "revoked")
	if err != nil {
		t.Fatal(err)
	}
	ta, tb := r.tokenOf(a.ID), r.tokenOf(b.ID)
	if err := r.svc.DeliverWake(r.ctx, ta); err == nil {
		t.Fatal("the cloud could deliver an early wake")
	}
	// Simulate a host restart and delivery after the requested time, while a turn runs.
	r.restart()
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = func(key string) bool { return key == "granted" }
	r.must(r.cmd(id, "turn.send", map[string]string{"text": "An in-flight assignment"}))
	r.untilCalls(1)
	r.makeDue(ta)
	r.makeDue(tb)
	for _, token := range []string{"made-up", ta, ta, tb, tb} {
		if err := r.svc.DeliverWake(r.ctx, token); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 || turns[1].Trigger != "scheduled" || turns[1].Status != TurnQueued {
		t.Fatalf("expected one queued wake: %+v, %v", turns, err)
	}
	if got := r.texts(id); got[len(got)-1] != notice+"from the granted key" {
		t.Fatalf("queued %q", got)
	}
	if state, err := r.svc.schedule(r.ctx, id, nil, ""); err != nil || len(state.Wakes) != 0 {
		t.Fatal("a delivered or revoked wake stayed pending", state.Wakes, err)
	}
}

// An earlier version kept one wake per agent and one-time schedules; both become wakes, under
// the cloud timers already registered for them.
func TestOldWakesAndOneTimeSchedulesMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, ctx: context.Background(), store: store, svc: New(store, &fake{steer: true}), fake: &fake{}}
	newAgent(t, r, "navi")
	newAgent(t, r, "scout")
	due := ts(time.Now().Add(-time.Minute))
	daily, _ := json.Marshal(AgentSchedule{Kind: "daily", Time: "09:00", Zone: "UTC"})
	once, _ := json.Marshal(AgentSchedule{Kind: "once", At: due, Task: "Write the ship report."})
	for _, q := range []string{
		"CREATE TABLE agent_wakes (session_id TEXT PRIMARY KEY, token TEXT UNIQUE NOT NULL, due_at TEXT NOT NULL, caller TEXT NOT NULL)",
		"INSERT INTO agent_wakes VALUES ('navi','old-wake','" + due + "','granted')",
		"INSERT INTO agent_schedules VALUES ('navi','old-once','granted','" + string(once) + "','" + due + "','r1')",
		"INSERT INTO agent_schedules VALUES ('scout','daily','','" + string(daily) + "','" + ts(time.Now().Add(time.Hour)) + "','r2')",
	} {
		if _, err := store.db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	store.Close()
	for range 2 { // opening again changes nothing more
		if store, err = Open(path); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
	}
	r.store = store
	r.restart()
	r.ctx = context.Background()
	tm := timers{}
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = func(key string) bool { return key == "granted" }
	state, err := r.svc.schedule(r.ctx, "navi", nil, "")
	if err != nil || state.Schedule != nil || len(state.Wakes) != 2 {
		t.Fatalf("migrated: %+v, %v", state, err)
	}
	if scout, err := r.svc.schedule(r.ctx, "scout", nil, ""); err != nil || scout.Schedule == nil || scout.Schedule.Kind != "daily" || scout.Revision != "r2" {
		t.Fatalf("a recurring schedule moved: %+v, %v", scout, err)
	}
	for _, token := range []string{"old-wake", "old-once"} {
		if err := r.svc.DeliverWake(r.ctx, token); err != nil {
			t.Fatal(err)
		}
	}
	got := r.texts("navi")
	if len(got) != 2 || got[0] != notice+wakeMessage || got[1] != notice+"Write the ship report." {
		t.Fatalf("delivered %q", got)
	}
}

func TestDeletingANamedAgentTakesItsProfileAndWakes(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	newAgent(t, r, id)
	live := map[string]bool{}
	r.svc.ChangeWake = func(_ context.Context, token string, at *time.Time) error {
		live[token] = at != nil
		return nil
	}
	later := time.Now().Add(time.Hour)
	for _, msg := range []string{"", "again"} {
		if _, err := r.svc.AddWake(r.ctx, id, later, msg, ""); err != nil {
			t.Fatal(err)
		}
	}
	daily := &AgentSchedule{Kind: "daily", Time: "09:00", Zone: "Europe/Dublin", Task: "Review."}
	if _, err := r.svc.schedule(r.ctx, id, &scheduleEdit{Schedule: daily}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cmd(id, "session.delete", nil); err == nil {
		t.Fatal("an ordinary delete removed a named agent")
	}
	var unpublished bool
	if err := r.svc.DeleteAgent(r.ctx, id, "", func() error { unpublished = true; return nil }, nil); err != nil || !unpublished {
		t.Fatal("not deleted", err)
	}
	if s, _ := r.store.Session(r.ctx, id); s != nil {
		t.Fatal("the permanent chat survived")
	}
	if sess, doc, err := r.svc.ReadAgent(r.ctx, id); err != nil || sess != nil || doc != "" {
		t.Fatal("the profile survived", err)
	}
	for _, table := range []string{"agent_pending_wakes", "agent_schedules"} {
		var n int
		if err := r.store.db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE session_id=?", id).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, "survived", err)
		}
	}
	if len(live) != 3 || live[""] {
		t.Fatalf("expected three cloud timers: %v", live)
	}
	for token, on := range live {
		if on {
			t.Fatalf("cloud timer %s was not cancelled", token)
		}
	}
	if err := r.svc.DeleteAgent(r.ctx, id, "", func() error { return nil }, nil); err == nil {
		t.Fatal("deleted a missing agent")
	}
	if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Navi", Job: "Again", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal("could not reuse the identity", err)
	}
}

// A named agent on this machine sets a wake through outpost-local: it is stored as the local
// caller, so it fires after the machine is re-keyed and with the outside-app MCP off (no grant
// at all), while a grant id stored the old way is still checked as a grant.
func TestALocalWakeFiresWithNoGrant(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	newAgent(t, r, id)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	// No grants at all: the outside-app MCP is off.
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	router := rpc.NewRouter()
	r.svc.Register(router)
	h, _, _ := router.Lookup(wire.MethodAgentsSetWake)
	set := func(caller rpc.Caller, msg string) string {
		at := time.Now().Add(time.Hour).Format(time.RFC3339)
		raw, _ := json.Marshal(wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg})
		res, err := h(&rpc.Call{Ctx: r.ctx, Method: wire.MethodAgentsSetWake, Params: raw, Caller: caller})
		if err != nil {
			t.Fatal(err)
		}
		return *res.(wire.AgentsSetWakeResult).ID
	}
	local := set(rpc.LocalCaller("box1", []string{peer.ScopeView, peer.ScopeSteer}), "from outpost-local")
	grant := set(rpc.Caller{ClientID: "old-grant", Scopes: []string{peer.ScopeSteer}, Delegated: true}, "from a dropped grant")
	var stored []string
	rows, _ := r.store.db.Query("SELECT caller FROM agent_pending_wakes ORDER BY caller")
	for rows.Next() {
		var c string
		rows.Scan(&c)
		stored = append(stored, c)
	}
	rows.Close()
	if strings.Join(stored, ",") != "local:box1,old-grant" {
		t.Fatalf("stored callers: %q", stored)
	}
	r.restart()
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	for _, w := range []string{local, grant} {
		tok := r.tokenOf(w)
		r.makeDue(tok)
		if err := r.svc.DeliverWake(r.ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	got := r.texts(id)
	if len(got) != 1 || got[0] != notice+"from outpost-local" {
		t.Fatalf("delivered %q", got)
	}
}

// A regular chat or a named agent reopens with the current local MCP setting on the next turn.
func TestSessionsFollowLocalMCPSwitch(t *testing.T) {
	for _, kind := range []string{"regular", "named"} {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, false)
			var on atomic.Bool
			r.svc.LocalMCP = func() []string {
				if on.Load() {
					return []string{"/bin/outpost-host", "mcp", "--socket", "/run/x.sock"}
				}
				return nil
			}
			r.svc.MCPURL = "https://mcp.test/mcp"
			id := "navi"
			if kind == "named" {
				newAgent(t, r, id)
				r.must(r.cmd(id, "turn.send", map[string]string{"text": "first"}))
			} else {
				id = r.start("first")
			}
			rt := r.untilCalls(1)
			wantPublic := kind == "named"
			if len(rt.session.LocalMCP) != 0 || (rt.session.MCPURL != "") != wantPublic {
				t.Fatalf("initial configuration: local %v public %q", rt.session.LocalMCP, rt.session.MCPURL)
			}
			for _, enabled := range []bool{true, false} {
				on.Store(enabled)
				rt.events <- AdapterEvent{Kind: EventTurnStarted}
				rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
				r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
				r.must(r.cmd(id, "turn.send", map[string]string{"text": "next"}))
				for r.fake.last() == rt || len(r.fake.last().Calls()) == 0 {
					select {
					case <-r.ctx.Done():
						t.Fatal("the runtime did not pick up the local MCP switch")
					case <-time.After(2 * time.Millisecond):
					}
				}
				rt = r.fake.last()
				if (len(rt.session.LocalMCP) != 0) != enabled || (rt.session.MCPURL != "") != wantPublic {
					t.Fatalf("local enabled %t: local %v public %q", enabled, rt.session.LocalMCP, rt.session.MCPURL)
				}
			}
		})
	}
}

// Once outpost-local reaches the account's other machines, named agents have it alone: the
// public Outpost entry goes, and comes back on the next turn when either switch turns off.
func TestThePublicEntryIsSwappedOutAndBack(t *testing.T) {
	r := newRig(t, false)
	const id = "navi"
	newAgent(t, r, id)
	r.svc.MCPURL = "https://mcp.test/mcp"
	r.svc.LocalMCP = func() []string { return []string{"/bin/outpost-host", "mcp", "--socket", "/run/x.sock"} }
	var public atomic.Bool
	r.svc.PublicMCP = public.Load
	r.must(r.cmd(id, "turn.send", map[string]string{"text": "first"}))
	rt := r.untilCalls(1)
	if rt.session.MCPURL != "" || len(rt.session.LocalMCP) != 4 {
		t.Fatalf("swapped: %q %v", rt.session.MCPURL, rt.session.LocalMCP)
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	public.Store(true)
	r.must(r.cmd(id, "turn.send", map[string]string{"text": "second"}))
	deadline := time.After(10 * time.Second)
	for r.fake.last() == rt || len(r.fake.last().Calls()) == 0 {
		select {
		case <-deadline:
			t.Fatal("the next turn did not get the public entry back")
		case <-time.After(2 * time.Millisecond):
		}
	}
	if next := r.fake.last(); next.session.MCPURL != "https://mcp.test/mcp" {
		t.Fatalf("back: %q", next.session.MCPURL)
	}
}

// rpcCall calls a routed wake/schedule method directly with caller.
func rpcCall(ctx context.Context, router *rpc.Router, method string, params any, caller rpc.Caller) (any, error) {
	h, _, ok := router.Lookup(method)
	if !ok {
		return nil, errors.New("method not routed: " + method)
	}
	raw, _ := json.Marshal(params)
	return h(&rpc.Call{Ctx: ctx, Method: method, Params: raw, Caller: caller})
}

func wireCode(err error) int {
	var we *wire.Error
	if errors.As(err, &we) {
		return we.Code
	}
	return 0
}

// Host authorization for ordinary wakes: only an attributed local caller with steer targeting
// its own open, non-draft session may add, list or cancel wakes; recurring edits stay named-only.
func TestOrdinaryWakeAuthorizationInHost(t *testing.T) {
	r := newRig(t, true)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	router := rpc.NewRouter()
	r.svc.Register(router)

	selfID := r.start("")
	otherID := r.start("")
	const namedID = "navi"
	newAgent(t, r, namedID)

	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	msg := "check CI"
	addParams := func(id string) wire.AgentsSetWakeParams {
		return wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}
	}
	cancelParams := func(id string) wire.AgentsSetWakeParams {
		return wire.AgentsSetWakeParams{SessionID: id, Cancel: wire.Ptr(true)}
	}
	getParams := func(id string) wire.SessionIDParams { return wire.SessionIDParams{SessionID: id} }
	daily := &wire.AgentScheduleSpec{Kind: "daily", Time: wire.Ptr("09:00"), Zone: wire.Ptr("UTC")}

	selfCaller := rpc.LocalSessionCaller("box1", selfID, []string{peer.ScopeView, peer.ScopeSteer})
	viewOnlyLocal := rpc.LocalSessionCaller("box1", selfID, []string{peer.ScopeView})
	unattrLocal := rpc.LocalCaller("box1", []string{peer.ScopeView, peer.ScopeSteer})
	otherLocal := rpc.LocalSessionCaller("box1", otherID, []string{peer.ScopeView, peer.ScopeSteer})
	namedLocal := rpc.LocalSessionCaller("box1", namedID, []string{peer.ScopeView, peer.ScopeSteer})
	sibling := peer.SiblingCaller("box2", string(wire.MachineLevelSteer))
	delegated := rpc.Caller{ClientID: "mcp-key", Scopes: []string{peer.ScopeView, peer.ScopeSteer}, Delegated: true}
	browser := rpc.Caller{ClientID: "browser-1", Scopes: []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeAdmin}}

	// Self-attributed local caller with steer succeeds for add, list and cancel.
	res, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, addParams(selfID), selfCaller)
	if err != nil {
		t.Fatalf("self add: %v", err)
	}
	wakeID := wire.Val(res.(wire.AgentsSetWakeResult).ID, "")
	if wakeID == "" || len(tm) != 1 {
		t.Fatalf("self add result: %+v timers=%d", res, len(tm))
	}
	listed, err := rpcCall(r.ctx, router, wire.MethodAgentsGetSchedule, getParams(selfID), selfCaller)
	if err != nil {
		t.Fatalf("self list: %v", err)
	}
	st := listed.(wire.AgentScheduleState)
	if st.Schedule != nil || st.Revision != "" || len(st.Wakes) != 1 || st.Wakes[0].ID != wakeID {
		t.Fatalf("self list state: %+v", st)
	}

	// Recurring edits remain named-only even for self-attributed local callers.
	if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetSchedule, wire.AgentsSetScheduleParams{SessionID: selfID, Schedule: daily}, selfCaller); wireCode(err) != wire.CodeNotFound {
		t.Fatalf("ordinary setSchedule: want 404, got %v", err)
	}
	if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetSchedule, wire.AgentsSetScheduleParams{SessionID: selfID, Cancel: wire.Ptr(true)}, selfCaller); wireCode(err) != wire.CodeNotFound {
		t.Fatalf("ordinary cancelSchedule: want 404, got %v", err)
	}

	// Denied callers targeting selfID: view-only local, unattributed local, wrong local session,
	// named local targeting ordinary, sibling, delegated public MCP, browser.
	for _, tc := range []struct {
		name   string
		caller rpc.Caller
		code   int
	}{
		{"view-only local", viewOnlyLocal, 403},
		{"unattributed local", unattrLocal, 403},
		{"wrong ordinary session", otherLocal, 403},
		{"named agent targeting ordinary", namedLocal, 403},
		{"sibling targeting ordinary", sibling, wire.CodeNotFound},
		{"delegated public targeting ordinary", delegated, wire.CodeNotFound},
		{"browser targeting ordinary", browser, wire.CodeNotFound},
	} {
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, addParams(selfID), tc.caller); wireCode(err) != tc.code {
			t.Errorf("%s add: want %d, got %v", tc.name, tc.code, err)
		}
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsGetSchedule, getParams(selfID), tc.caller); wireCode(err) != tc.code {
			t.Errorf("%s list: want %d, got %v", tc.name, tc.code, err)
		}
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, cancelParams(selfID), tc.caller); wireCode(err) != tc.code {
			t.Errorf("%s cancel: want %d, got %v", tc.name, tc.code, err)
		}
	}

	// Named agent targets remain allowed for sibling, public delegated, browser and local callers.
	for _, caller := range []rpc.Caller{selfCaller, unattrLocal, sibling, delegated, browser} {
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsGetSchedule, getParams(namedID), caller); err != nil {
			t.Errorf("named target for %+v: %v", caller, err)
		}
	}

	// Self cancel removes the wake and withdraws the timer.
	cancelRes, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, cancelParams(selfID), selfCaller)
	if err != nil || wire.Val(cancelRes.(wire.AgentsSetWakeResult).Cancelled, 0) != 1 || len(tm) != 0 {
		t.Fatalf("self cancel: %+v %v timers=%d", cancelRes, err, len(tm))
	}
}

// Worktree drafts cannot schedule, list or cancel wakes, and a defensive delivery drops the wake
// without starting a turn or looping.
func TestWorktreeDraftRejectsWakes(t *testing.T) {
	r := newRig(t, false)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	gate := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	r.svc.Prepare = func(ctx context.Context, _, _, _, _ string, _ func(gitops.Progress) error) (string, string, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
		return "", "", errors.New("setup failed")
	}
	const draftID = "ses_draft_wake"
	r.must(r.cmd("", "session.start", map[string]any{
		"sessionId": draftID, "harness": "fake", "cwd": "/work", "mode": ModeAsk, "prompt": "hi",
		"worktree": map[string]any{"branch": "topic", "background": true},
	}))
	router := rpc.NewRouter()
	r.svc.Register(router)
	caller := rpc.LocalSessionCaller("box1", draftID, []string{peer.ScopeView, peer.ScopeSteer})
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	// Rejected while preparing and after setup fails (still a draft).
	checkRejected := func(phase string) {
		t.Helper()
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: draftID, At: &at}, caller); wireCode(err) != wire.CodeConflict {
			t.Fatalf("%s add: want 409, got %v", phase, err)
		}
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: draftID}, caller); wireCode(err) != wire.CodeConflict {
			t.Fatalf("%s list: want 409, got %v", phase, err)
		}
		if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: draftID, Cancel: wire.Ptr(true)}, caller); wireCode(err) != wire.CodeConflict {
			t.Fatalf("%s cancel: want 409, got %v", phase, err)
		}
	}
	checkRejected("preparing")
	close(gate)
	r.until(draftID, "failed draft", func(s *Session) bool { return s.Preparation != nil && s.Preparation.Phase == "failed" })
	checkRejected("failed")

	// Even if a wake row were present, DeliverWake consumes it and does not start a turn.
	if _, err := r.store.db.Exec("INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES('w1',?,'tok-draft',?,'local:box1','hi')",
		draftID, ts(time.Now().Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, "tok-draft"); err != nil {
		t.Fatalf("DeliverWake on draft should consume without retry: %v", err)
	}
	var remaining int
	if err := r.store.db.QueryRow("SELECT COUNT(*) FROM agent_pending_wakes WHERE token='tok-draft'").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("draft wake stayed pending: %d %v", remaining, err)
	}
	if turns, err := r.store.Turns(r.ctx, draftID); err != nil || len(turns) != 0 {
		t.Fatalf("draft started a turn: %+v %v", turns, err)
	}
}

// Archiving or deleting an ordinary session clears pending wakes in the same transaction and
// withdraws cloud timers best-effort afterwards. Failed commits leave wakes and timers intact.
// Archived or deleted sessions never silently reopen or retry infinitely on delivery.
func TestArchiveAndDeleteClearOrdinaryWakesAndAvoidSilentReopen(t *testing.T) {
	r := newRig(t, false)
	var tmu sync.Mutex
	tm := timers{}
	r.svc.ChangeWake = func(ctx context.Context, token string, at *time.Time) error {
		tmu.Lock()
		defer tmu.Unlock()
		return tm.change(ctx, token, at)
	}
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	router := rpc.NewRouter()
	r.svc.Register(router)

	id := finished(r, "first")
	caller := rpc.LocalSessionCaller("box1", id, []string{peer.ScopeView, peer.ScopeSteer})
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	msg := "follow up"
	res, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}, caller)
	if err != nil {
		t.Fatal(err)
	}
	tok := r.tokenOf(wire.Val(res.(wire.AgentsSetWakeResult).ID, ""))

	// A failed archive commit must NOT clear wakes or withdraw timers.
	if _, err := r.store.db.Exec(`CREATE TRIGGER no_archive_wake BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cmd(id, "session.archive", nil); err == nil {
		t.Fatal("archive should have failed")
	}
	if _, err := r.store.db.Exec(`DROP TRIGGER no_archive_wake`); err != nil {
		t.Fatal(err)
	}
	if len(tm) != 1 || tm[tok].IsZero() {
		t.Fatalf("failed archive withdrew timer: %v", tm)
	}
	if wakes, err := r.store.wakes(r.ctx, id); err != nil || len(wakes) != 1 {
		t.Fatalf("failed archive cleared wakes: %+v %v", wakes, err)
	}

	// Successful archive clears pending wakes and withdraws the cloud timer.
	r.must(r.cmd(id, "session.archive", nil))
	if len(tm) != 0 {
		t.Fatalf("archive left cloud timers: %v", tm)
	}
	if wakes, err := r.store.wakes(r.ctx, id); err != nil || len(wakes) != 0 {
		t.Fatalf("archive left pending wakes: %+v %v", wakes, err)
	}
	// Late delivery of the old token is a no-op and does not reopen the archived session.
	if err := r.svc.DeliverWake(r.ctx, tok); err != nil {
		t.Fatalf("late delivery after archive: %v", err)
	}
	if sess, _ := r.store.Session(r.ctx, id); sess == nil || sess.ArchivedAt == nil {
		t.Fatalf("late delivery reopened archived session: %+v", sess)
	}
	// Archived session refuses new wakes and wake listing.
	if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at}, caller); wireCode(err) != wire.CodeConflict {
		t.Fatalf("add on archived: want 409, got %v", err)
	}
	if _, err := rpcCall(r.ctx, router, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: id}, caller); wireCode(err) != wire.CodeConflict {
		t.Fatalf("list on archived: want 409, got %v", err)
	}

	// Defensive: even if a wake row survived on an archived session, DeliverWake consumes it
	// without reopening or retrying infinitely.
	if _, err := r.store.db.Exec("INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES('w-arch',?,'tok-arch',?,'local:box1','stale')",
		id, ts(time.Now().Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, "tok-arch"); err != nil {
		t.Fatalf("DeliverWake on archived: %v", err)
	}
	if sess, _ := r.store.Session(r.ctx, id); sess == nil || sess.ArchivedAt == nil {
		t.Fatalf("DeliverWake silently reopened archived session: %+v", sess)
	}
	if wakes, _ := r.store.wakes(r.ctx, id); len(wakes) != 0 {
		t.Fatalf("archived wake was not consumed: %+v", wakes)
	}

	// Recover also clears any leftover wakes on an archived session and withdraws their timers.
	if _, err := r.store.db.Exec("INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES('w-rec',?,'tok-rec',?,'local:box1','stale')",
		id, ts(time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	tm["tok-rec"] = time.Now().Add(time.Hour)
	if err := r.svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	if wakes, _ := r.store.wakes(r.ctx, id); len(wakes) != 0 || len(tm) != 0 {
		t.Fatalf("recovery left archived wakes or timers: wakes=%+v tm=%v", wakes, tm)
	}

	// Delete clears pending wakes and withdraws timers; orphaned wake delivery consumes without retry.
	id2 := finished(r, "second")
	router = rpc.NewRouter()
	r.svc.Register(router)
	caller2 := rpc.LocalSessionCaller("box1", id2, []string{peer.ScopeView, peer.ScopeSteer})
	if _, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id2, At: &at, Message: &msg}, caller2); err != nil {
		t.Fatal(err)
	}
	if len(tm) != 1 {
		t.Fatalf("expected 1 timer before delete, got %d", len(tm))
	}
	r.must(r.cmd(id2, "session.delete", nil))
	if len(tm) != 0 {
		t.Fatalf("delete left cloud timers: %v", tm)
	}
	if wakes, _ := r.store.wakes(r.ctx, id2); len(wakes) != 0 {
		t.Fatalf("delete left pending wakes: %+v", wakes)
	}
	if _, err := r.store.db.Exec("INSERT INTO agent_pending_wakes(id,session_id,token,due_at,caller,message) VALUES('w-gone',?,'tok-gone',?,'local:box1','orphan')",
		id2, ts(time.Now().Add(-time.Minute))); err != nil {
		t.Fatal(err)
	}
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	if err := r.svc.DeliverWake(r.ctx, "tok-gone"); err != nil {
		t.Fatalf("DeliverWake for deleted session should consume without retry: %v", err)
	}
	var count int
	if err := r.store.db.QueryRow("SELECT COUNT(*) FROM agent_pending_wakes WHERE token='tok-gone'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted session orphan wake survived: %d %v", count, err)
	}
}

// Concurrent wake adds/deliveries racing session.archive or session.delete never deadlock
// (consistent wakeMu -> session lock order) and never leave wakes or timers behind.
func TestArchiveAndDeleteRaceWithWakes(t *testing.T) {
	for _, op := range []string{"session.archive", "session.delete"} {
		t.Run(op, func(t *testing.T) {
			r := newRig(t, true)
			var tmu sync.Mutex
			tm := timers{}
			r.svc.ChangeWake = func(ctx context.Context, token string, at *time.Time) error {
				tmu.Lock()
				defer tmu.Unlock()
				return tm.change(ctx, token, at)
			}
			r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
			router := rpc.NewRouter()
			r.svc.Register(router)

			for iter := range 10 {
				id := r.start("")
				caller := rpc.LocalSessionCaller("box1", id, []string{peer.ScopeView, peer.ScopeSteer})
				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					for i := range 5 {
						at := time.Now().Add(time.Duration(i+1) * time.Hour).UTC().Format(time.RFC3339)
						msg := "race"
						_, _ = rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}, caller)
					}
				}()
				go func() {
					defer wg.Done()
					_, _ = r.cmd(id, op, nil)
				}()
				wg.Wait()
				if wakes, err := r.store.wakes(r.ctx, id); err != nil || len(wakes) != 0 {
					t.Fatalf("iter %d: %s left wakes: %+v %v", iter, op, wakes, err)
				}
				tmu.Lock()
				left := len(tm)
				tmu.Unlock()
				if left != 0 {
					t.Fatalf("iter %d: %s left %d cloud timers", iter, op, left)
				}
			}
		})
	}
}

// A wake firing after the session's workspace folder was removed never recreates the folder,
// consumes the wake (no infinite retry), and makes the terminal failure visible on the turn
// and session.
func TestMissingWorkspaceFailsVisiblyWithoutRecreationOrRetry(t *testing.T) {
	r := newRig(t, false)
	home := t.TempDir()
	work := filepath.Join(home, "worktree-a")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	f := fence.New(home)
	r.svc.Folder = FolderCheck(&f)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	router := rpc.NewRouter()
	r.svc.Register(router)

	const id = "ses_missing_cwd"
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": work, "mode": ModeAsk, "prompt": "start"}))
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-missing-cwd")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })

	caller := rpc.LocalSessionCaller("box1", id, []string{peer.ScopeView, peer.ScopeSteer})
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	msg := "resume in deleted worktree"
	res, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}, caller)
	if err != nil {
		t.Fatal(err)
	}
	tok := r.tokenOf(wire.Val(res.(wire.AgentsSetWakeResult).ID, ""))

	// Remove the workspace on disk and restart the host so resume would have to reopen it.
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	r.restart()
	r.svc.Folder = FolderCheck(&f)
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	r.makeDue(tok)

	if err := r.svc.DeliverWake(r.ctx, tok); err != nil {
		t.Fatalf("DeliverWake returned retryable error: %v", err)
	}
	// Wake row was atomically consumed (no infinite retry).
	if wakes, _ := r.store.wakes(r.ctx, id); len(wakes) != 0 {
		t.Fatalf("wake stayed pending: %+v", wakes)
	}
	// Failure is visible on the session and the wake turn.
	sess := r.until(id, "failed", func(s *Session) bool { return s.Status == StatusFailed })
	if sess.LastError == nil || !strings.Contains(sess.LastError.Message, "does not exist") {
		t.Fatalf("expected visible folder missing error, got %+v", sess.LastError)
	}
	turns, err := r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 || turns[1].Status != TurnFailed || turns[1].Failure == nil || !strings.Contains(turns[1].Failure.Message, "does not exist") {
		t.Fatalf("expected visible failed turn: %+v %v", turns, err)
	}
	// Workspace must never have been recreated.
	if _, err := os.Stat(work); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("workspace was recreated: stat err = %v", err)
	}
}

// An ordinary self-wake survives a host restart, resumes the native conversation once even on
// replay, and delivers the wake notice and message.
func TestOrdinarySelfWakeSurvivesRestartReplayAndResumesNatively(t *testing.T) {
	r := newRig(t, false)
	tm := timers{}
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	router := rpc.NewRouter()
	r.svc.Register(router)

	id := r.start("initial task")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-ord-1")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })

	caller := rpc.LocalSessionCaller("box1", id, []string{peer.ScopeView, peer.ScopeSteer})
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	msg := "check deployment"
	res, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}, caller)
	if err != nil {
		t.Fatal(err)
	}
	tok := r.tokenOf(wire.Val(res.(wire.AgentsSetWakeResult).ID, ""))

	r.restart()
	r.svc.ChangeWake = tm.change
	r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
	r.makeDue(tok)

	// Deliver twice (replay) — must run exactly once and resume natively.
	for range 2 {
		if err := r.svc.DeliverWake(r.ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	got := r.startedWith(id, nil, 1)
	if len(got) != 1 || got[0] != "start:"+notice+msg {
		t.Fatalf("woken turn: %q", got)
	}
	resumed := r.fake.last()
	if resumed.session.NativeID == nil || *resumed.session.NativeID != "native-ord-1" || !resumed.session.RequireResume {
		t.Fatalf("did not resume natively: %+v", resumed.session)
	}
	if turns, err := r.store.Turns(r.ctx, id); err != nil || len(turns) != 2 || turns[1].Trigger != "scheduled" {
		t.Fatalf("turns after replay: %+v %v", turns, err)
	}
}

// Ordinary scheduled wakes preserve normal queue ordering behind active turns, never answer or
// cancel parked human questions (even across queue drain and host restart recovery), run after
// the human's answer, and unblock when the question is dismissed.
func TestOrdinaryScheduledWakesRespectParkedQuestionsAndQueueOrdering(t *testing.T) {
	deliverSelfWake := func(t *testing.T, r *rig, id, msg string) {
		t.Helper()
		tm := timers{}
		r.svc.ChangeWake = tm.change
		r.svc.CanWake = peer.CanWake(&peer.Store{Dir: t.TempDir()}, nil)
		router := rpc.NewRouter()
		r.svc.Register(router)
		caller := rpc.LocalSessionCaller("box1", id, []string{peer.ScopeView, peer.ScopeSteer})
		at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		res, err := rpcCall(r.ctx, router, wire.MethodAgentsSetWake, wire.AgentsSetWakeParams{SessionID: id, At: &at, Message: &msg}, caller)
		if err != nil {
			t.Fatal(err)
		}
		tok := r.tokenOf(wire.Val(res.(wire.AgentsSetWakeResult).ID, ""))
		r.makeDue(tok)
		if err := r.svc.DeliverWake(r.ctx, tok); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Normal queue ordering behind an active turn (no parked question): [wake, user].
	t.Run("normal queue order without parked question", func(t *testing.T) {
		r := newRig(t, false)
		id := r.start("first")
		rt := r.untilCalls(1)
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		deliverSelfWake(t, r, id, "wake-turn")
		r.must(r.cmd(id, "turn.send", map[string]any{"text": "user-after-wake", "delivery": "queue"}))

		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		r.untilCalls(2)
		if got := rt.Calls()[1]; got != "start:"+notice+"wake-turn" {
			t.Fatalf("second turn = %q, want wake first", got)
		}
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		r.untilCalls(3)
		if got := rt.Calls()[2]; got != "start:user-after-wake" {
			t.Fatalf("third turn = %q, want user after wake", got)
		}
	})

	// 2. Queued wake stays parked when an active turn ends leaving an async parked question.
	t.Run("turn ending with async parked question holds queued wake", func(t *testing.T) {
		r := newRig(t, false)
		id := r.start("work")
		rt := r.untilCalls(1)
		rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-async")}
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{
			Key: "q-async", Kind: "question", Title: "Clarify", Answer: AnswerMessage,
			Questions: []Question{{ID: "q1", Text: "Deploy to prod?"}},
		}}
		s := r.until(id, "pending request", func(s *Session) bool { return s.PendingRequest != nil })
		reqID := s.PendingRequest.ID
		deliverSelfWake(t, r, id, "check deploy")

		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		s = r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting && s.ActiveTurnID == nil })
		time.Sleep(50 * time.Millisecond)
		if calls := rt.Calls(); len(calls) != 1 {
			t.Fatalf("queued wake started despite async parked question: %v", calls)
		}
		req, _ := r.store.Request(r.ctx, reqID)
		if req.Status != RequestPending || s.PendingRequest == nil || s.PendingRequest.ID != reqID {
			t.Fatalf("queued wake disturbed parked question: status=%s pending=%+v req=%+v", s.Status, s.PendingRequest, req)
		}
		queued, _ := r.store.TurnsWithStatus(r.ctx, id, TurnQueued)
		if len(queued) != 1 || queued[0].Trigger != "scheduled" {
			t.Fatalf("expected wake to remain queued: %+v", queued)
		}
	})

	// 3. Parked question + wake + restart recovery + human answer first (composer & card) + dismiss unblocks (stop & skip).
	for _, resolution := range []string{"composer", "card", "stop", "skip"} {
		t.Run("parked question "+resolution, func(t *testing.T) {
			r := newRig(t, false)
			id, reqID := waitOn(r, "question")
			r.restart()

			// Wake arrives while parked: stays queued, does not answer or cancel question.
			deliverSelfWake(t, r, id, "wake-after-human")
			r.quiet()
			s, _ := r.store.Session(r.ctx, id)
			req, _ := r.store.Request(r.ctx, reqID)
			if s.Status != StatusWaiting || s.PendingRequest == nil || s.PendingRequest.ID != reqID || req.Status != RequestPending {
				t.Fatalf("wake disturbed parked question: sess=%+v req=%+v", s, req)
			}

			// Restart recovery must NOT drain the ordinary scheduled turn or cancel the question.
			r.restart()
			r.quiet()
			s, _ = r.store.Session(r.ctx, id)
			req, _ = r.store.Request(r.ctx, reqID)
			queued, _ := r.store.TurnsWithStatus(r.ctx, id, TurnQueued)
			if s.Status != StatusWaiting || s.PendingRequest == nil || req.Status != RequestPending || len(queued) != 1 {
				t.Fatalf("recovery disturbed parked question or wake: sess=%+v req=%+v queued=%+v", s, req, queued)
			}

			// message.send_now on the queued scheduled wake is also refused while parked.
			msgItem, _ := r.store.TurnMessage(r.ctx, queued[0].ID)
			if _, err := r.cmd(id, "message.send_now", map[string]string{"messageId": msgItem.ID}); code(err) != "conflict" {
				t.Fatalf("send_now on parked scheduled wake: want conflict, got %v", err)
			}

			switch resolution {
			case "composer", "card":
				if resolution == "composer" {
					r.must(r.cmd(id, "turn.send", map[string]any{"text": "use Postgres"}))
				} else {
					r.must(r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "accept", "answers": map[string][]string{"q1": {"Postgres"}}}))
				}
				// Human answer runs FIRST, ahead of the queued wake!
				got := r.startedWith(id, nil, 1)
				if len(got) != 1 || !strings.Contains(got[0], "Postgres") {
					t.Fatalf("%s: human answer did not run first: %q", resolution, got)
				}
				rt := r.fake.last()
				rt.events <- AdapterEvent{Kind: EventTurnStarted}
				rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
				// Queued wake drains right after the human answer turn completes.
				r.untilCalls(2)
				if got := rt.Calls()[1]; got != "start:"+notice+"wake-after-human" {
					t.Fatalf("%s: queued wake did not drain after human answer: %q", resolution, got)
				}
			case "stop", "skip":
				if resolution == "stop" {
					r.must(r.cmd(id, "turn.interrupt", map[string]any{}))
				} else {
					r.must(r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "decline"}))
				}
				// Dismissing immediately unblocks the queued wake!
				got := r.startedWith(id, nil, 1)
				if len(got) != 1 || got[0] != "start:"+notice+"wake-after-human" {
					t.Fatalf("%s: dismiss did not unblock wake: %q", resolution, got)
				}
			}
		})
	}

	// 4. Regression: humanAnswer priority applies ONLY to ordinary sessions with a queued wake
	// at the head; named sessions and ordinary sessions with only queued user turns preserve
	// existing FIFO queue ordering.
	for _, tc := range []struct {
		name    string
		named   bool
		trigger string
	}{
		{"named session keeps queued scheduled turn first", true, "scheduled"},
		{"named session keeps queued user turn first", true, "user"},
		{"ordinary session keeps queued user-only turn first", false, "user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, false)
			id, reqID := waitOn(r, "question")
			r.restart()
			s, err := r.store.Session(r.ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.named {
				s.Agent = &AgentProfile{Job: "watch", Revision: "rev"}
				s.Title = ptr("Navi")
				if _, err := r.store.Commit(r.ctx, Write{AgentDocument: &AgentDocument{ID: id, Document: "instructions"}}); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now().UTC()
			qTurn := &Turn{ID: "trn-queued-1", SessionID: id, Ordinal: 2, Status: TurnQueued, Trigger: tc.trigger, StartedAt: now}
			qItem := &Item{ID: "itm-queued-1", SessionID: id, TurnID: qTurn.ID, Ordinal: 10, Type: "user_message", Status: ItemCompleted,
				StartedAt: now, EndedAt: &now, Body: body(map[string]any{"text": "earlier-queued", "images": []string{}, "intent": "queued"})}
			r.seed([]any{s, qTurn, qItem})

			r.must(r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "accept", "answers": map[string][]string{"q1": {"Postgres"}}}))
			got := r.startedWith(id, nil, 1)
			if len(got) != 1 || got[0] != "start:earlier-queued" {
				t.Fatalf("%s: expected earlier queued turn first, got %q", tc.name, got)
			}
			rt := r.fake.last()
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
			r.untilCalls(2)
			if !strings.Contains(rt.Calls()[1], "Postgres") {
				t.Fatalf("%s: expected reply second, got %q", tc.name, rt.Calls()[1])
			}
		})
	}

	// 5. Regression: Stop (turn.interrupt) on a waiting named session or an ordinary session
	// with a user-only queued turn does not auto-start queued work, while EventRequestClosed on
	// an ordinary session with a queued wake unblocks that wake.
	for _, tc := range []struct {
		name    string
		named   bool
		trigger string
	}{
		{"stop on named waiting session keeps queued wake paused", true, "scheduled"},
		{"stop on ordinary waiting session keeps queued user turn paused", false, "user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, false)
			id, _ := waitOn(r, "question")
			r.restart()
			s, err := r.store.Session(r.ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.named {
				s.Agent = &AgentProfile{Job: "watch", Revision: "rev"}
				s.Title = ptr("Navi")
				if _, err := r.store.Commit(r.ctx, Write{AgentDocument: &AgentDocument{ID: id, Document: "instructions"}}); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now().UTC()
			qTurn := &Turn{ID: "trn-stop-queued", SessionID: id, Ordinal: 2, Status: TurnQueued, Trigger: tc.trigger, StartedAt: now}
			qItem := &Item{ID: "itm-stop-queued", SessionID: id, TurnID: qTurn.ID, Ordinal: 10, Type: "user_message", Status: ItemCompleted,
				StartedAt: now, EndedAt: &now, Body: body(map[string]any{"text": "queued-behind-stop", "images": []string{}, "intent": "queued"})}
			r.seed([]any{s, qTurn, qItem})

			r.must(r.cmd(id, "turn.interrupt", map[string]any{}))
			r.quiet()
			s, _ = r.store.Session(r.ctx, id)
			queued, _ := r.store.TurnsWithStatus(r.ctx, id, TurnQueued)
			if s.Status != StatusIdle || s.PendingRequest != nil || len(queued) != 1 {
				t.Fatalf("%s: status=%s pending=%+v queued=%+v", tc.name, s.Status, s.PendingRequest, queued)
			}
		})
	}

	t.Run("harness closing parked question unblocks ordinary queued wake", func(t *testing.T) {
		r := newRig(t, false)
		id := r.start("work")
		rt := r.untilCalls(1)
		rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-close")}
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{
			Key: "q-close", Kind: "question", Title: "Clarify", Answer: AnswerMessage,
			Questions: []Question{{ID: "q1", Text: "Continue?"}},
		}}
		r.until(id, "pending request", func(s *Session) bool { return s.PendingRequest != nil })
		deliverSelfWake(t, r, id, "wake-after-close")
		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting && s.ActiveTurnID == nil })

		rt.events <- AdapterEvent{Kind: EventRequestClosed, RequestKey: "q-close"}
		r.untilCalls(2)
		if got := rt.Calls()[1]; got != "start:"+notice+"wake-after-close" {
			t.Fatalf("expected queued wake after harness closed parked question, got %q", got)
		}
	})
}
