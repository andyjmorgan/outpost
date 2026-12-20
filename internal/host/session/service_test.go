//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is a harness that does what the test tells it and records what it was asked.
type fake struct {
	steer bool
	fork  string // where it can fork a conversation (Capabilities.Fork)
	mu    sync.Mutex
	rts   []*fakeRuntime
	// gates hold a runtime call of a kind (start, steer, answer) after it is recorded, until the
	// gate is closed: the harness has the instruction but has not returned.
	gates map[string]chan struct{}
	// effortAtStart is Capabilities.EffortAtStart.
	effortAtStart bool
	// approvalsAtStart is Capabilities.ApprovalsAtStart; fullAccessAtStart is Capabilities.FullAccessAtStart.
	approvalsAtStart  bool
	fullAccessAtStart bool
	// modesAtStart is Capabilities.ModesAtStart.
	modesAtStart []string
	// steerErr is what Steer returns.
	steerErr error
	// queueFirst is Capabilities.QueueFirst.
	queueFirst bool
	// route is what ChildRoute answers (ChildDirect by default); childErr is what ChildCommand
	// returns.
	route     string
	childErr  error
	childHook func() // called inside ChildCommand
	// compact is Capabilities.Compact.
	compact string
	// openErrs are what the next Opens return, one each, before Opens succeed again.
	openErrs []error
	opens    int
}

func (f *fake) gate(kind string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gates == nil {
		f.gates = map[string]chan struct{}{}
	}
	if f.gates[kind] == nil {
		f.gates[kind] = make(chan struct{})
	}
	return f.gates[kind]
}

func (f *fake) wait(kind string) {
	f.mu.Lock()
	g := f.gates[kind]
	f.mu.Unlock()
	if g != nil {
		<-g
	}
}

func (f *fake) Harness() string { return "fake" }
func (f *fake) Capabilities() Capabilities {
	return Capabilities{Steer: f.steer, QueueFirst: f.queueFirst, Fork: f.fork, EffortAtStart: f.effortAtStart, ApprovalsAtStart: f.approvalsAtStart, FullAccessAtStart: f.fullAccessAtStart, ModesAtStart: f.modesAtStart, Compact: f.compact}
}
func (f *fake) Open(_ context.Context, s Session) (Runtime, error) {
	f.mu.Lock()
	f.opens++
	if len(f.openErrs) > 0 {
		err := f.openErrs[0]
		f.openErrs = f.openErrs[1:]
		f.mu.Unlock()
		return nil, err
	}
	f.mu.Unlock()
	rt := &fakeRuntime{done: make(chan struct{}), events: make(chan AdapterEvent, 64), session: s, owner: f}
	f.mu.Lock()
	f.rts = append(f.rts, rt)
	f.mu.Unlock()
	return rt, nil
}

func (f *fake) last() *fakeRuntime {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.rts) == 0 {
		return nil
	}
	return f.rts[len(f.rts)-1]
}

type fakeRuntime struct {
	done      chan struct{}
	closeOnce sync.Once
	events    chan AdapterEvent
	session   Session
	owner     *fake
	mu        sync.Mutex
	calls     []string
}

func (r *fakeRuntime) record(call string) {
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
}
func (r *fakeRuntime) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}
func (r *fakeRuntime) Events() <-chan AdapterEvent { return r.events }
func (r *fakeRuntime) StartTurn(in TurnInput) error {
	r.record("start:" + in.Text)
	r.owner.wait("start")
	return nil
}
func (r *fakeRuntime) Steer(in TurnInput) error {
	r.record("steer:" + in.Text)
	r.owner.wait("steer")
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	return r.owner.steerErr
}
func (r *fakeRuntime) Interrupt() error { r.record("interrupt"); return nil }
func (r *fakeRuntime) Answer(id string, a Answer) error {
	r.record("answer:" + id + ":" + a.Decision)
	r.owner.wait("answer")
	return nil
}
func (r *fakeRuntime) Configure(c Config) error { r.record("configure:" + c.Mode); return nil }
func (r *fakeRuntime) StopTask(id string) error { r.record("stop:" + id); return nil }
func (r *fakeRuntime) Done() <-chan struct{}    { return r.done }
func (r *fakeRuntime) Close() error {
	r.closeOnce.Do(func() {
		r.record("close")
		go func() { r.owner.wait("exit"); close(r.done) }()
	})
	return nil
}

type rig struct {
	t     *testing.T
	ctx   context.Context
	store *Store
	svc   *Service
	fake  *fake
	n     int
}

func newRig(t *testing.T, steer bool) *rig {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f := &fake{steer: steer}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return &rig{t: t, ctx: ctx, store: store, svc: New(store, f), fake: f}
}

func (r *rig) cmd(session, op string, args any) (int64, error) {
	r.n++
	raw, _ := json.Marshal(args)
	return r.svc.Execute(r.ctx, Command{ID: "cmd-" + op + "-" + string(rune('a'+r.n)), SessionID: session, Op: op, Args: raw})
}

func (r *rig) must(seq int64, err error) int64 {
	r.t.Helper()
	if err != nil {
		r.t.Fatal(err)
	}
	return seq
}

