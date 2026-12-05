//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
