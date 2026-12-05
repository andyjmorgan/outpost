//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"strings"
	"testing"
)

func TestReloadWaitsForExitAndRetriesOnce(t *testing.T) {
	r := newRig(t, false)
	id := finished(r, "first")
	old := r.fake.last()
	// Close returns before exit. A retry and a send from another client arrive in that gap.
	exit := r.fake.gate("exit")
	cmd := Command{ID: "reload", Op: ReloadCapability, SessionID: id}
	reloaded := make(chan error, 2)
	reload := func() {
		_, err := r.svc.Execute(r.ctx, cmd)
		reloaded <- err
	}
	go reload()
	if rt := r.untilCalls(2); rt != old || rt.Calls()[1] != "close" {
		t.Fatal("expected to close the original process")
	}
	go reload()
	sent := make(chan error, 1)
	go func() {
		_, err := r.svc.Execute(r.ctx, Command{ID: "next", SessionID: id, Op: "turn.send", Args: body(map[string]string{"text": "next"})})
		sent <- err
	}()
	close(exit)
	for range 2 {
		if err := <-reloaded; err != nil {
			t.Fatal(err)
		}
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	next := r.untilCalls(1)
	if next == old {
		t.Fatal("the old runtime is still current")
	}
	if len(r.fake.rts) != 2 || !next.session.RequireResume || *next.session.NativeID != "native-"+id ||
		len(next.Calls()) != 1 || next.Calls()[0] != "start:next" {
		t.Fatalf("expected one replacement and only the follow-up prompt: %+v", next.Calls())
	}
	if err := r.svc.apply(r.ctx, id, old, AdapterEvent{Kind: EventExit, Status: TurnFailed}); err != nil {
		t.Fatal(err)
	}
	sess, err := r.store.Session(r.ctx, id)
	if err != nil || sess.ReloadedAt == nil || sess.ActiveTurnID == nil {
		t.Fatalf("reload or concurrent send was lost: %+v, %v", sess, err)
	}
}

func TestReloadCanRetryWhileOldProcessIsExiting(t *testing.T) {
	r := newRig(t, false)
	id := finished(r, "first")
	old := r.fake.last()
	exit := r.fake.gate("exit")
	ctx, cancel := context.WithCancel(r.ctx)
	rejected := make(chan error, 1)
	go func() {
		_, err := r.svc.Execute(ctx, Command{ID: "reload", Op: ReloadCapability, SessionID: id})
		rejected <- err
	}()
	r.untilCalls(2)
	cancel()
	if err := <-rejected; err != context.Canceled || r.fake.last() != old {
		t.Fatalf("opened a replacement before the previous process exited: %v", err)
	}
	close(exit)
	r.must(r.cmd(id, ReloadCapability, nil))
	if r.fake.last() == old || len(r.fake.last().Calls()) != 0 {
		t.Fatal("retry should open exactly one idle replacement")
	}
}

func TestReloadRefusesActiveWork(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		event        AdapterEvent
	}{
		{"turn", "current turn", AdapterEvent{Kind: EventTurnStarted}},
		{"approval", "pending request", AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "req", Kind: "command"}}},
		{"task", "background work", AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "job"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, false)
			id := finished(r, "first")
			rt := r.fake.last()
			if err := r.svc.apply(r.ctx, id, rt, tc.event); err != nil {
				t.Fatal(err)
			}
			if _, err := r.cmd(id, ReloadCapability, nil); code(err) != "conflict" || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("got %v", err)
			}
			if len(rt.Calls()) != 1 || r.fake.last() != rt {
				t.Fatal("reload disturbed the running process")
			}
		})
	}
	r := newRig(t, false)
	id, _ := bgAgent(r)
	if _, err := r.cmd(id, ReloadCapability, nil); code(err) != "conflict" {
		t.Fatalf("reloaded with a live background sub-agent: %v", err)
	}
}

func TestReloadOpensDormantSessionWithoutSending(t *testing.T) {
	r := newRig(t, false)
	id := r.start("")
	r.must(r.cmd(id, ReloadCapability, nil))
	rt := r.fake.last()
	if rt == nil || rt.session.RequireResume || len(rt.Calls()) != 0 {
		t.Fatal("empty chat should open with no turn")
	}
}

func TestFailedReloadReceiptLeavesSessionRetryable(t *testing.T) {
	r := newRig(t, false)
	id := finished(r, "first")
	if _, err := r.store.db.Exec(`CREATE TRIGGER reject_reload BEFORE INSERT ON receipts WHEN NEW.op = 'session.reload' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	cmd := Command{ID: "retry", SessionID: id, Op: ReloadCapability}
	if _, err := r.svc.Execute(r.ctx, cmd); err == nil {
		t.Fatal("acknowledged reload without a receipt")
	}
	details, err := r.svc.InspectIf(r.ctx, id, true)
	if err != nil || !details.Dormant {
		t.Fatalf("unrecorded replacement is still live: %+v, %v", details, err)
	}
	if _, err := r.store.db.Exec("DROP TRIGGER reject_reload"); err != nil {
		t.Fatal(err)
	}
	r.must(r.svc.Execute(r.ctx, cmd))
	if rt := r.fake.last(); rt.session.NativeID == nil || *rt.session.NativeID != "native-"+id || len(rt.Calls()) != 0 {
		t.Fatal("retry did not resume the conversation")
	}
}