// until waits for the session to satisfy pred. It follows committed events, never a sleep.
func (r *rig) until(id string, what string, pred func(*Session) bool) *Session {
	r.t.Helper()
	sub, _, _, err := r.svc.Watch(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer sub.Close()
	for {
		s, err := r.store.Session(r.ctx, id)
		if err != nil {
			r.t.Fatal(err)
		}
		if s != nil && pred(s) {
			return s
		}
		select {
		case <-sub.C:
		case <-r.ctx.Done():
			r.t.Fatalf("timed out waiting for %s; session is %+v", what, s)
		}
	}
}

func (r *rig) untilCalls(n int) *fakeRuntime {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		if rt := r.fake.last(); rt != nil && len(rt.Calls()) >= n {
			return rt
		}
		select {
		case <-deadline:
			r.t.Fatalf("the harness was never called %d times", n)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func (r *rig) start(prompt string) string {
	r.t.Helper()
	id := newID("ses")
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work", "prompt": prompt, "messageId": "msg-" + id}))
	return id
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestATurnFromPromptToAnswerToEnd(t *testing.T) {
	r := newRig(t, false)
	id := r.start("list the files")
	rt := r.untilCalls(1)
	if got := rt.Calls()[0]; got != "start:list the files" {
		t.Fatalf("the harness got %q", got)
	}
	if rt.session.Mode != ModeFullAccess {
		t.Fatalf("default mode is %q, want full access", rt.session.Mode)
	}

	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-1"), Model: ptr("m-1")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	// Streaming text is the same item again with more of it.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemRunning, Body: body(map[string]any{"text": "I will", "streaming": true})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]any{"text": "I will look.", "streaming": false})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "c1", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls"})}}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-req-1", Kind: "command", Title: "Run ls",
		Options: []Option{{Decision: "accept", Label: "Allow"}, {Decision: "decline", Label: "Deny"}}}}

	s := r.until(id, "the session to wait on the user", func(s *Session) bool { return s.Status == StatusWaiting })
	if s.PendingRequest == nil || s.PendingRequest.Kind != "command" || s.NativeID == nil || *s.NativeID != "native-1" {
		t.Fatalf("waiting session: %+v", s)
	}
	reqID := s.PendingRequest.ID

	// A decision the request does not offer is refused, and so is anything for another session.
	if _, err := r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "accept_session"}); code(err) != "invalid" {
		t.Fatalf("an option the harness did not offer: %v", err)
	}
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "accept"}))
	rt = r.untilCalls(2)
	if got := rt.Calls()[1]; got != "answer:n-req-1:accept" {
		t.Fatalf("the harness got %q", got)
	}
	// First answer wins; the second is told what was decided.
	_, err := r.cmd(id, "request.answer", map[string]any{"requestId": reqID, "decision": "decline"})
	var conflict *Error
	if !errors.As(err, &conflict) || conflict.Code != "conflict" || conflict.Resolution == nil || conflict.Resolution.Decision != "accept" {
		t.Fatalf("a second answer: %v", err)
	}
	r.until(id, "the session to run again", func(s *Session) bool { return s.Status == StatusRunning && s.PendingRequest == nil })

	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted, Usage: &Usage{Input: 10, Output: 5}}
	s = r.until(id, "the turn to end", func(s *Session) bool { return s.Status == StatusIdle })
	if s.ActiveTurnID != nil {
		t.Fatalf("idle session still has an active turn")
	}

	items, _ := r.store.Items(r.ctx, id, 0, 50)
	var types []string
	for _, it := range items {
		types = append(types, it.Type+":"+it.Status)
	}
	want := []string{"user_message:completed", "assistant_message:completed", "command:completed", "request:completed"}
	if len(types) != len(want) {
		t.Fatalf("items: %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("items: %v, want %v", types, want)
		}
	}
	// The prompt is the item the client named, so its optimistic bubble and the record are one.
	if items[0].ID != "msg-"+id {
		t.Fatalf("the prompt's id is %q", items[0].ID)
	}
	turns, _ := r.store.Turns(r.ctx, id)
	if len(turns) != 1 || turns[0].Status != TurnCompleted || turns[0].Usage == nil || turns[0].Usage.Input != 10 {
		t.Fatalf("turns: %+v", turns[0])
	}
}

func TestQueuedQuestionAnswerLeavesOtherRequestsOpen(t *testing.T) {
	r := newRig(t, true)
	id := r.start("work")
	rt := r.untilCalls(1)
	apply := func(ev AdapterEvent) {
		t.Helper()
		if err := r.svc.apply(r.ctx, id, rt, ev); err != nil {
			t.Fatal(err)
		}
	}
	apply(AdapterEvent{Kind: EventTurnStarted})
	open := func(key, answer string) *Request {
		t.Helper()
		apply(AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: key, Kind: "question", Answer: answer,
			Questions: []Question{{ID: "q", Text: key + "?"}}}})
		req, err := r.store.RequestByNative(r.ctx, id, key)
		if err != nil || req == nil {
			t.Fatalf("%s: %v", key, err)
		}
		return req
	}
	first := open("First", AnswerMessage)
	second := open("Second", AnswerMessage)
	live := open("Live", AnswerLive)
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": first.ID, "decision": "accept", "answers": map[string][]string{"q": {"Yes"}}}))
	if queued, _ := r.store.TurnsWithStatus(r.ctx, id, TurnQueued); len(queued) != 1 {
		t.Fatalf("queued answers: %v", queued)
	}
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": live.ID, "decision": "decline"}))
	apply(AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
	s := r.until(id, "queued answer to start", func(s *Session) bool { return s.Status == StatusStarting })
	if s.PendingRequest == nil || s.PendingRequest.ID != second.ID {
		t.Fatalf("delivering the answer to First also settled Second: %+v", s)
	}
	if calls := r.untilCalls(3).Calls(); calls[2] != "start:First? Yes" {
		t.Fatalf("answer: %v", calls)
	}
	apply(AdapterEvent{Kind: EventTurnStarted})
	apply(AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": second.ID, "decision": "decline"}))
	s, _ = r.store.Session(r.ctx, id)
	if s.Status != StatusIdle || s.PendingRequest != nil || s.ActiveTurnID != nil {
		t.Fatalf("skip started another turn: %+v", s)
	}
}

func TestARetriedCommandDoesNothingTwice(t *testing.T) {
	r := newRig(t, false)
	id := newID("ses")
	args, _ := json.Marshal(map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work", "prompt": "hello"})
	cmd := Command{ID: "one-command", Op: "session.start", Args: args}
	first, err := r.svc.Execute(r.ctx, cmd)
	r.must(first, err)
	second, err := r.svc.Execute(r.ctx, cmd)
	r.must(second, err)
	if first != second {
		t.Fatalf("a retry returned sequence %d, the original %d", second, first)
	}
	r.untilCalls(1)
	send, _ := json.Marshal(map[string]any{"text": "again", "messageId": "m-2"})
	rt := r.fake.last()
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	for range 3 {
		r.must(r.svc.Execute(r.ctx, Command{ID: "send-once", SessionID: id, Op: "turn.send", Args: send}))
	}
	r.untilCalls(2)
	time.Sleep(20 * time.Millisecond) // give a wrongly repeated start time to show up
	if calls := r.fake.last().Calls(); len(calls) != 2 {
		t.Fatalf("the harness was called %v", calls)
	}
	if _, err := r.svc.Execute(r.ctx, Command{ID: "send-once", SessionID: "another", Op: "turn.send", Args: send}); code(err) != "conflict" {
		t.Fatalf("a command id reused for another session: %v", err)
	}
}

func TestSendingAMessageReopensACompletedSession(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	r.must(r.cmd(id, "session.archive", nil))

	if _, err := r.cmd(id, "turn.send", map[string]any{"text": "first", "messageId": "msg-" + id}); code(err) != "conflict" {
		t.Fatalf("duplicate message: %v", err)
	}
	s, err := r.store.Session(r.ctx, id)
	if err != nil || s.ArchivedAt == nil {
		t.Fatalf("session after rejected send: %+v, %v", s, err)
	}

	r.must(r.cmd(id, "turn.send", map[string]any{"text": "one more thing"}))
	s, err = r.store.Session(r.ctx, id)
	if err != nil || s.ArchivedAt != nil || s.Status != StatusStarting {
		t.Fatalf("session after follow-up: %+v, %v", s, err)
	}
}

func TestAMessageDuringATurnQueuesOrSteers(t *testing.T) {
	// A harness that cannot take a message mid-turn: it waits its turn.
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "second"}))
	if calls := rt.Calls(); len(calls) != 1 {
		t.Fatalf("a queued message reached the harness early: %v", calls)
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	rt = r.untilCalls(2)
	if got := rt.Calls()[1]; got != "start:second" {
		t.Fatalf("the queued message went as %q", got)
	}
	turns, _ := r.store.Turns(r.ctx, id)
	if len(turns) != 2 || turns[0].Status != TurnCompleted || turns[1].Status != TurnStarting {
		t.Fatalf("turns: %s %s", turns[0].Status, turns[1].Status)
	}

	// A harness that can: it goes straight in.
	r = newRig(t, true)
	id = r.start("first")
	rt = r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "also this"}))
	rt = r.untilCalls(2)
	if got := rt.Calls()[1]; got != "steer:also this" {
		t.Fatalf("the steer went as %q", got)
	}
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 1 {
		t.Fatalf("a steer made a new turn")
	}
}

