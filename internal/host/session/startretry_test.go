//go:build unix

package session

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A CLI that does not start in time fails its turn as a start failure, not a lost connection;
// with the account's start_retry switch on, it is started once more first.
func TestAStartTimeoutFailsTheTurnOrIsRetriedOnce(t *testing.T) {
	timeout := func() error {
		return &StartTimeout{Harness: "Claude Code", Wait: time.Minute, Output: "Signing in…"}
	}
	failed := func(r *rig, id string) *Turn {
		r.t.Helper()
		r.until(id, "the turn to fail", func(s *Session) bool { return s.ActiveTurnID == nil && s.LastError != nil })
		turns, err := r.store.Turns(r.ctx, id)
		if err != nil || len(turns) != 1 || turns[0].Status != TurnFailed || turns[0].Failure == nil {
			r.t.Fatalf("turns = %+v, %v", turns, err)
		}
		return turns[0]
	}

	t.Run("switch off", func(t *testing.T) {
		r := newRig(t, false)
		r.fake.openErrs = []error{timeout()}
		f := failed(r, r.start("hello")).Failure
		if f.Class != FailureStart || !strings.HasPrefix(f.Message, "Claude Code did not start within 60 seconds.") || !strings.HasSuffix(f.Message, "It last printed:\nSigning in…") {
			t.Fatalf("failure = %+v", f)
		}
		if r.fake.openCount() != 1 {
			t.Fatalf("opened %d times", r.fake.openCount())
		}
	})

	t.Run("switch on, the second start works", func(t *testing.T) {
		r := newRig(t, false)
		r.svc.RetryStart = func() bool { return true }
		r.fake.openErrs = []error{timeout()}
		id := r.start("hello")
		if got := r.untilCalls(1).Calls(); got[0] != "start:hello" {
			t.Fatalf("calls = %v", got)
		}
		if s, _ := r.store.Session(r.ctx, id); s.LastError != nil || r.fake.openCount() != 2 {
			t.Fatalf("opens = %d, last error = %+v", r.fake.openCount(), s.LastError)
		}
	})

	t.Run("switch on, both starts time out", func(t *testing.T) {
		r := newRig(t, false)
		r.svc.RetryStart = func() bool { return true }
		r.fake.openErrs = []error{timeout(), timeout(), timeout()}
		f := failed(r, r.start("hello")).Failure
		if f.Class != FailureStart || !strings.Contains(f.Message, "60 seconds, 2 times.") || r.fake.openCount() != 2 {
			t.Fatalf("opens = %d, failure = %+v", r.fake.openCount(), f)
		}
	})

	t.Run("switch on, another error is not retried", func(t *testing.T) {
		r := newRig(t, false)
		r.svc.RetryStart = func() bool { return true }
		r.fake.openErrs = []error{errors.New("could not start Claude Code: no such file")}
		f := failed(r, r.start("hello")).Failure
		if f.Class != "transport" || r.fake.openCount() != 1 {
			t.Fatalf("opens = %d, failure = %+v", r.fake.openCount(), f)
		}
	})
}

func (f *fake) openCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens
}
