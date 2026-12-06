//go:build unix

package session

import (
	"context"
	"strings"
	"testing"
	"time"
)

func applyEvents(t *testing.T, r *rig, id string, rt Runtime, events ...AdapterEvent) {
	t.Helper()
	for _, event := range events {
		if err := r.svc.apply(r.ctx, id, rt, event); err != nil {
			t.Fatal(err)
		}
	}
}

// Completion stops a process in any state, retains its conversation and resumes on demand.
func TestCompletionClosesTheRuntimeAndResumesOnTheNextMessage(t *testing.T) {
	for _, state := range []string{"idle", "running", "waiting", "background"} {
		t.Run(state, func(t *testing.T) {
			r := newRig(t, false)
			id := r.start("first")
			rt := r.untilCalls(1)
			applyEvents(t, r, id, rt,
				AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-conversation")},
				AdapterEvent{Kind: EventTurnStarted},
				AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "answer", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]string{"text": "Saved work"})}},
			)
			if state == "background" {
				applyEvents(t, r, id, rt,
					AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "bg", Type: "subagent", Status: ItemRunning, Body: body(map[string]any{"background": true})}},
					AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "task", Key: "bg"}}},
				)
			}
			if state == "idle" || state == "background" {
				applyEvents(t, r, id, rt, AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
			} else {
				// These messages must stay in history without running after completion.
				r.must(r.cmd(id, "turn.send", map[string]any{"text": "queued", "messageId": "queued-message"}))
				if state == "waiting" {
					applyEvents(t, r, id, rt, AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "approval", Kind: "command", Title: "Run a command"}})
				}
			}
			before, err := r.store.Items(r.ctx, id, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			cmd := Command{ID: "complete-once", SessionID: id, Op: "session.archive"}
			seq := r.must(r.svc.Execute(r.ctx, cmd))
			r.untilCalls(2)
			if n := count(rt, "close"); n != 1 {
				t.Fatalf("closed %d times: %v", n, rt.Calls())
			}
			if got := r.must(r.svc.Execute(r.ctx, cmd)); got != seq {
				t.Fatalf("retry returned %d, want %d", got, seq)
			}
			sess, err := r.store.Session(r.ctx, id)
			if err != nil || sess.ArchivedAt == nil || sess.Status != StatusIdle || sess.ActiveTurnID != nil || sess.PendingRequest != nil || len(sess.BackgroundTasks) != 0 {
				t.Fatalf("completed session: %+v, %v", sess, err)
			}
			after, err := r.store.Items(r.ctx, id, 0, 100)
			if err != nil || len(after) != len(before) {
				t.Fatalf("history changed length: %d -> %d, %v", len(before), len(after), err)
			}
			for i, item := range after {
				if item.ID != before[i].ID || !terminal(item.Status) {
					t.Fatalf("history lost or still running: %+v", item)
				}
			}
			requests, err := r.store.Requests(r.ctx, id, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, req := range requests {
				if req.Status != RequestCancelled || req.Answer != AnswerNone {
					t.Fatalf("request outlived completion: %+v", req)
				}
			}
			turns, err := r.store.Turns(r.ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			for _, turn := range turns {
				if turn.EndedAt == nil || turn.Status != TurnCompleted && turn.Status != TurnInterrupted {
					t.Fatalf("turn outlived completion: %+v", turn)
				}
			}
			// Old events and read-only inspections cannot start work again.
			applyEvents(t, r, id, rt, AdapterEvent{Kind: EventTurnStarted}, AdapterEvent{Kind: EventExit})
			if d, err := r.svc.Inspect(r.ctx, id); err != nil || !d.Dormant || r.fake.last() != rt {
				t.Fatalf("inspecting completed session: %+v, %v", d, err)
			}
			if _, err := r.svc.liveRuntime(r.ctx, id); code(err) != "conflict" {
				t.Fatalf("completed session opened a runtime: %v", err)
			}
			if _, err := r.cmd(id, ReloadCapability, nil); code(err) != "conflict" {
				t.Fatalf("completed session reloaded its runtime: %v", err)
			}
			r.must(r.cmd(id, "session.archive", map[string]any{"archived": false}))
			if r.fake.last() != rt || count(rt, "close") != 1 {
				t.Fatal("reopening started a process or repeated shutdown")
			}
			r.must(r.cmd(id, "turn.send", map[string]any{"text": "one more thing"}))
			if calls := r.startedWith(id, rt, 1); strings.Join(calls, ",") != "start:one more thing" {
				t.Fatalf("reopened session got %v", calls)
			}
			next := r.fake.last()
			if next.session.NativeID == nil || *next.session.NativeID != "native-conversation" || next.session.ArchivedAt != nil {
				t.Fatalf("new runtime did not resume the saved conversation: %+v", next.session)
			}
			// An old process's final event cannot stop the replacement's turn.
			applyEvents(t, r, id, rt, AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
			sess, err = r.store.Session(r.ctx, id)
			if err != nil || sess.ActiveTurnID == nil || sess.Status != StatusStarting {
				t.Fatalf("old event changed the reopened session: %+v, %v", sess, err)
			}
		})
	}
}