// A harness that queues first still steers a queued message in when asked, and a queued message
// can be taken back before it goes.
func TestAQueuedMessageCanBeSentNowOrRemoved(t *testing.T) {
	r := newRig(t, true)
	r.fake.queueFirst = true
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-two", "text": "two"}))
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-three", "text": "three"}))
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-four", "text": "four"}))
	if calls := rt.Calls(); len(calls) != 1 {
		t.Fatalf("a harness that queues first steered on its own: %v", calls)
	}
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 4 {
		t.Fatalf("want three queued turns behind the first, got %d turns", len(turns))
	}

	// Send now: into the running turn, and its queued turn is gone.
	r.must(r.cmd(id, "message.send_now", map[string]any{"messageId": "m-three"}))
	rt = r.untilCalls(2)
	if got := rt.Calls()[1]; got != "steer:three" {
		t.Fatalf("send now went as %q", got)
	}
	sess, _ := r.store.Session(r.ctx, id)
	item, _ := r.store.Item(r.ctx, "m-three")
	if item == nil || item.TurnID != *sess.ActiveTurnID || !strings.Contains(string(item.Body), `"intent":"steer"`) {
		t.Fatalf("the sent message is not in the running turn: %+v", item)
	}

	// Remove: the message and its turn are gone.
	r.must(r.cmd(id, "message.remove", map[string]any{"messageId": "m-two"}))
	if item, _ := r.store.Item(r.ctx, "m-two"); item != nil {
		t.Fatalf("a removed message is still there")
	}
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 2 {
		t.Fatalf("want the running turn and one queued, got %d turns", len(turns))
	}

	// Neither can be done again, nor to a message that was never queued.
	for _, c := range []struct{ op, msg, want string }{
		{"message.send_now", "m-three", "conflict"},
		{"message.remove", "m-three", "conflict"},
		{"message.remove", "m-two", "not_found"},
		{"message.send_now", "nope", "not_found"},
	} {
		if _, err := r.cmd(id, c.op, map[string]any{"messageId": c.msg}); code(err) != c.want {
			t.Fatalf("%s %s: %v, want %s", c.op, c.msg, err, c.want)
		}
	}

	// What is left still goes in order when the turn ends.
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	rt = r.untilCalls(3)
	if got := rt.Calls()[2]; got != "start:four" {
		t.Fatalf("the remaining queued message went as %q", got)
	}
}

// A turn that ends without taking in a steer: the harness answers it next by itself, so it gets
// that turn, and the queue waits behind it rather than being sent into the middle of it.
func TestAMissedSteerGetsTheNextTurn(t *testing.T) {
	r := newRig(t, true)
	r.fake.queueFirst = true
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-steer", "text": "steer", "delivery": "steer"}))
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-queued", "text": "queued"}))
	r.untilCalls(2)
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted, Steered: []string{"m-steer"}}
	s := r.until(id, "the steer's turn", func(s *Session) bool { return s.Status == StatusStarting })
	turn, _ := r.store.Turn(r.ctx, *s.ActiveTurnID)
	item, _ := r.store.Item(r.ctx, "m-steer")
	if turn == nil || turn.Trigger != "steer" || item.TurnID != turn.ID {
		t.Fatalf("the steer's turn: %+v, its message in %s", turn, item.TurnID)
	}
	time.Sleep(20 * time.Millisecond)
	if calls := rt.Calls(); len(calls) != 2 {
		t.Fatalf("something was sent into the steer's turn: %v", calls)
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	if got := r.untilCalls(3).Calls()[2]; got != "start:queued" {
		t.Fatalf("after the steer's turn, %q went", got)
	}
}

// A harness that cannot steer leaves a queued message where it is while a turn runs.
func TestSendNowWithoutSteeringWaits(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	r.must(r.cmd(id, "turn.send", map[string]any{"messageId": "m-two", "text": "two"}))
	if _, err := r.cmd(id, "message.send_now", map[string]any{"messageId": "m-two"}); code(err) != "conflict" {
		t.Fatalf("send now without steering: %v", err)
	}
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 2 || turns[1].Status != TurnQueued {
		t.Fatalf("the queued message moved")
	}
}

func TestSubscribeGivesASnapshotOrAReplay(t *testing.T) {
	r := newRig(t, false)
	id := r.start("hello")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemRunning, Body: body(map[string]any{"text": "hi"})}}
	r.until(id, "the first item", func(s *Session) bool {
		items, _ := r.store.Items(r.ctx, id, 0, 10)
		return s.Status == StatusRunning && len(items) == 2
	})

	// A new client: a snapshot, then live events from there.
	sub, snap, replay, err := r.svc.Subscribe(r.ctx, id, 0)
	if err != nil || snap == nil || replay != nil {
		t.Fatalf("first subscribe: %v %v %v", snap, replay, err)
	}
	if snap.Session.Status != StatusRunning || len(snap.Items) < 2 || len(snap.Turns) != 1 {
		t.Fatalf("snapshot: %+v with %d items", snap.Session, len(snap.Items))
	}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]any{"text": "hi there"})}}
	var live Event
	for live = range sub.C {
		if live.Seq > snap.Seq {
			break
		}
	}
	var item Item
	json.Unmarshal(live.Entity, &item)
	if live.Type != EventItemUpdated || item.Status != ItemCompleted {
		t.Fatalf("live event: %s %+v", live.Type, item)
	}
	sub.Close()

	// A client that was away briefly: just what it missed.
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	sub, snap, replay, err = r.svc.Subscribe(r.ctx, id, live.Seq)
	if err != nil || snap != nil || len(replay) == 0 {
		t.Fatalf("resume: %v %d %v", snap, len(replay), err)
	}
	for _, e := range replay {
		if e.Seq <= live.Seq || e.SessionID != id {
			t.Fatalf("replayed an event it already had or another session's: %+v", e)
		}
	}
	sub.Close()

	// A cursor from another database, or too far behind: a snapshot.
	for _, after := range []int64{1 << 40} {
		sub, snap, _, err = r.svc.Subscribe(r.ctx, id, after)
		if err != nil || snap == nil {
			t.Fatalf("subscribe after %d: %v %v", after, snap, err)
		}
		sub.Close()
	}
	if _, _, _, err := r.svc.Subscribe(r.ctx, "missing", 0); code(err) != "not_found" {
		t.Fatalf("subscribing to a session that does not exist: %v", err)
	}
}

