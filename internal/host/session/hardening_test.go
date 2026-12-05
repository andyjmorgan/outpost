//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"encoding/json"
	"fmt"
	"strings"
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

// finished starts a session and plays one whole turn, so it can be forked.
func finished(r *rig, prompt string) string {
	r.t.Helper()
	id := r.start(prompt)
	rt := r.runtimeOf(r.fake, id)
	for len(rt.Calls()) == 0 {
		time.Sleep(time.Millisecond)
	}
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-" + id)}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "the turn to end", func(s *Session) bool { return s.Status == StatusIdle && s.NativeID != nil })
	return id
}

// Two forks that name each other's session are both refused; neither waits on the other.
func TestForksThatCrossNeverDeadlock(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest
	a, b := finished(r, "one"), finished(r, "two")
	within(t, "crossing forks", 10*time.Second, func() {
		fork := func(from, to string, errs chan<- error) {
			_, err := r.svc.Execute(r.ctx, Command{ID: newID("cmd"), SessionID: from, Op: "session.fork", Args: body(map[string]any{"sessionId": to})})
			errs <- err
		}
		for range 50 {
			errs := make(chan error, 2)
			go fork(a, b, errs)
			go fork(b, a, errs)
			for range 2 {
				if err := <-errs; code(err) != "conflict" {
					t.Errorf("a fork onto a session that exists: %v", err)
				}
			}
		}
	})
}

// A session started under an id while a fork to that id is being decided keeps its own
// conversation; the fork is refused.
func TestAForkNeverOverwritesASessionStartedMeanwhile(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest
	src := finished(r, "the source")
	sess, _ := r.store.Session(r.ctx, src)
	var w Write
	l := r.svc.session(src)
	l.mu.Lock()
	_, err := r.svc.planFork(r.ctx, sess, &w, body(map[string]any{"sessionId": "ses-contested"}))
	l.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": "ses-contested", "harness": "fake", "cwd": "/other", "prompt": "mine"}))
	if _, err := r.svc.commit(r.ctx, w); code(err) != "conflict" {
		t.Fatalf("the fork was written over a session that exists: %v", err)
	}
	got, _ := r.store.Session(r.ctx, "ses-contested")
	turns, _ := r.store.Turns(r.ctx, "ses-contested")
	items, _ := r.store.Items(r.ctx, "ses-contested", 0, 50)
	if got.Cwd != "/other" || got.ForkedFrom != nil || len(turns) != 1 || len(items) != 1 {
		t.Fatalf("the started session after a fork to its id: %+v, %d turns, %s", got, len(turns), shapes(items))
	}
}

// Changing the effort of a harness that takes it only at start waits for the next turn. Looking
// at the session's details in the meantime never restarts its process.
func TestAnEffortChangeNeverEndsATurn(t *testing.T) {
	r := newRig(t, false)
	r.fake.effortAtStart = true
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "session.configure", map[string]any{"effort": "high"}))
	rt = r.untilCalls(2)
	if _, err := r.svc.Inspect(r.ctx, id); err != nil {
		t.Fatal(err)
	}
	if r.fake.last() != rt {
		t.Fatal("looking at a running session's details replaced its process")
	}
	for _, c := range rt.Calls() {
		if c == "close" {
			t.Fatal("looking at a running session's details closed its process")
		}
	}
	// The next turn starts on a process with the new effort.
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "second"}))
	deadline := time.After(10 * time.Second)
	for r.fake.last() == rt || len(r.fake.last().Calls()) == 0 {
		select {
		case <-deadline:
			t.Fatal("the next turn was not started on a new process")
		case <-time.After(2 * time.Millisecond):
		}
	}
	next := r.fake.last()
	if next.session.Effort == nil || *next.session.Effort != "high" || next.Calls()[0] != "start:second" {
		t.Fatalf("the next turn went to %+v with %v", next.session, next.Calls())
	}
}

// bgAgent plays a turn that leaves a sub-agent working in the background, and returns the
// session's runtime.
func bgAgent(r *rig) (string, *fakeRuntime) {
	r.t.Helper()
	id := r.start("survey in the background")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-" + id)}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "bg", Type: "subagent", Status: ItemRunning, Body: body(map[string]any{"title": "Survey", "background": true})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	return id, rt
}

