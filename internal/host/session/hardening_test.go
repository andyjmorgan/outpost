package session

import (
	"testing"
	"time"
)

// within fails the test when f does not return in time: a call that blocks is a bug here.
func within(t *testing.T, what string, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %s", what, d)
	}
}

// A harness slow to take one instruction never wedges its session: commands keep being accepted
// while their effects wait their turn.
func TestEffectsNeverBlockACommand(t *testing.T) {
	r := newRig(t, true)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	gate := r.fake.gate("steer")
	defer close(gate)
	within(t, "600 steers while the harness is busy", 10*time.Second, func() {
		for range 600 {
			r.must(r.cmd(id, "turn.send", map[string]any{"text": "more"}))
		}
		r.must(r.cmd(id, "session.rename", map[string]any{"title": "still answering"}))
	})
}

// A retry that arrives while the first attempt is still being decided gets the first's result,
// not a refusal over what the first attempt did.
func TestConcurrentRetriesGetTheFirstResult(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	twice := func(cmd Command) {
		t.Helper()
		type result struct {
			seq int64
			err error
		}
		out := make(chan result, 2)
		for range 2 {
			go func() {
				seq, err := r.svc.Execute(r.ctx, cmd)
				out <- result{seq, err}
			}()
		}
		a, b := <-out, <-out
		if a.err != nil || b.err != nil || a.seq != b.seq {
			t.Fatalf("%s sent twice at once: %d %v, %d %v", cmd.Op, a.seq, a.err, b.seq, b.err)
		}
	}
	for n := range 20 {
		send := body(map[string]any{"text": "again", "messageId": "msg-" + string(rune('a'+n))})
		twice(Command{ID: "send-" + string(rune('a'+n)), SessionID: id, Op: "turn.send", Args: send})
		start := body(map[string]any{"sessionId": "ses-fixed-" + string(rune('a'+n)), "harness": "fake", "cwd": "/work"})
		twice(Command{ID: "start-" + string(rune('a'+n)), Op: "session.start", Args: start})
	}
}

// A delete that cannot be written leaves the session as it was, process and all.
func TestAFailedDeleteKeepsTheProcess(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	if _, err := r.store.db.Exec(`CREATE TRIGGER no_delete BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cmd(id, "session.delete", nil); err == nil {
		t.Fatal("the delete was written")
	}
	// What the process says is still recorded, and it was not closed.
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	for _, c := range rt.Calls() {
		if c == "close" {
			t.Fatal("the process of a session that was not deleted was closed")
		}
	}
	if _, err := r.store.db.Exec(`DROP TRIGGER no_delete`); err != nil {
		t.Fatal(err)
	}
	r.must(r.cmd(id, "session.delete", nil))
	r.untilCalls(2)
	if got := rt.Calls()[1]; got != "close" {
		t.Fatalf("after the delete the process got %q", got)
	}
}