func TestAnEmptySessionSendsEmptyListsNotNull(t *testing.T) {
	r := newRig(t, false)
	id := newID("ses")
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": "/work"}))

	sub, snap, _, err := r.svc.Subscribe(r.ctx, id, 0)
	if err != nil || snap == nil {
		t.Fatalf("subscribe: %v %v", snap, err)
	}
	sub.Close()
	page, err := r.svc.Page(r.ctx, id, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range map[string]any{"snapshot": snap, "page": page} {
		raw, _ := json.Marshal(v)
		var lists map[string]json.RawMessage
		json.Unmarshal(raw, &lists)
		for _, field := range []string{"turns", "items", "requests"} {
			if got := string(lists[field]); got != "[]" {
				t.Errorf("%s %s = %s, want []", what, field, got)
			}
		}
	}
}

func TestASlowSubscriberIsCutOffNotWaitedFor(t *testing.T) {
	r := newRig(t, false)
	id := r.start("go")
	rt := r.untilCalls(1)
	slow, _, _, err := r.svc.Subscribe(r.ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	for i := 0; i < SubscriberBudget+50; i++ {
		rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemRunning, Body: body(map[string]int{"n": i})}}
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	// The session finished although nobody read the slow subscriber.
	r.until(id, "the turn to end", func(s *Session) bool { return s.Status == StatusIdle })
	if !slow.Lost() {
		t.Fatal("a subscriber that never read was not cut off")
	}
}

func TestTheHarnessStartsWorkByItselfAndExits(t *testing.T) {
	r := newRig(t, false)
	id := r.start("run it in the background")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTasks, Tasks: []BackgroundTask{{ID: "t1", Kind: "command", Title: "sleep 60"}}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	s := r.until(id, "idle with a task", func(s *Session) bool { return s.Status == StatusIdle && len(s.BackgroundTasks) == 1 })
	if s.ActiveTurnID != nil {
		t.Fatal("still has a turn")
	}
	// The task finishes and the harness picks the conversation up without a prompt.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a9", Type: "assistant_message", Status: ItemRunning, Body: body(map[string]string{"text": "it finished"})}}
	r.until(id, "a turn the harness started", func(s *Session) bool { return s.Status == StatusRunning })
	turns, _ := r.store.Turns(r.ctx, id)
	if len(turns) != 2 || turns[1].Trigger != "background" {
		t.Fatalf("turns: %+v", turns)
	}
	// The process dies mid-turn: nothing is left running or pending.
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "q", Kind: "command", Title: "x"}}
	r.until(id, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
	close(rt.events)
	s = r.until(id, "settled after the exit", func(s *Session) bool { return s.Status == StatusIdle })
	if s.PendingRequest != nil || len(s.BackgroundTasks) != 0 {
		t.Fatalf("after exit: %+v", s)
	}
	open, _ := r.store.OpenItems(r.ctx, id)
	pending, _ := r.store.Requests(r.ctx, id, true)
	if len(open) != 0 || len(pending) != 0 {
		t.Fatalf("left open: %d items, %d requests", len(open), len(pending))
	}
	// The next message opens a new process.
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "still there?"}))
	deadline := time.After(5 * time.Second)
	for r.fake.last() == rt {
		select {
		case <-deadline:
			t.Fatal("no new process was opened")
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func TestRecoverAfterARestart(t *testing.T) {
	r := newRig(t, false)
	// One session waiting on an approval, one on a question.
	approval := r.start("needs approval")
	rt1 := r.untilCalls(1)
	rt1.events <- AdapterEvent{Kind: EventTurnStarted}
	rt1.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "c", Type: "command", Status: ItemRunning, Body: body(map[string]string{"command": "make"})}}
	rt1.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "r1", Kind: "command", Title: "Run make"}}
	r.until(approval, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })

	question := r.start("needs an answer")
	deadline := time.After(5 * time.Second)
	for r.fake.last() == rt1 || len(r.fake.last().Calls()) == 0 {
		select {
		case <-deadline:
			t.Fatal("second session never started")
		case <-time.After(2 * time.Millisecond):
		}
	}
	rt2 := r.fake.last()
	rt2.events <- AdapterEvent{Kind: EventTurnStarted}
	rt2.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "r2", Kind: "question", Title: "Which?",
		Questions: []Question{{ID: "q1", Text: "Which database?", Options: []QuestionOption{{Label: "Postgres"}, {Label: "SQLite"}}}}}}
	q := r.until(question, "waiting", func(s *Session) bool { return s.Status == StatusWaiting })
	questionID := q.PendingRequest.ID

	// The agent restarts: a new service over the same database, and no processes.
	f2 := &fake{}
	svc := New(r.store, f2)
	if err := svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.svc, r.fake = svc, f2

	a, _ := r.store.Session(r.ctx, approval)
	if a.Status != StatusIdle || a.ActiveTurnID != nil || a.PendingRequest != nil {
		t.Fatalf("the approval session after restart: %+v", a)
	}
	reqs, _ := r.store.Requests(r.ctx, approval, false)
	if len(reqs) != 1 || reqs[0].Status != RequestExpired || reqs[0].Answer != AnswerNone {
		t.Fatalf("the approval after restart: %+v", reqs[0])
	}
	if open, _ := r.store.OpenItems(r.ctx, approval); len(open) != 0 {
		t.Fatalf("%d items still open", len(open))
	}
	if _, err := r.cmd(approval, "request.answer", map[string]any{"requestId": reqs[0].ID, "decision": "accept"}); code(err) != "conflict" {
		t.Fatalf("answering an expired approval: %v", err)
	}
	if effects, _ := r.store.PendingEffects(r.ctx); len(effects) != 0 {
		t.Fatalf("%d effects would be sent again", len(effects))
	}

	// The question is still there, and answering it sends a message to a new process.
	qs, _ := r.store.Session(r.ctx, question)
	if qs.Status != StatusWaiting || qs.ActiveTurnID != nil || qs.PendingRequest == nil || qs.PendingRequest.ID != questionID {
		t.Fatalf("the question session after restart: %+v", qs)
	}
	r.must(r.cmd(question, "request.answer", map[string]any{"requestId": questionID, "answers": map[string][]string{"q1": {"SQLite"}}}))
	rt := r.untilCalls(1)
	if got := rt.Calls()[0]; got != "start:Which database? SQLite" {
		t.Fatalf("the answer went as %q", got)
	}
	qs = r.until(question, "a new turn", func(s *Session) bool { return s.Status == StatusStarting })
	if qs.PendingRequest != nil {
		t.Fatal("the answered question is still pending")
	}
}