func (r *rig) bgItem(id string) *Item {
	r.t.Helper()
	item, err := r.store.ItemByNative(r.ctx, id, "bg")
	if err != nil || item == nil {
		r.t.Fatalf("the sub-agent's card: %v", err)
	}
	return item
}

// When the process goes, a sub-agent it kept in the background is no longer running, whether or
// not a turn was in progress, and a restart of the agent settles one the same way.
func TestABackgroundSubAgentEndsWithItsProcess(t *testing.T) {
	r := newRig(t, false)
	id, rt := bgAgent(r)
	close(rt.events)
	r.until(id, "the exit", func(*Session) bool { return r.bgItem(id).Status != ItemRunning })
	if got := r.bgItem(id).Status; got != ItemInterrupted {
		t.Fatalf("with no turn running the card ended %s", got)
	}

	id, rt = bgAgent(r)
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "next"}))
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	close(rt.events)
	r.until(id, "the exit", func(s *Session) bool { return s.Status == StatusIdle })
	if got := r.bgItem(id).Status; got != ItemInterrupted {
		t.Fatalf("with another turn running the card ended %s", got)
	}

	id, _ = bgAgent(r)
	svc := New(r.store, &fake{})
	if err := svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.bgItem(id).Status; got != ItemInterrupted {
		t.Fatalf("after a restart the card is %s", got)
	}
}

// queueBehind starts a turn, queues a second message behind it, and returns the runtime.
func queueBehind(r *rig) (string, *fakeRuntime) {
	r.t.Helper()
	id := r.start("first")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "second"}))
	return id, rt
}

