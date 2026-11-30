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