func TestSessionCommands(t *testing.T) {
	r := newRig(t, false)
	if _, err := r.cmd("", "session.start", map[string]any{"harness": "nope", "cwd": "/w"}); code(err) != "unavailable" {
		t.Fatalf("a harness that is not installed: %v", err)
	}
	if _, err := r.cmd("", "session.start", map[string]any{"harness": "fake", "cwd": "relative"}); code(err) != "invalid" {
		t.Fatalf("a relative folder: %v", err)
	}
	id := newID("ses")
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "fake", "cwd": "/w", "mode": ModeAsk}))
	s, _ := r.store.Session(r.ctx, id)
	if s.Status != StatusIdle || s.Mode != ModeAsk || r.fake.last() != nil {
		t.Fatalf("a session started without a prompt: %+v", s)
	}
	r.must(r.cmd(id, "session.rename", map[string]any{"title": "  Fix the build "}))
	r.must(r.cmd(id, "session.configure", map[string]any{"mode": ModeAcceptEdits, "model": "m-2"}))
	if _, err := r.cmd(id, "session.configure", map[string]any{"mode": "anything"}); code(err) != "invalid" {
		t.Fatalf("an unknown mode: %v", err)
	}
	if _, err := r.cmd(id, "turn.interrupt", nil); code(err) != "conflict" {
		t.Fatalf("interrupting nothing: %v", err)
	}
	s, _ = r.store.Session(r.ctx, id)
	if *s.Title != "Fix the build" || s.Mode != ModeAcceptEdits || *s.Model != "m-2" {
		t.Fatalf("after rename and configure: %+v", s)
	}
	r.must(r.cmd(id, "session.archive", nil))
	if s, _ = r.store.Session(r.ctx, id); s.ArchivedAt == nil {
		t.Fatal("not archived")
	}
	sub, _, sessions, err := r.svc.Watch(r.ctx)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("watch: %d %v", len(sessions), err)
	}
	r.must(r.cmd(id, "session.delete", nil))
	if e := <-sub.C; e.Type != EventSessionRemoved || e.SessionID != id {
		t.Fatalf("watchers were told %s", e.Type)
	}
	sub.Close()
	if s, _ = r.store.Session(r.ctx, id); s != nil {
		t.Fatal("still there after delete")
	}
	if _, err := r.cmd(id, "turn.send", map[string]any{"text": "hi"}); code(err) != "not_found" {
		t.Fatalf("a message to a deleted session: %v", err)
	}
}

// A long session is opened at its newest end and read backwards, a bounded window at a time.
func TestAHugeSessionOpensAtTheEndAndPagesBackwards(t *testing.T) {
	r := newRig(t, false)
	id := r.start("turn 1")
	const turns, perTurn = 30, 20
	for n := 1; n <= turns; n++ {
		if n > 1 {
			r.must(r.cmd(id, "turn.send", map[string]any{"text": "next"}))
		}
		rt := r.untilCalls(n)
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		for i := 0; i < perTurn; i++ {
			key := "t" + string(rune('A'+n)) + string(rune('a'+i))
			rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: key, Type: "command", Status: ItemCompleted, Body: body(map[string]string{"output": "ok"})}}
		}
		rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
		want := n
		r.until(id, "the turn to end", func(s *Session) bool {
			done, _ := r.store.TurnsWithStatus(r.ctx, id, TurnCompleted)
			return s.Status == StatusIdle && len(done) == want
		})
	}
	total := turns * (perTurn + 1) // each turn has its prompt

	sub, snap, _, err := r.svc.Subscribe(r.ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	sub.Close()
	if len(snap.Items) != windowItems || !snap.HasMore {
		t.Fatalf("the snapshot holds %d items, more=%v", len(snap.Items), snap.HasMore)
	}
	if last := snap.Items[len(snap.Items)-1].Ordinal; last != total {
		t.Fatalf("the snapshot ends at item %d of %d", last, total)
	}
	if len(snap.Turns) >= turns {
		t.Fatalf("the snapshot carries %d turns for a %d-item window", len(snap.Turns), len(snap.Items))
	}
	for _, item := range snap.Items {
		found := false
		for _, turn := range snap.Turns {
			found = found || turn.ID == item.TurnID
		}
		if !found {
			t.Fatalf("item %d's turn is not in the snapshot", item.Ordinal)
		}
	}

	// Scroll up to the very first message, a page at a time, with no gaps or repeats.
	seen, before, pages := len(snap.Items), snap.Items[0].Ordinal, 0
	for more := snap.HasMore; more; pages++ {
		p, err := r.svc.Page(r.ctx, id, before, 150)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Items) == 0 || len(p.Items) > 150 || p.Items[len(p.Items)-1].Ordinal != before-1 {
			t.Fatalf("page before %d: %d items ending at %d", before, len(p.Items), p.Items[len(p.Items)-1].Ordinal)
		}
		seen, before, more = seen+len(p.Items), p.Items[0].Ordinal, p.HasMore
	}
	if seen != total || before != 1 {
		t.Fatalf("paging reached item %d having seen %d of %d", before, seen, total)
	}

	// The window is bounded by size as well as count.
	big := newRig(t, false)
	bid := big.start("big")
	rt := big.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	chunk := strings.Repeat("x", 200<<10)
	for i := 0; i < 12; i++ {
		rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "big" + string(rune('a'+i)), Type: "command", Status: ItemCompleted, Body: body(map[string]string{"output": chunk})}}
	}
	// One item far over the limit is recorded as omitted, not stored.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "huge", Type: "command", Status: ItemCompleted, Body: body(map[string]string{"output": strings.Repeat("y", 2<<20)})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	big.until(bid, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	sub, snap, _, err = big.svc.Subscribe(big.ctx, bid, 0)
	if err != nil {
		t.Fatal(err)
	}
	sub.Close()
	size := 0
	for _, item := range snap.Items {
		size += len(item.Body)
	}
	if size > windowBytes+MaxItemBody || !snap.HasMore || len(snap.Items) >= 14 {
		t.Fatalf("a snapshot of %d items is %d bytes, more=%v", len(snap.Items), size, snap.HasMore)
	}
	huge, _ := big.store.ItemByNative(big.ctx, bid, "huge")
	if len(huge.Body) > 1024 {
		t.Fatalf("an oversized item was stored whole: %d bytes", len(huge.Body))
	}
}

