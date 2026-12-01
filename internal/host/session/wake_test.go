package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