func TestReopeningACompletedSessionWaitsForProcessExit(t *testing.T) {
	r := newRig(t, false)
	id := finished(r, "first")
	old := r.fake.last()
	exit := r.fake.gate("exit")
	t.Cleanup(func() {
		select {
		case <-exit:
		default:
			close(exit)
		}
	})
	r.must(r.cmd(id, "session.archive", nil))
	r.untilCalls(2)
	r.must(r.cmd(id, "session.archive", map[string]any{"archived": false}))
	// Close has returned but the process has not exited. No second writer may open.
	ctx, cancel := context.WithTimeout(r.ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := r.svc.liveRuntime(ctx, id); err != context.DeadlineExceeded || r.fake.last() != old {
		t.Fatalf("reopened before the process exited: %v", err)
	}
	close(exit)
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "next"}))
	if got := r.startedWith(id, old, 1); strings.Join(got, ",") != "start:next" || !r.fake.last().session.RequireResume {
		t.Fatalf("follow-up did not resume after exit: %v", got)
	}
}

func TestFailedCompletionKeepsTheProcessAndQueuedWork(t *testing.T) {
	r := newRig(t, false)
	id, rt := queueBehind(r)
	if _, err := r.store.db.Exec(`CREATE TRIGGER no_archive BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cmd(id, "session.archive", nil); err == nil {
		t.Fatal("completion should have failed")
	}
	if _, err := r.store.db.Exec(`DROP TRIGGER no_archive`); err != nil {
		t.Fatal(err)
	}
	sess, err := r.store.Session(r.ctx, id)
	if err != nil || sess.ArchivedAt != nil || sess.Status != StatusRunning || count(rt, "close") != 0 {
		t.Fatalf("failed completion changed the session: %+v, %v, %v", sess, rt.Calls(), err)
	}
	applyEvents(t, r, id, rt, AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
	if got := r.untilCalls(2).Calls()[1]; got != "start:second" {
		t.Fatalf("queued work did not survive failed completion: %s", got)
	}
}

// A process stuck accepting an instruction must still close promptly. Neither a late failure
// nor another instruction queued behind it may restart old work, even after an immediate reopen.
func TestCompletionCancelsBlockedAndQueuedInstructions(t *testing.T) {
	r := newRig(t, true)
	id := r.start("first")
	rt := r.untilCalls(1)
	applyEvents(t, r, id, rt, AdapterEvent{Kind: EventTurnStarted})
	gate := r.fake.gate("steer")
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	r.fake.failSteers(&TurnEndedError{Reason: "turn ended"})
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "blocked", "messageId": "blocked-message"}))
	r.untilCalls(2)
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "pending"}))
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeAsk}))
	effects, err := r.store.PendingEffects(r.ctx)
	if err != nil || len(effects) < 3 {
		t.Fatalf("pending instructions: %v, %v", effects, err)
	}
	r.must(r.cmd(id, "session.archive", nil))
	r.untilCalls(3)
	if count(rt, "close") != 1 {
		t.Fatalf("shutdown waited behind a blocked instruction: %v", rt.Calls())
	}
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "fresh"}))
	close(gate)
	r.startedWith(id, rt, 1)
	if got := strings.Join(rt.Calls(), ","); got != "start:first,steer:blocked,close" {
		t.Fatalf("old runtime received cancelled instructions: %s", got)
	}
	turns, err := r.store.Turns(r.ctx, id)
	if err != nil || len(turns) != 2 {
		t.Fatalf("late steer started another turn: %+v, %v", turns, err)
	}
	for _, effect := range effects {
		var status string
		if err := r.store.db.QueryRow(`SELECT status FROM outbox WHERE id = ?`, effect.ID).Scan(&status); err != nil || status != EffectCancelled {
			t.Fatalf("cancelled instruction %s became %s: %v", effect.Kind, status, err)
		}
	}
}

// Completion can beat the first instruction to the queue. Reopening immediately must not let
// that old prompt use the new process.
func TestCompletionBeforeTheProcessStarts(t *testing.T) {
	r := newRig(t, false)
	id := "not-started"
	gate := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	r.svc.session(id).effects.push(func() { <-gate })
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work", "prompt": "cancelled"}))
	r.must(r.cmd(id, "session.archive", nil))
	if r.fake.last() != nil {
		t.Fatal("completed session started its process")
	}
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "fresh"}))
	close(gate)
	rt := r.untilCalls(1)
	if got := strings.Join(rt.Calls(), ","); got != "start:fresh" {
		t.Fatalf("cancelled prompt was delivered: %s", got)
	}
}

func TestRecoveryNeverStartsACompletedSessionsQueuedWork(t *testing.T) {
	r := newRig(t, false)
	now := time.Now().UTC()
	r.seed([]any{
		&Session{ID: "old-complete", Harness: "fake", Cwd: "/work", Status: StatusStarting, ActiveTurnID: ptr("starting"), ArchivedAt: &now},
		&Turn{ID: "starting", SessionID: "old-complete", Status: TurnStarting, Ordinal: 1},
		&Turn{ID: "queued", SessionID: "old-complete", Status: TurnQueued, Ordinal: 2},
		&Item{ID: "prompt", SessionID: "old-complete", TurnID: "starting", Type: "user_message", Status: ItemCompleted, Body: body(map[string]string{"text": "never sent"})},
		&Item{ID: "queued-prompt", SessionID: "old-complete", TurnID: "queued", Type: "user_message", Status: ItemCompleted, Body: body(map[string]string{"text": "queued"})},
	}, Effect{ID: "unsent", SessionID: "old-complete", Kind: "turn.start", ProcessBound: true, Payload: body(map[string]string{"turnId": "starting"})})
	r.restart()
	sess, err := r.store.Session(r.ctx, "old-complete")
	if err != nil || sess.ArchivedAt == nil || sess.ActiveTurnID != nil || sess.Status != StatusIdle || r.fake.last() != nil {
		t.Fatalf("recovery resumed completed work: %+v, %v", sess, err)
	}
	turns, err := r.store.Turns(r.ctx, "old-complete")
	if err != nil || len(turns) != 2 {
		t.Fatalf("turns: %+v, %v", turns, err)
	}
	for _, turn := range turns {
		if turn.Status != TurnInterrupted || turn.EndedAt == nil {
			t.Fatalf("recovered turn: %+v", turn)
		}
	}
	if effects, err := r.store.PendingEffects(r.ctx); err != nil || len(effects) != 0 {
		t.Fatalf("recovered effects: %+v, %v", effects, err)
	}
}