// A turn that was running when the agent died is picked up by itself; one the user had stopped,
// or one in a session that keeps dying, is not.
func TestATurnCutShortIsContinued(t *testing.T) {
	r := newRig(t, false)
	running := func(prompt string) string {
		id := r.start(prompt)
		deadline := time.After(5 * time.Second)
		for {
			rt := r.fake.last()
			if rt != nil && rt.session.ID == id && len(rt.Calls()) > 0 {
				native := "native-" + id
				rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: &native}
				rt.events <- AdapterEvent{Kind: EventTurnStarted}
				rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "c", Type: "command", Status: ItemRunning, Body: body(map[string]string{"command": "make"})}}
				break
			}
			select {
			case <-deadline:
				t.Fatal("the session never started")
			case <-time.After(2 * time.Millisecond):
			}
		}
		r.until(id, "running with a native id", func(s *Session) bool { return s.Status == StatusRunning && s.NativeID != nil })
		return id
	}
	working := running("build it")
	stopped := running("build the other one")
	r.must(r.cmd(stopped, "turn.interrupt", map[string]any{}))

	restart := func() *fake {
		f := &fake{}
		svc := New(r.store, f)
		if err := svc.Recover(r.ctx); err != nil {
			t.Fatal(err)
		}
		r.svc, r.fake = svc, f
		return f
	}
	f := restart()
	rt := r.untilCalls(1)
	if rt.session.ID != working || rt.Calls()[0] != "start:"+ContinuationPrompt {
		t.Fatalf("the continuation went to %s as %q", rt.session.ID, rt.Calls()[0])
	}
	s := r.until(working, "a continuation", func(s *Session) bool { return s.Status == StatusStarting })
	turns, _ := r.store.Turns(r.ctx, working)
	if len(turns) != 2 || turns[0].Status != TurnInterrupted || turns[1].Trigger != "continuation" || *turns[1].ContinuationOf != turns[0].ID || *s.ActiveTurnID != turns[1].ID {
		t.Fatalf("the turns after a restart: %+v %+v", turns[0], turns[1])
	}
	items, _ := r.store.Items(r.ctx, working, 0, 50)
	var notice, interrupted bool
	for _, i := range items {
		notice = notice || (i.Type == "notice" && i.TurnID == turns[1].ID)
		interrupted = interrupted || (i.Type == "command" && i.Status == ItemInterrupted)
	}
	if !notice || !interrupted {
		t.Fatalf("notice %v, the cut-off command marked %v", notice, interrupted)
	}
	// The one the user stopped stays stopped.
	if st, _ := r.store.Session(r.ctx, stopped); st.Status != StatusIdle {
		t.Fatalf("a stopped turn was continued: %+v", st)
	}
	f.mu.Lock()
	opened := len(f.rts)
	f.mu.Unlock()
	if opened != 1 {
		t.Fatalf("%d processes were started", opened)
	}

	// The session keeps dying mid-turn: after three pick-ups it is left for a person.
	for n := 2; n <= 4; n++ {
		rt.events <- AdapterEvent{Kind: EventTurnStarted}
		r.until(working, "running again", func(s *Session) bool { return s.Status == StatusRunning })
		restart()
		if n <= 3 {
			rt = r.untilCalls(1)
			r.until(working, "another continuation", func(s *Session) bool { return s.Status == StatusStarting })
		}
	}
	if st, _ := r.store.Session(r.ctx, working); st.Status != StatusIdle {
		t.Fatalf("a fourth continuation in five minutes: %+v", st)
	}
	if r.fake.last() != nil {
		t.Fatal("a process was started for a session that keeps dying")
	}
}

// A prompt that was accepted but never handed to the harness is sent after a restart, once.
func TestAPromptThatNeverLeftIsSent(t *testing.T) {
	r := newRig(t, false)
	now := time.Now().UTC()
	sess := &Session{ID: "ses_unsent", Harness: "fake", Cwd: "/work", Mode: ModeFullAccess, Status: StatusStarting, ActiveTurnID: ptr("trn_unsent"),
		BackgroundTasks: []BackgroundTask{}, CreatedAt: now, UpdatedAt: now}
	turn := &Turn{ID: "trn_unsent", SessionID: sess.ID, Ordinal: 1, Status: TurnStarting, Trigger: "user", StartedAt: now}
	msg := &Item{ID: "msg_unsent", SessionID: sess.ID, TurnID: turn.ID, Ordinal: 1, Type: "user_message", Status: ItemCompleted, StartedAt: now, EndedAt: &now,
		Body: body(map[string]any{"text": "ship it", "images": []string{}, "intent": "start"})}
	if _, err := r.store.Commit(r.ctx, Write{Changes: []any{sess, turn, msg},
		Effects: []Effect{{ID: "eff_unsent", SessionID: sess.ID, Kind: "turn.start", ProcessBound: true, Payload: json.RawMessage(`{}`)}}}); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	svc := New(r.store, f)
	if err := svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.svc, r.fake = svc, f
	rt := r.untilCalls(1)
	if got := rt.Calls(); len(got) != 1 || got[0] != "start:ship it" {
		t.Fatalf("the prompt was sent as %v", got)
	}
	turns, _ := r.store.Turns(r.ctx, sess.ID)
	if len(turns) != 1 || turns[0].Status != TurnStarting {
		t.Fatalf("the turn after a restart: %+v", turns)
	}
}

// Stopping the agent (an upgrade, a reboot) is a restart like any other: the turn its processes
// were in is picked up when it comes back, not recorded as stopped by the user.
func TestAnAgentShutdownIsContinued(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r := &rig{t: t, ctx: ctx, store: store, svc: New(store, f), fake: f}
	id := r.start("build it")
	rt := r.untilCalls(1)
	native := "native-1"
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: &native}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning && s.NativeID != nil })
	if err := r.svc.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f2 := &fake{}
	svc := New(store, f2)
	if err := svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	r.store, r.svc, r.fake = store, svc, f2
	if got := r.untilCalls(1).Calls()[0]; got != "start:"+ContinuationPrompt {
		t.Fatalf("after a shutdown the session was sent %q", got)
	}
}