// startedWith waits for a runtime of the session other than not to be handed a prompt.
func (r *rig) startedWith(id string, not *fakeRuntime, calls int) []string {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		r.fake.mu.Lock()
		var rt *fakeRuntime
		for _, x := range r.fake.rts {
			if x.session.ID == id && x != not {
				rt = x
			}
		}
		r.fake.mu.Unlock()
		if rt != nil && len(rt.Calls()) >= calls {
			return rt.Calls()
		}
		select {
		case <-deadline:
			r.t.Fatalf("no prompt reached a process of %s", id)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// seed writes a session as a crash left it.
func (r *rig) seed(changes []any, effects ...Effect) {
	r.t.Helper()
	if _, err := r.store.Commit(r.ctx, Write{Changes: changes, Effects: effects}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) restart() {
	r.t.Helper()
	f := &fake{}
	svc := New(r.store, f)
	if err := svc.Recover(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	r.svc, r.fake = svc, f
}

// A message waiting behind a turn goes next however that turn ends, with its own text however
// much was said in between, and nothing is ever handed to a harness empty.
func TestAQueuedMessageIsNeverStrandedOrSentEmpty(t *testing.T) {
	r := newRig(t, false)

	// The turn ahead fails.
	id, rt := queueBehind(r)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnFailed, Failure: &Failure{Class: "provider", Message: "overloaded"}}
	r.until(id, "the queued turn", func(s *Session) bool { return s.Status == StatusStarting })
	if got := r.untilCalls(2).Calls()[1]; got != "start:second" {
		t.Fatalf("after a failed turn the queued message went as %q", got)
	}

	// The process ahead exits.
	id, rt = queueBehind(r)
	close(rt.events)
	if got := r.startedWith(id, rt, 1)[0]; got != "start:second" {
		t.Fatalf("after an exit the queued message went as %q", got)
	}

	// The turn ahead says a great deal.
	id, rt = queueBehind(r)
	for i := range 600 {
		rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "x" + string(rune(0x100+i)), Type: "command", Status: ItemCompleted, Body: body(map[string]string{"output": "ok"})}}
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "the queued turn", func(s *Session) bool { return s.Status == StatusStarting })
	if got := r.untilCalls(2).Calls()[1]; got != "start:second" {
		t.Fatalf("after a long turn the queued message went as %q", got)
	}

	// A restart left messages queued with nothing running, the first with its text lost: it is
	// failed, the next is sent, and a new message goes behind it.
	now := time.Now().UTC()
	sess := &Session{ID: "ses_left", Harness: "fake", Cwd: "/work", Mode: ModeFullAccess, Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now}
	lost := &Turn{ID: "trn_lost", SessionID: sess.ID, Ordinal: 1, Status: TurnQueued, Trigger: "user", StartedAt: now}
	kept := &Turn{ID: "trn_kept", SessionID: sess.ID, Ordinal: 2, Status: TurnQueued, Trigger: "user", StartedAt: now}
	msg := &Item{ID: "msg_kept", SessionID: sess.ID, TurnID: kept.ID, Ordinal: 1, Type: "user_message", Status: ItemCompleted, StartedAt: now, EndedAt: &now,
		Body: body(map[string]any{"text": "kept", "images": []string{}, "intent": "queued"})}
	r.seed([]any{sess, lost, kept, msg})
	r.must(r.cmd(sess.ID, "turn.send", map[string]any{"text": "newer"}))
	if got := r.startedWith(sess.ID, nil, 1); len(got) != 1 || got[0] != "start:kept" {
		t.Fatalf("with messages left queued the harness got %v", got)
	}
	turns, _ := r.store.Turns(r.ctx, sess.ID)
	if len(turns) != 3 || turns[0].Status != TurnFailed || turns[1].Status != TurnStarting || turns[2].Status != TurnQueued {
		t.Fatalf("turns: %s %s %s", turns[0].Status, turns[1].Status, turns[2].Status)
	}

	// And a restart picks such a queue up by itself.
	r = newRig(t, false)
	r.seed([]any{sess, kept, msg})
	r.restart()
	if got := r.startedWith(sess.ID, nil, 1); got[0] != "start:kept" {
		t.Fatalf("after a restart the queued message went as %q", got[0])
	}

	// A continuation that never left is sent with its prompt, not empty.
	r = newRig(t, false)
	cont := &Turn{ID: "trn_cont", SessionID: sess.ID, Ordinal: 2, Status: TurnStarting, Trigger: "continuation", StartedAt: now}
	s2 := *sess
	s2.Status, s2.ActiveTurnID = StatusStarting, &cont.ID
	r.seed([]any{&s2, cont}, Effect{ID: "eff_cont", SessionID: sess.ID, Kind: "turn.start", ProcessBound: true, Payload: body(map[string]string{"turnId": cont.ID})})
	r.restart()
	if got := r.startedWith(sess.ID, nil, 1); got[0] != "start:"+ContinuationPrompt {
		t.Fatalf("a continuation put back after a restart went as %q", got[0])
	}
}

// notices returns the text of the session's notices.
func (r *rig) notices(id string) []string {
	r.t.Helper()
	items, _ := r.store.Items(r.ctx, id, 0, 200)
	var out []string
	for _, it := range items {
		if it.Type == "notice" {
			var b struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(it.Body, &b)
			out = append(out, b.Text)
		}
	}
	return out
}

// quiet checks that nothing was handed to a harness after a restart.
func (r *rig) quiet() {
	r.t.Helper()
	time.Sleep(50 * time.Millisecond) // give a wrong hand-over time to show up
	r.fake.mu.Lock()
	defer r.fake.mu.Unlock()
	for _, rt := range r.fake.rts {
		if calls := rt.Calls(); len(calls) > 0 {
			r.t.Fatalf("after a restart the harness was sent %v", calls)
		}
	}
}

// A prompt that may already have reached the harness is never sent again after a restart: the
// turn ends with a notice the user can act on.
func TestAPromptThatMayHaveLeftIsNotSentTwice(t *testing.T) {
	r := newRig(t, false)
	gate := r.fake.gate("start")
	defer close(gate)
	id := r.start("migrate the database")
	r.untilCalls(1) // the harness has it; the host dies before it says so
	r.restart()
	r.quiet()
	s, _ := r.store.Session(r.ctx, id)
	turns, _ := r.store.Turns(r.ctx, id)
	if s.Status != StatusIdle || len(turns) != 1 || turns[0].Status != TurnInterrupted {
		t.Fatalf("after a restart: %s with turn %s", s.Status, turns[0].Status)
	}
	if n := r.notices(id); len(n) != 1 || n[0] != noticeMaybeSent {
		t.Fatalf("notices: %q", n)
	}
}

// Recovery cancels the first attempt in the same write that hands the prompt over again, so a
// failure between the two never strands a prompt that never left.
func TestRecoveryNeverStrandsAnUnsentPrompt(t *testing.T) {
	r := newRig(t, false)
	now := time.Now().UTC()
	sess := &Session{ID: "ses_unsent", Harness: "fake", Cwd: "/work", Mode: ModeFullAccess, Status: StatusStarting, ActiveTurnID: ptr("trn_unsent"),
		BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now}
	turn := &Turn{ID: "trn_unsent", SessionID: sess.ID, Ordinal: 1, Status: TurnStarting, Trigger: "user", StartedAt: now}
	msg := &Item{ID: "msg_unsent", SessionID: sess.ID, TurnID: turn.ID, Ordinal: 1, Type: "user_message", Status: ItemCompleted, StartedAt: now, EndedAt: &now,
		Body: body(map[string]any{"text": "ship it", "images": []string{}, "intent": "start"})}
	r.seed([]any{sess, turn, msg}, Effect{ID: "eff_unsent", SessionID: sess.ID, Kind: "turn.start", ProcessBound: true, Payload: body(map[string]string{"turnId": turn.ID})})
	if _, err := r.store.db.Exec(`CREATE TRIGGER full BEFORE INSERT ON events BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := New(r.store, &fake{}).Recover(r.ctx); err == nil {
		t.Fatal("recovery wrote nothing and said it was fine")
	}
	if effects, _ := r.store.PendingEffects(r.ctx); len(effects) != 1 || effects[0].Status != EffectPending {
		t.Fatalf("after a failed recovery the hand-over is %+v", effects)
	}
	if _, err := r.store.db.Exec(`DROP TRIGGER full`); err != nil {
		t.Fatal(err)
	}
	r.restart()
	if got := r.startedWith(sess.ID, nil, 1); len(got) != 1 || got[0] != "start:ship it" {
		t.Fatalf("the prompt was sent as %v", got)
	}
}

// An answer recorded but perhaps never delivered is not treated as given: the turn ends with a
// notice and is not continued as if the agent had it.
func TestAnAnswerLostInARestartIsNotTakenAsGiven(t *testing.T) {
	r := newRig(t, false)
	id := r.start("deploy")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-1")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-req", Kind: "command", Title: "Run deploy",
		Options: []Option{{Decision: "accept", Label: "Allow"}}}}
	s := r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
	gate := r.fake.gate("answer")
	defer close(gate)
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"}))
	r.untilCalls(2) // on its way; the host dies before it is confirmed
	reqID := s.PendingRequest.ID
	r.restart()
	r.quiet()
	s, _ = r.store.Session(r.ctx, id)
	turns, _ := r.store.Turns(r.ctx, id)
	req, _ := r.store.Request(r.ctx, reqID)
	if s.Status != StatusIdle || len(turns) != 1 || turns[0].Status != TurnInterrupted || req.Status != RequestExpired {
		t.Fatalf("after a restart: %s, %d turns, the turn %s, the request %s", s.Status, len(turns), turns[0].Status, req.Status)
	}
	if n := r.notices(id); len(n) != 1 || n[0] != noticeAnswerLost {
		t.Fatalf("notices: %q", n)
	}
}

// openRequests plays a turn that asks n approvals, each with a detail of size bytes, and ends.
func openRequests(r *rig, n, size int) (string, *fakeRuntime) {
	r.t.Helper()
	id := r.start("ask a lot")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-" + id)}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	detail := body(map[string]string{"input": strings.Repeat("d", size)})
	for i := range n {
		rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: fmt.Sprint("req-", i), Kind: "tool", Title: "Write", Detail: detail}}
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	return id, rt
}

// A request's detail counts against every byte budget a request travels under.
func TestRequestsCountAgainstTheByteBudgets(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest

	// A detail too large for any message is not stored whole.
	id, _ := openRequests(r, 1, 2<<20)
	reqs, _ := r.store.Requests(r.ctx, id, false)
	if len(reqs) != 1 || len(reqs[0].Detail) > 1024 {
		t.Fatalf("an oversized request detail was stored whole: %d bytes", len(reqs[0].Detail))
	}

	// A snapshot stays within its estimate.
	id, _ = openRequests(r, 10, 200<<10)
	sub, snap, _, err := r.svc.Subscribe(r.ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	sub.Close()
	raw, _ := json.Marshal(snap)
	if len(raw) > windowBytes+MaxItemBody+(64<<10) || !snap.HasMore {
		t.Fatalf("a snapshot of %d items and %d requests is %d bytes, more=%v", len(snap.Items), len(snap.Requests), len(raw), snap.HasMore)
	}

	// A fork's copy stays within its cap.
	id, _ = openRequests(r, 70, 250<<10)
	r.must(r.cmd(id, "session.fork", map[string]any{"sessionId": "ses-fork"}))
	copied, _ := r.store.Requests(r.ctx, "ses-fork", false)
	total := 0
	for _, q := range copied {
		total += len(q.Detail)
	}
	if total > forkMaxBytes || len(copied) == 0 {
		t.Fatalf("a fork copied %d requests, %d bytes of detail", len(copied), total)
	}
}

// A subscriber that does not read is cut off by bytes as well as by count.
func TestASubscriberIsCutOffByBytes(t *testing.T) {
	h := newHub()
	sub := h.Subscribe(nil)
	big := body(map[string]string{"detail": strings.Repeat("x", 250<<10)})
	for i := range 40 {
		h.Publish([]Event{{Seq: int64(i + 1), Type: EventRequestUpdated, SessionID: "s", Entity: big}})
	}
	if !sub.Lost() {
		t.Fatal("a subscriber with 10 MiB unsent was not cut off")
	}
	// One that keeps up is never cut off, however much passes through it.
	sub = h.Subscribe(nil)
	for i := range 100 {
		h.Publish([]Event{{Seq: int64(i + 1), Type: EventRequestUpdated, SessionID: "s", Entity: big}})
		<-sub.C
	}
	if sub.Lost() {
		t.Fatal("a subscriber that read every event was cut off")
	}
}

// plan returns SQLite's plan for a query, one step a line.
func plan(t *testing.T, st *Store, query string, args ...any) string {
	t.Helper()
	rows, err := st.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	return strings.Join(out, "\n")
}

// The queries run at every turn end and at every restart read only what they need.
func TestRoutineQueriesUseAnIndex(t *testing.T) {
	r := newRig(t, false)
	for query, want := range map[string]string{
		`SELECT payload FROM items WHERE session_id = ? AND status IN ('running','waiting') ORDER BY ordinal`:                       "USING INDEX items_open",
		`SELECT COUNT(*) FROM outbox WHERE session_id = ? AND kind = ? AND created_at >= ?`:                                         "USING COVERING INDEX outbox_session_kind",
		`SELECT payload FROM items WHERE turn_id = ? AND json_extract(payload, '$.type') = 'user_message' ORDER BY ordinal LIMIT 1`: "USING INDEX items_turn",
	} {
		args := make([]any, strings.Count(query, "?"))
		for i := range args {
			args[i] = "x"
		}
		if got := plan(t, r.store, query, args...); !strings.Contains(got, want) || strings.Contains(got, "SCAN") {
			t.Errorf("%s\nis planned as\n%s", query, got)
		}
	}
}

// The store keeps only what can still be used: the events a subscriber could be caught up
// with, recent receipts, and unfinished or recent outbox rows. A restart starts the pruning.
func TestTheStoreIsPruned(t *testing.T) {
	r := newRig(t, false)
	id := r.start("go")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	for i := range 300 {
		rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a", Type: "assistant_message", Status: ItemRunning, Body: body(map[string]int{"n": i})}}
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	old := ts(time.Now().Add(-30 * 24 * time.Hour))
	for _, q := range []string{
		`INSERT INTO receipts (command_id, session_id, op, result_seq, accepted_at) VALUES ('old-cmd', 's', 'turn.send', 1, '` + old + `')`,
		`INSERT INTO outbox (id, session_id, kind, process_bound, status, payload, created_at) VALUES ('old-done', 's', 'turn.steer', 1, 'done', '{}', '` + old + `')`,
		`INSERT INTO outbox (id, session_id, kind, process_bound, status, payload, created_at) VALUES ('old-pending', '` + id + `', 'git.capture', 0, 'pending', '{}', '` + old + `')`,
	} {
		if _, err := r.store.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r.restart()
	deadline := time.After(10 * time.Second)
	for {
		if receipt, _ := r.store.GetReceipt(r.ctx, "old-cmd"); receipt == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("an old receipt was never pruned")
		case <-time.After(5 * time.Millisecond):
		}
	}
	r.svc.lane.Lock() // the pruning pass is over once it lets go of the lane
	r.svc.lane.Unlock()
	var events, outbox int
	var head int64
	r.store.db.QueryRow(`SELECT COUNT(*) FROM events WHERE session_id = ?`, id).Scan(&events)
	r.store.db.QueryRow(`SELECT COUNT(*) FROM outbox WHERE id IN ('old-done','old-pending')`).Scan(&outbox)
	if events != replayMaxEvents+1 || outbox != 1 {
		t.Fatalf("after pruning: %d events of the session, %d of the two old outbox rows", events, outbox)
	}
	var newest int64
	r.store.db.QueryRow(`SELECT MAX(seq) FROM events`).Scan(&newest)
	if head, _ = r.store.Head(r.ctx); head != newest {
		t.Fatalf("after pruning the head is %d and the newest event %d", head, newest)
	}
	// A cursor from before what was dropped gets a snapshot; a recent one is caught up.
	if sub, snap, _, err := r.svc.Subscribe(r.ctx, id, 2); err != nil || snap == nil {
		t.Fatalf("an old cursor: %v %v", snap, err)
	} else {
		sub.Close()
	}
	if sub, snap, replay, err := r.svc.Subscribe(r.ctx, id, head-5); err != nil || snap != nil || len(replay) != 5 {
		t.Fatalf("a recent cursor: %v %d %v", snap, len(replay), err)
	} else {
		sub.Close()
	}
}

// Any item whose work goes on in the background outlives the turn that started it, whatever
// kind of step it is, and still ends when its process does.
func TestBackgroundWorkOfAnyKindOutlivesItsTurn(t *testing.T) {
	r := newRig(t, false)
	id := r.start("watch the build")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	for _, k := range []string{"command", "monitor"} {
		rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: k, Type: k, Status: ItemRunning, Body: body(map[string]any{"command": "make watch", "background": true})}}
	}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "fg", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls", "background": false})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	open, _ := r.store.OpenItems(r.ctx, id)
	if len(open) != 2 || open[0].Type == open[1].Type {
		t.Fatalf("open after the turn: %+v", open)
	}
	if fg, _ := r.store.ItemByNative(r.ctx, id, "fg"); fg.Status != ItemCompleted {
		t.Fatalf("a step that was not in the background ended %s", fg.Status)
	}
	close(rt.events)
	r.until(id, "the exit", func(*Session) bool {
		open, _ := r.store.OpenItems(r.ctx, id)
		return len(open) == 0
	})
	for _, k := range []string{"command", "monitor"} {
		if item, _ := r.store.ItemByNative(r.ctx, id, k); item.Status != ItemInterrupted {
			t.Fatalf("the background %s ended %s with its process", k, item.Status)
		}
	}
}

// turnOver is how a harness says a steer found its turn already ended (the Codex adapter's
// error has this method).
type turnOver struct{}

func (turnOver) Error() string   { return "the turn had already ended" }
func (turnOver) TurnEnded() bool { return true }

func (f *fake) failSteers(err error) {
	f.mu.Lock()
	f.steerErr = err
	f.mu.Unlock()
}

// count is how many times the harness was handed call.
func count(rt *fakeRuntime, call string) int {
	n := 0
	for _, c := range rt.Calls() {
		if c == call {
			n++
		}
	}
	return n
}

// A message steered into a turn that had already ended becomes a turn of its own and is sent
// once, whether the turn's end is recorded before or after the harness turns the steer away.
func TestASteerThatMissedItsTurnIsSentOnce(t *testing.T) {
	r := newRig(t, true)
	r.fake.failSteers(fmt.Errorf("steer: %w", turnOver{}))
	id := r.start("first")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	first := *r.until(id, "running", func(s *Session) bool { return s.ActiveTurnID != nil }).ActiveTurnID

	// The steer is turned away while the turn is still recorded as running: the message waits
	// for it to end.
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "late", "messageId": "msg-late"}))
	moved := func(msg string) *Item {
		t.Helper()
		var item *Item
		r.until(id, msg+" to move", func(*Session) bool {
			item, _ = r.store.Item(r.ctx, msg)
			return item != nil && item.TurnID != first
		})
		return item
	}
	item := moved("msg-late")
	if turn, _ := r.store.Turn(r.ctx, item.TurnID); turn.Status != TurnQueued || !strings.Contains(string(item.Body), `"intent":"queued"`) {
		t.Fatalf("the message went to %+v as %s", turn, item.Body)
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "the message's turn", func(s *Session) bool { return s.ActiveTurnID != nil && *s.ActiveTurnID == item.TurnID })
	r.untilCalls(3)
	if n := count(rt, "start:late"); n != 1 {
		t.Fatalf("the message was started %d times: %v", n, rt.Calls())
	}
	if msg, _ := r.store.TurnMessage(r.ctx, item.TurnID); msg == nil || msg.ID != "msg-late" {
		t.Fatalf("the new turn's message is %+v", msg)
	}

	// The turn's end is recorded first, then the steer comes back: the message starts at once.
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	second := item.TurnID
	gate := r.fake.gate("steer")
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "later", "messageId": "msg-later"}))
	r.untilCalls(4) // the steer is in the harness's hands
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	first = second
	close(gate)
	item = moved("msg-later")
	r.until(id, "the message's turn", func(s *Session) bool { return s.ActiveTurnID != nil && *s.ActiveTurnID == item.TurnID })
	r.untilCalls(5)
	if n := count(rt, "start:later"); n != 1 {
		t.Fatalf("the message was started %d times: %v", n, rt.Calls())
	}
}

// Any other steer failure is shown on the message, not only written to the log.
func TestASteerThatFailedSaysSo(t *testing.T) {
	r := newRig(t, true)
	r.fake.failSteers(fmt.Errorf("the pipe broke"))
	id := r.start("first")
	rt := r.runtimeOf(r.fake, id)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "more", "messageId": "msg-more"}))
	var item *Item
	r.until(id, "the message to fail", func(*Session) bool {
		item, _ = r.store.Item(r.ctx, "msg-more")
		return item != nil && item.Status == ItemFailed
	})
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	last := items[len(items)-1]
	if last.Type != "notice" || last.TurnID != item.TurnID || !strings.Contains(string(last.Body), "the pipe broke") {
		t.Fatalf("no notice says why: %+v %s", last, last.Body)
	}
	if count(rt, "start:more") != 0 {
		t.Fatal("a message that failed to steer was sent as a turn")
	}
}

// A background sub-agent's own steps, reported after its turn ended, go in with it. They do not
// open a turn that shows the session as working.
func TestABackgroundSubAgentsLateStepsStayWithIt(t *testing.T) {
	r := newRig(t, false)
	id, rt := bgAgent(r)
	parent := r.bgItem(id)
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "child", ParentKey: "bg", Type: "command", Status: ItemCompleted, Body: body(map[string]any{"command": "ls"})}}
	var child *Item
	r.until(id, "the step", func(*Session) bool {
		child, _ = r.store.ItemByNative(r.ctx, id, "child")
		return child != nil
	})
	if child.TurnID != parent.TurnID || child.ParentItemID == nil || *child.ParentItemID != parent.ID {
		t.Fatalf("the step went to turn %s under %v; the sub-agent is in %s as %s", child.TurnID, child.ParentItemID, parent.TurnID, parent.ID)
	}
	if s, _ := r.store.Session(r.ctx, id); s.Status != StatusIdle || s.ActiveTurnID != nil {
		t.Fatalf("the step started a turn: %+v", s)
	}
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 1 {
		t.Fatalf("%d turns", len(turns))
	}
	// A step with no parent the session knows is still the agent working by itself.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "orphan", ParentKey: "nobody", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls"})}}
	r.until(id, "a turn", func(s *Session) bool { return s.ActiveTurnID != nil && *s.ActiveTurnID != parent.TurnID })
}

// Details shown unasked start nothing: after a restart, a session whose harness is not running
// is answered from the store and said to be dormant. Asked for plainly, it is started to look.
func TestDetailsShownUnaskedStartNoHarness(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	r.restart()

	d, err := r.svc.InspectIf(r.ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Dormant || r.fake.last() != nil {
		t.Fatalf("inspecting if running: dormant=%v, started=%v", d.Dormant, r.fake.last() != nil)
	}
	if d, err = r.svc.Inspect(r.ctx, id); err != nil {
		t.Fatal(err)
	}
	if d.Dormant || r.fake.last() == nil {
		t.Fatalf("inspecting plainly: dormant=%v, started=%v", d.Dormant, r.fake.last() != nil)
	}
}
