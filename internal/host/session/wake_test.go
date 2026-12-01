package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestWakeNeedsItsLocalPermitAndOnlyQueuesOnce(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	_, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Navi", Job: "Check changes", Harness: "fake"}, "instructions")
	if err != nil {
		t.Fatal(err)
	}
	var last string
	var fail bool
	cloud := func(_ context.Context, token string, at *time.Time) error {
		if fail {
			return errors.New("cloud unavailable")
		}
		if at != nil {
			last = token
		}
		return nil
	}
	r.svc.ChangeWake = cloud
	r.svc.CanWake = func(key string) bool { return key == "granted" }
	later := time.Now().Add(time.Hour)
	if err := r.svc.SetWake(r.ctx, id, &later, "granted"); err != nil {
		t.Fatal(err)
	}
	first := last
	if err := r.svc.DeliverWake(r.ctx, first); err == nil {
		t.Fatal("the cloud could deliver an early wake")
	}
	at := later.Add(time.Hour)
	fail = true
	if err := r.svc.SetWake(r.ctx, id, &at, "granted"); err == nil {
		t.Fatal("reported success before the cloud accepted")
	}
	fail = false
	var token string
	if err := r.store.db.QueryRow("SELECT token FROM agent_wakes WHERE session_id=?", id).Scan(&token); err != nil || token != first {
		t.Fatal("failed replacement lost its previous wake", err)
	}
	if err := r.svc.SetWake(r.ctx, id, &at, "granted"); err != nil {
		t.Fatal(err)
	}
	second := last
	for _, key := range []string{"made-up", first} {
		if err := r.svc.DeliverWake(r.ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.svc.SetWake(r.ctx, id, nil, "granted"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.SetWake(r.ctx, id, &at, "granted"); err != nil {
		t.Fatal(err)
	}
	// Simulate disconnection, a host restart and delivery after the requested time.
	r.restart()
	r.svc.ChangeWake = cloud
	r.svc.CanWake = func(key string) bool { return key == "granted" }
	r.must(r.cmd(id, "turn.send", map[string]string{"text": "An in-flight assignment"}))
	r.untilCalls(1)
	if _, err := r.store.db.Exec("UPDATE agent_wakes SET due_at=? WHERE token=?", ts(time.Now().Add(-time.Minute)), last); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.svc.DeliverWake(r.ctx, last); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 || turns[1].Trigger != "scheduled" || turns[1].Status != TurnQueued {
		t.Fatalf("expected one queued wake: %+v, %v", turns, err)
	}
	r.svc.CanWake = func(string) bool { return false }
	at = later
	if err := r.svc.SetWake(r.ctx, id, &at, "revoked"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.db.Exec("UPDATE agent_wakes SET due_at=? WHERE token=?", ts(time.Now().Add(-time.Minute)), last); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeliverWake(r.ctx, last); err != nil {
		t.Fatal(err)
	}
	turns, err = r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 {
		t.Fatal("delivered a revoked grant", err)
	}
	if err := r.svc.SetWake(r.ctx, r.start(""), &later, "granted"); err == nil || !strings.Contains(err.Error(), "named") {
		t.Fatal("registered a wake on an ordinary session", err)
	}
}

func TestDeletingANamedAgentTakesItsProfileAndWake(t *testing.T) {
	r := newRig(t, true)
	const id = "navi"
	if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Navi", Job: "Check changes", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal(err)
	}
	live := map[string]bool{}
	r.svc.ChangeWake = func(_ context.Context, token string, at *time.Time) error {
		live[token] = at != nil
		return nil
	}
	later := time.Now().Add(time.Hour)
	if err := r.svc.SetWake(r.ctx, id, &later, ""); err != nil {
		t.Fatal(err)
	}
	daily := &wire.AgentSchedule{Kind: "daily", Time: "09:00", Zone: "Europe/Dublin", Task: "Review."}
	if _, err := r.svc.schedule(r.ctx, id, &scheduleEdit{Schedule: daily}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cmd(id, "session.delete", nil); err == nil {
		t.Fatal("an ordinary delete removed a named agent")
	}
	var unpublished bool
	if err := r.svc.DeleteAgent(r.ctx, id, func() error { unpublished = true; return nil }, nil); err != nil || !unpublished {
		t.Fatal("not deleted", err)
	}
	if s, _ := r.store.Session(r.ctx, id); s != nil {
		t.Fatal("the permanent chat survived")
	}
	if sess, doc, err := r.svc.ReadAgent(r.ctx, id); err != nil || sess != nil || doc != "" {
		t.Fatal("the profile survived", err)
	}
	for _, table := range []string{"agent_wakes", "agent_schedules"} {
		var n int
		if err := r.store.db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE session_id=?", id).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, "survived", err)
		}
	}
	if len(live) != 2 || live[""] {
		t.Fatalf("expected two cloud timers: %v", live)
	}
	for token, on := range live {
		if on {
			t.Fatalf("cloud timer %s was not cancelled", token)
		}
	}
	if err := r.svc.DeleteAgent(r.ctx, id, func() error { return nil }, nil); err == nil {
		t.Fatal("deleted a missing agent")
	}
	if _, err := r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: "Navi", Job: "Again", Harness: "fake"}, "instructions"); err != nil {
		t.Fatal("could not reuse the identity", err)
	}
}