// A title comes from the first prompt, then from the agent, and a person's own name beats both.
func TestWhereATitleComesFrom(t *testing.T) {
	r := newRig(t, false)
	id := r.start("  fix the flaky login test\nand then the docs  ")
	rt := r.untilCalls(1)
	s := r.until(id, "a title", func(s *Session) bool { return s.Title != nil })
	if *s.Title != "fix the flaky login test" || s.TitleBy != "prompt" {
		t.Fatalf("from the prompt: %q by %q", *s.Title, s.TitleBy)
	}
	rt.events <- AdapterEvent{Kind: EventMeta, Title: ptr("Fix flaky login test")}
	s = r.until(id, "the agent's title", func(s *Session) bool { return s.TitleBy == "harness" })
	if *s.Title != "Fix flaky login test" {
		t.Fatalf("from the agent: %q", *s.Title)
	}
	r.must(r.cmd(id, "session.rename", map[string]any{"title": "Login flake"}))
	rt.events <- AdapterEvent{Kind: EventMeta, Title: ptr("Something else entirely")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	s = r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	if *s.Title != "Login flake" || s.TitleBy != "user" {
		t.Fatalf("after a rename the agent changed it: %q by %q", *s.Title, s.TitleBy)
	}
	// A session named when it is started keeps that name.
	named := newID("ses")
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": named, "harness": "fake", "cwd": "/work", "title": "Release notes", "prompt": "draft them"}))
	if s, _ := r.store.Session(r.ctx, named); *s.Title != "Release notes" || s.TitleBy != "user" {
		t.Fatalf("named at the start: %q by %q", *s.Title, s.TitleBy)
	}
	// A very long first line is cut to a title's length.
	long := r.start(strings.Repeat("word ", 60))
	if s, _ := r.store.Session(r.ctx, long); len([]rune(*s.Title)) > 80 || !strings.HasSuffix(*s.Title, "…") {
		t.Fatalf("a long prompt as a title: %q", *s.Title)
	}
}

// A sub-agent working in the background is still working when the turn that started it ends.
func TestABackgroundSubAgentOutlivesItsTurn(t *testing.T) {
	r := newRig(t, false)
	id := r.start("survey the tests in the background")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "bg", Type: "subagent", Status: ItemRunning, Body: body(map[string]any{"title": "Survey", "background": true})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "cmd", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls"})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	open, _ := r.store.OpenItems(r.ctx, id)
	if len(open) != 1 || open[0].Type != "subagent" {
		t.Fatalf("still open after the turn: %+v", open)
	}
	// Something it says that has no mapping goes under its card, not the main conversation.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "unknown:bg:y", ParentKey: "bg", Type: "unknown", Status: ItemCompleted, Body: body(map[string]any{"where": "y"})}}
	// Its task ends later, between turns: the card finishes and the session stays idle.
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "bg", Type: "subagent", Status: ItemCompleted, Body: body(map[string]any{"title": "Survey", "background": false})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "unknown:x", Type: "unknown", Status: ItemCompleted, Body: body(map[string]any{"where": "x"})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "notice:n1", Type: "notice", Status: ItemCompleted, Body: body(map[string]string{"text": "The background task ended."})}}
	deadline := time.After(5 * time.Second)
	for {
		open, _ = r.store.OpenItems(r.ctx, id)
		items, _ := r.store.Items(r.ctx, id, 0, 50)
		if len(open) == 0 && len(items) >= 2 && items[len(items)-2].Type == "unknown" && items[len(items)-1].Type == "notice" {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("the sub-agent never finished: %+v", open)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if s, _ := r.store.Session(r.ctx, id); s.Status != StatusIdle || s.ActiveTurnID != nil {
		t.Fatalf("something said between turns started a turn: %+v", s)
	}
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	var card, child *Item
	for i := range items {
		switch {
		case items[i].Type == "subagent":
			card = items[i]
		case items[i].Type == "unknown" && items[i].NativeID != nil && *items[i].NativeID == "unknown:bg:y":
			child = items[i]
		}
	}
	if card == nil || child == nil || child.ParentItemID == nil || *child.ParentItemID != card.ID || child.TurnID != card.TurnID {
		t.Fatalf("the sub-agent's unknown message between turns: %+v under %+v", child, card)
	}
}

func TestResumedSubAgentRecordsItsLatestFinish(t *testing.T) {
	r := newRig(t, false)
	id, rt := bgAgent(r)
	update := func(status string) *Item {
		ev := AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "bg", Type: "subagent", Status: status}}
		if err := r.svc.apply(r.ctx, id, rt, ev); err != nil {
			t.Fatal(err)
		}
		return r.bgItem(id)
	}
	first := update(ItemCompleted)
	resumed := update(ItemRunning)
	last := update(ItemCompleted)
	if resumed.EndedAt != nil || !last.StartedAt.Equal(first.StartedAt) || first.EndedAt == nil || last.EndedAt == nil || !last.EndedAt.After(*first.EndedAt) {
		t.Fatalf("sub-agent timestamps: first %v, resumed %v, last %v", first, resumed, last)
	}
}

func TestChildRequestOutlivesParentTurnAndExpiresWithProcess(t *testing.T) {
	r := newRig(t, false)
	id, rt := bgAgent(r)
	apply := func(ev AdapterEvent) {
		t.Helper()
		if err := r.svc.apply(r.ctx, id, rt, ev); err != nil {
			t.Fatal(err)
		}
	}
	apply(AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "child-q", ParentKey: "bg", Kind: "question", Title: "Continue?"}})
	req, _ := r.store.RequestByNative(r.ctx, id, "child-q")
	card := r.bgItem(id)
	item, _ := r.store.Item(r.ctx, req.ItemID)
	sess, _ := r.store.Session(r.ctx, id)
	if item.ParentItemID == nil || *item.ParentItemID != card.ID || req.TurnID != card.TurnID || sess.ActiveTurnID != nil || sess.Status != StatusIdle {
		t.Fatalf("the child request must stay in the child's canvas: %+v, %+v", item, sess)
	}
	apply(AdapterEvent{Kind: EventTurnStarted})
	apply(AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted})
	req, _ = r.store.Request(r.ctx, req.ID)
	if req.Status != RequestPending {
		t.Fatal("ending the parent turn cancelled the child's request", req)
	}
	sess, _ = r.store.Session(r.ctx, id)
	if err := r.svc.recoverSession(r.ctx, sess, nil); err != nil {
		t.Fatal(err)
	}
	req, _ = r.store.Request(r.ctx, req.ID)
	if req.Status != RequestExpired || req.Answer != AnswerNone {
		t.Fatal("a child's answer must never be redirected to the parent after restart", req)
	}
}

