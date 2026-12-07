//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// runtimeOf waits for the harness to be opened for a session.
func (r *rig) runtimeOf(f *fake, sessionID string) *fakeRuntime {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		f.mu.Lock()
		for i := len(f.rts) - 1; i >= 0; i-- {
			if f.rts[i].session.ID == sessionID {
				defer f.mu.Unlock()
				return f.rts[i]
			}
		}
		f.mu.Unlock()
		select {
		case <-deadline:
			r.t.Fatalf("the harness was never opened for %s", sessionID)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// asked waits for the agent to be handed prompt. Its reply is played only after that: a turn
// that ends before its prompt leaves is no longer active, and the prompt is never sent.
func (r *rig) asked(rt *fakeRuntime, prompt string) {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for !slices.Contains(rt.Calls(), "start:"+prompt) {
		select {
		case <-deadline:
			r.t.Fatalf("the agent was never asked %q (calls %v)", prompt, rt.Calls())
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// reply plays a whole turn once the agent has been asked prompt: it says one thing and finishes.
func (r *rig) reply(id string, rt *fakeRuntime, prompt, nativeTurn, text string) {
	r.t.Helper()
	r.asked(rt, prompt)
	rt.events <- AdapterEvent{Kind: EventTurnStarted, NativeTurnID: nativeTurn}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a-" + nativeTurn, Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]any{"text": text})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "the turn to end", func(s *Session) bool { return s.Status == StatusIdle })
}

func (r *rig) record(id string) string {
	r.t.Helper()
	s, _ := r.store.Session(r.ctx, id)
	turns, _ := r.store.Turns(r.ctx, id)
	items, _ := r.store.Items(r.ctx, id, 0, 500)
	reqs, _ := r.store.Requests(r.ctx, id, false)
	raw, _ := json.Marshal([]any{s, turns, items, reqs})
	return string(raw)
}

func shapes(items []*Item) string {
	var out []string
	for _, it := range items {
		var b struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(it.Body, &b)
		out = append(out, it.Type+":"+it.Status+":"+b.Text)
	}
	return strings.Join(out, " | ")
}

// twoTurns is a conversation of two finished turns, the first with an approval in it. It returns
// the session and the first turn's reply.
func twoTurns(r *rig) (id string, firstReply *Item) {
	r.t.Helper()
	id = r.start("first")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-1"), Model: ptr("m-1")}
	rt.events <- AdapterEvent{Kind: EventTurnStarted, NativeTurnID: "nt-1"}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "c1", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls"})}}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-req-1", Kind: "command", Title: "Run ls", Options: []Option{{Decision: "accept", Label: "Allow"}}}}
	s := r.until(id, "the approval", func(s *Session) bool { return s.Status == StatusWaiting })
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"}))
	r.until(id, "running again", func(s *Session) bool { return s.Status == StatusRunning })
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a-nt-1", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]any{"text": "one"})}}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "the first turn to end", func(s *Session) bool { return s.Status == StatusIdle })
	r.must(r.cmd(id, "turn.send", map[string]any{"text": "second"}))
	r.reply(id, rt, "second", "nt-2", "two")
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	for _, it := range items {
		if it.Type == "assistant_message" && firstReply == nil {
			firstReply = it
		}
	}
	return id, firstReply
}

func TestAForkContinuesFromAReply(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkTurn
	src, reply := twoTurns(r)
	r.must(r.cmd(src, "session.rename", map[string]any{"title": "The original"}))
	before := r.record(src)

	args, _ := json.Marshal(map[string]any{"sessionId": "ses_fork", "fromItemId": reply.ID, "title": "  A branch  "})
	cmd := Command{ID: "fork-once", SessionID: src, Op: "session.fork", Args: args}
	first, err := r.svc.Execute(r.ctx, cmd)
	r.must(first, err)
	// The same command again is the same fork, not a second one.
	second, err := r.svc.Execute(r.ctx, cmd)
	r.must(second, err)
	if first != second {
		t.Fatalf("a retry returned sequence %d, the original %d", second, first)
	}
	if all, _ := r.store.Sessions(r.ctx); len(all) != 2 {
		t.Fatalf("%d sessions after one fork", len(all))
	}

	fork, _ := r.store.Session(r.ctx, "ses_fork")
	source, _ := r.store.Session(r.ctx, src)
	if fork == nil || *fork.Title != "A branch" || fork.TitleBy != "user" || fork.Status != StatusIdle || fork.NativeID != nil {
		t.Fatalf("the fork: %+v", fork)
	}
	if fork.Harness != source.Harness || fork.Cwd != source.Cwd || fork.Mode != source.Mode || *fork.Model != *source.Model {
		t.Fatalf("the fork does not run as the source does: %+v", fork)
	}
	f := fork.ForkedFrom
	if f == nil || f.SessionID != src || f.Title != "The original" || f.ItemID != reply.ID || f.NativeID != "native-1" || f.NativeTurnID != "nt-1" {
		t.Fatalf("forkedFrom: %+v", f)
	}

	// The first turn came over whole, under ids of its own; the second did not.
	items, _ := r.store.Items(r.ctx, "ses_fork", 0, 50)
	if got, want := shapes(items), "user_message:completed:first | command:completed: | request:completed: | assistant_message:completed:one"; got != want {
		t.Fatalf("the fork's items: %s", got)
	}
	turns, _ := r.store.Turns(r.ctx, "ses_fork")
	if len(turns) != 1 || turns[0].Status != TurnCompleted || turns[0].SessionID != "ses_fork" || turns[0].NativeID != nil {
		t.Fatalf("the fork's turns: %+v", turns)
	}
	for _, it := range items {
		if it.SessionID != "ses_fork" || it.TurnID != turns[0].ID || it.NativeID != nil || strings.Contains(before, `"`+it.ID+`"`) {
			t.Fatalf("a copied item still belongs to the source: %+v", it)
		}
	}
	reqs, _ := r.store.Requests(r.ctx, "ses_fork", false)
	if len(reqs) != 1 || reqs[0].Status != RequestResolved || reqs[0].ItemID != items[2].ID || !strings.Contains(string(items[2].Body), reqs[0].ID) {
		t.Fatalf("the fork's request: %+v", reqs)
	}
	// The source is exactly as it was.
	if after := r.record(src); after != before {
		t.Fatalf("the source changed:\n%s\n%s", before, after)
	}
	// A client opening the fork is given the conversation so far, whatever cursor it holds.
	sub, snap, _, err := r.svc.Subscribe(r.ctx, "ses_fork", first-1)
	if err != nil || snap == nil || len(snap.Items) != 4 || len(snap.Turns) != 1 || len(snap.Requests) != 1 || snap.Session.ForkedFrom == nil {
		t.Fatalf("subscribing to the fork: %+v, %v", snap, err)
	}
	sub.Close()

	// Its agent was opened for it straight away, as a fork still to be made.
	rt := r.runtimeOf(r.fake, "ses_fork")
	if rt.session.NativeID != nil || rt.session.ForkedFrom == nil || rt.session.ForkedFrom.NativeTurnID != "nt-1" {
		t.Fatalf("the fork's agent was opened with %+v", rt.session)
	}
	// It takes a message like any session, in the same process, and keeps the name it was given.
	r.must(r.cmd("ses_fork", "turn.send", map[string]any{"text": "another way"}))
	r.asked(rt, "another way")
	rt.events <- AdapterEvent{Kind: EventMeta, NativeSessionID: ptr("native-2"), Title: ptr("What the agent would call it")}
	r.reply("ses_fork", rt, "another way", "nt-9", "three")
	fork, _ = r.store.Session(r.ctx, "ses_fork")
	if *fork.NativeID != "native-2" || *fork.Title != "A branch" || fork.ForkedFrom.Inexact {
		t.Fatalf("the fork after a turn: %+v", fork)
	}
	items, _ = r.store.Items(r.ctx, "ses_fork", 0, 50)
	if got := shapes(items[4:]); got != "user_message:completed:another way | assistant_message:completed:three" {
		t.Fatalf("the fork's own turn: %s", got)
	}
	if calls := rt.Calls(); len(calls) != 1 || calls[0] != "start:another way" {
		t.Fatalf("the fork's agent was asked %v", calls)
	}
	if after := r.record(src); after != before {
		t.Fatalf("the source changed when the fork was used")
	}
}

func TestAForkIsOnlyMadeWhereTheAgentCan(t *testing.T) {
	r := newRig(t, false)
	src, reply := twoTurns(r)
	fork := func(args map[string]any) error {
		_, err := r.cmd(src, "session.fork", args)
		return err
	}
	if err := fork(map[string]any{}); code(err) != "unavailable" {
		t.Fatalf("an agent that cannot fork: %v", err)
	}
	// One that forks only its whole conversation: the latest reply, and nothing earlier.
	r.fake.fork = ForkLatest
	if err := fork(map[string]any{"fromItemId": reply.ID}); code(err) != "conflict" {
		t.Fatalf("an earlier reply: %v", err)
	}
	if err := fork(map[string]any{"fromItemId": "itm_nope"}); code(err) != "not_found" {
		t.Fatalf("a message that is not there: %v", err)
	}
	if err := fork(map[string]any{"sessionId": src}); code(err) != "conflict" {
		t.Fatalf("an id already in use: %v", err)
	}
	r.must(r.cmd(src, "session.fork", map[string]any{"sessionId": "ses_latest"}))
	latest, _ := r.store.Session(r.ctx, "ses_latest")
	items, _ := r.store.Items(r.ctx, "ses_latest", 0, 50)
	if latest.ForkedFrom.NativeTurnID != "" || *latest.Title != "first (fork)" || len(items) != 6 {
		t.Fatalf("a fork of the whole conversation: %+v with %d items", latest, len(items))
	}
	// Not while it is working: the turn it would end on has not finished.
	r.must(r.cmd(src, "turn.send", map[string]any{"text": "third"}))
	if err := fork(map[string]any{}); code(err) != "conflict" {
		t.Fatalf("a running session: %v", err)
	}
}

// A fork of a whole conversation is made when its agent is first opened. If that is after a
// restart and the source has carried on, the fork holds more than it shows, and says so.
func TestAForkMadeLateSaysSo(t *testing.T) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest
	src, _ := twoTurns(r)
	r.must(r.cmd(src, "session.fork", map[string]any{"sessionId": "ses_late"}))
	r.runtimeOf(r.fake, "ses_late") // opened in time: nothing to say
	if s, _ := r.store.Session(r.ctx, "ses_late"); s.ForkedFrom.Inexact {
		t.Fatal("a fork made at once was marked inexact")
	}
	r.must(r.cmd(src, "turn.send", map[string]any{"text": "third"}))
	r.reply(src, r.runtimeOf(r.fake, src), "third", "nt-3", "three")

	// The agent restarts: the fork's process is gone before it was ever used.
	again := &fake{fork: ForkLatest}
	svc := New(r.store, again)
	args, _ := json.Marshal(map[string]any{"text": "carry on"})
	r.must(svc.Execute(r.ctx, Command{ID: "late-send", SessionID: "ses_late", Op: "turn.send", Args: args}))
	r.runtimeOf(again, "ses_late")
	s := r.until("ses_late", "the fork to say it is inexact", func(s *Session) bool { return s.ForkedFrom.Inexact })
	items, _ := r.store.Items(r.ctx, s.ID, 0, 50)
	if last := items[len(items)-1]; last.Type != "notice" || !strings.Contains(string(last.Body), "carried on") {
		t.Fatalf("the last item: %s %s", last.Type, last.Body)
	}
}