func TestNamedAgentFavorite(t *testing.T) {
	r := newRig(t, true)
	settings := AgentSettings{Name: "Navi", Job: "Report", Harness: "fake"}
	original, err := r.svc.SaveAgent(r.ctx, "navi", "/work", settings, "instructions")
	if err != nil {
		t.Fatal(err)
	}
	set := func(action string) *Session {
		t.Helper()
		if err := r.svc.setFavorite(r.ctx, original.ID, action); err != nil {
			t.Fatal(err)
		}
		sess, _, err := r.svc.ReadAgent(r.ctx, original.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sess
	}
	added := set("import")
	if added.Agent.FavoritedAt == nil || added.Agent.Revision != original.Agent.Revision || !added.UpdatedAt.Equal(original.UpdatedAt) {
		t.Fatal("import did not preserve the profile revision and activity time")
	}
	for _, action := range []string{"add", "import"} {
		if got := set(action).Agent.FavoritedAt; got == nil || !got.Equal(*added.Agent.FavoritedAt) {
			t.Fatal("duplicate star changed the timestamp")
		}
	}
	settings.Name, settings.Revision = "Navigator", original.Agent.Revision
	edited, err := r.svc.SaveAgent(r.ctx, original.ID, "/work", settings, "new instructions")
	if err != nil || edited.Agent.FavoritedAt == nil || !edited.Agent.FavoritedAt.Equal(*added.Agent.FavoritedAt) {
		t.Fatal("profile edit lost favorite", err)
	}
	set("remove")
	if got := set("import").Agent; got.FavoritedAt != nil || !got.FavoriteCleared {
		t.Fatal("late import undid an unstar")
	}
	if got := set("add").Agent; got.FavoritedAt == nil || got.FavoriteCleared {
		t.Fatal("could not star again")
	}
	if err := r.svc.setFavorite(r.ctx, r.start(""), "add"); err == nil {
		t.Fatal("starred an ordinary session")
	}
	if err := r.svc.setFavorite(r.ctx, original.ID, ""); err == nil {
		t.Fatal("accepted a missing action")
	}
}

func TestNamedAgentIconColor(t *testing.T) {
	r := newRig(t, true)
	settings := AgentSettings{Name: "Navi", Job: "Report", Harness: "fake"}
	save := func(color *string, want string) {
		t.Helper()
		settings.IconColor = color
		sess, err := r.svc.SaveAgent(r.ctx, "navi", "/work", settings, "instructions")
		if err != nil {
			t.Fatal(err)
		}
		settings.Revision = sess.Agent.Revision
		stored, _, err := r.svc.ReadAgent(r.ctx, "navi")
		if err != nil || stored.Agent.IconColor != want {
			t.Fatalf("read after save: %+v, %v; want color %q", stored, err, want)
		}
	}

	color := "#336699"
	save(&color, color)
	settings.Name = "Navigator"
	save(nil, color) // An older client edits the profile without sending a color.
	reset := ""
	save(&reset, "")
}

func TestNamedProfileRetriesAndPermanentChat(t *testing.T) {
	r := newRig(t, true)
	save := func(id, name, revision string) (*Session, error) {
		return r.svc.SaveAgent(r.ctx, id, "/work", AgentSettings{Name: name, Job: "Release coordinator", Harness: "fake", Revision: revision}, "private instructions")
	}
	sess, err := save("navi", "Navi", "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := save("navi", "Navi", "")
	if err != nil || sess.Agent.Revision != again.Agent.Revision {
		t.Fatal("creation retry did not return the same profile", err)
	}
	updated, err := save("navi", "Navigator", sess.Agent.Revision)
	if err != nil || updated.ID != sess.ID {
		t.Fatal("edit did not keep the same chat", err)
	}
	if _, err := save("navi", "Stale edit", sess.Agent.Revision); err == nil {
		t.Fatal("stale edit overwrote another device's changes")
	}
	for _, op := range []string{"session.archive", "session.delete", "session.rename"} {
		if _, err := r.cmd(sess.ID, op, nil); err == nil {
			t.Errorf("permanent chat allowed %s", op)
		}
	}
	if _, err := save(r.start(""), "Navi", ""); err == nil {
		t.Fatal("adopted an ordinary session")
	}
	sub, _, sessions, err := r.svc.Watch(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	list, err := json.Marshal(sessions)
	if err != nil || strings.Contains(string(list), "private instructions") {
		t.Fatal("list leaked the private document", err)
	}
}

func (r *fakeRuntime) MCPReconnect(_ context.Context, server string) error {
	r.record("mcp-reconnect:" + server)
	return nil
}

func (r *fakeRuntime) MCPAuthenticate(_ context.Context, server string) (*MCPSignIn, error) {
	r.record("mcp-auth:" + server)
	return &MCPSignIn{URL: "https://auth.example/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A41999%2Fcallback", Callback: true}, nil
}

// A form's defaults travel with its request, so they count towards the size of what carries it.
func TestARequestsSizeCountsItsDefaults(t *testing.T) {
	plain := &Request{Questions: []Question{{ID: "note", Text: "Note"}}}
	filled := &Request{Questions: []Question{{ID: "note", Text: "Note", Default: []string{strings.Repeat("x", 4096)}}}}
	if requestSize(filled)-requestSize(plain) < 4096 {
		t.Fatalf("a 4 KiB default added %d", requestSize(filled)-requestSize(plain))
	}
}

// task.stop names the task it stops: without one there is nothing to ask the harness.
func TestTaskStopNeedsATaskID(t *testing.T) {
	r := newRig(t, false)
	id := r.start("run it in the background")
	rt := r.untilCalls(1)
	if _, err := r.cmd(id, "task.stop", map[string]any{}); code(err) != "invalid" {
		t.Fatalf("task.stop without a taskId: %v", err)
	}
	if _, err := r.cmd(id, "task.stop", map[string]any{"taskId": "  "}); code(err) != "invalid" {
		t.Fatalf("task.stop with a blank taskId: %v", err)
	}
	r.must(r.cmd(id, "task.stop", map[string]any{"taskId": "t1"}))
	r.untilCalls(2)
	if calls := rt.Calls(); calls[len(calls)-1] != "stop:t1" {
		t.Fatalf("calls: %v", calls)
	}
}

// A write that names one session several times announces it once, after everything else it
// changed, with the state it was written in.
func TestAWriteAnnouncesItsSessionOnce(t *testing.T) {
	r := newRig(t, false)
	id := r.start("hello")
	sess, err := r.store.Session(r.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	turn := &Turn{ID: newID("trn"), SessionID: id, Ordinal: 99, Status: TurnCompleted, Trigger: "user", StartedAt: time.Now().UTC()}
	sess.Title = ptr("renamed")
	events, err := r.store.Commit(r.ctx, Write{Changes: []any{touch(sess), turn, touch(sess)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != EventTurnUpdated || events[1].Type != EventSessionUpdated {
		t.Fatalf("events: %+v", events)
	}
	var got Session
	if err := json.Unmarshal(events[1].Entity, &got); err != nil || got.Title == nil || *got.Title != "renamed" {
		t.Fatalf("announced %s (%v)", events[1].Entity, err)
	}
}

func TestChildCommandRejectsCardsOutsideTheSession(t *testing.T) {
	r := newRig(t, true)
	id := r.start("")
	other := r.start("")
	if err := r.svc.AddItem(r.ctx, other, "subagent", map[string]string{"childSessionId": "native-child"}); err != nil {
		t.Fatal(err)
	}
	items, err := r.store.Items(r.ctx, other, 0, 10)
	if err != nil || len(items) == 0 {
		t.Fatalf("child setup: %v %v", items, err)
	}
	for _, op := range []string{"subagent.send", "subagent.stop"} {
		if _, err := r.cmd(id, op, map[string]string{"itemId": items[0].ID, "text": "hello"}); code(err) != "not_found" {
			t.Fatalf("%s accepted a foreign item: %v", op, err)
		}
	}
}

func TestNamedProfileSurvivesRestart(t *testing.T) {
	r := newRig(t, false)
	personal := r.fake
	work := &fake{fork: ForkLatest}
	r.svc.AddProfile("Work", &fake{})
	args := map[string]any{"sessionId": "profile-session", "cwd": "/work", "harness": "fake", "profile": "../missing"}
	if _, err := r.cmd("", "session.start", args); code(err) != "unavailable" {
		t.Fatalf("unknown profile: %v", err)
	}
	args["profile"] = "Work"
	r.must(r.cmd("", "session.start", args))
	// A fresh service resumes the persisted session when its first message arrives.
	fresh := New(r.store, r.fake)
	fresh.AddProfile("Work", work)
	if err := fresh.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	r.svc = fresh
	r.must(r.cmd("profile-session", "turn.send", map[string]string{"messageId": "m", "text": "hello"}))
	r.fake = work
	if got := r.untilCalls(1).session.Profile; got != "Work" || personal.last() != nil {
		t.Fatalf("resumed with profile %q", got)
	}
	rt := work.last()
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-work")}
	r.reply("profile-session", rt, "hello", "native-turn", "done")
	r.must(r.cmd("profile-session", ReloadCapability, nil))
	replacement := work.last()
	if replacement == rt || personal.last() != nil || replacement.session.NativeID == nil || *replacement.session.NativeID != "native-work" {
		t.Fatal("reload did not resume the same conversation on the Work subscription")
	}
	r.must(r.cmd("profile-session", "session.fork", map[string]string{"sessionId": "profile-fork"}))
	fork, err := r.store.Session(r.ctx, "profile-fork")
	if err != nil || fork == nil || fork.Profile != "Work" {
		t.Fatalf("fork = %+v, %v", fork, err)
	}
}
