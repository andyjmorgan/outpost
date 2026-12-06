//go:build unix

// Uses the Unix session rig and paths from service_test.go.

package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func (f *fake) ChildRoute(*Item, Runtime) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cmp.Or(f.route, ChildDirect), nil
}

func (f *fake) ChildRelay(card *Item, text string) (string, error) {
	return "relay to " + card.ID + ": " + text, nil
}

func (r *fakeRuntime) ChildCommand(card *Item, op, route string, in TurnInput) error {
	r.record(op + ":" + route + ":" + in.Text)
	if r.owner.childHook != nil {
		r.owner.childHook()
	}
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	return r.owner.childErr
}

func reason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

// childRig is a session with one sub-agent card and its runtime open and idle.
func childRig(t *testing.T, steer bool) (*rig, string, *Item) {
	t.Helper()
	r := newRig(t, steer)
	id := r.start("work")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "agent:child", Type: "subagent", Status: ItemRunning, Body: body(map[string]any{"title": "Explore"})}}
	r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
	var card *Item
	for card == nil {
		items, err := r.store.Items(r.ctx, id, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Type == "subagent" {
				card = it
			}
		}
		if card == nil {
			r.until(id, "the card", func(*Session) bool { return true })
		}
	}
	return r, id, card
}

func (r *rig) send(session, cmdID string, args map[string]any) (int64, error) {
	raw, _ := json.Marshal(args)
	return r.svc.Execute(r.ctx, Command{ID: cmdID, SessionID: session, Op: "subagent.send", Args: raw})
}

func (r *rig) children(id string, card *Item) []*Item {
	r.t.Helper()
	items, err := r.store.Items(r.ctx, id, 0, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []*Item
	for _, it := range items {
		if it.ParentItemID != nil && *it.ParentItemID == card.ID {
			out = append(out, it)
		}
	}
	return out
}

// A send by a route the client did not offer is refused before anything happens, and the same
// id goes through once the client offers the route the agent has now.
func TestAChildSendByAnotherRouteIsRefused(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.route = ChildParent
	before := len(r.fake.last().Calls())
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "look at x"}); code(err) != "conflict" || reason(err) != "route_changed" {
		t.Fatalf("a direct send to an agent reached via its parent: %v", err)
	}
	if calls := r.fake.last().Calls(); len(calls) != before {
		t.Fatalf("a refused send reached the harness: %v", calls)
	}
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "look at x", "route": "parent"}))
}

// Text-only routes refuse images rather than drop them.
func TestATextOnlyChildRouteRefusesImages(t *testing.T) {
	for _, route := range []string{ChildMail, ChildParent} {
		r, id, card := childRig(t, true)
		r.fake.route = route
		before := len(r.fake.last().Calls())
		_, err := r.send(id, "c-"+route, map[string]any{"itemId": card.ID, "text": "see", "images": []string{"/tmp/a.png"}, "route": route})
		if code(err) != "invalid" || reason(err) != "text_only" {
			t.Fatalf("%s took an image: %v", route, err)
		}
		if calls := r.fake.last().Calls(); len(calls) != before {
			t.Fatalf("%s: a refused send reached the harness: %v", route, calls)
		}
	}
}

// A direct send goes to the runtime; a refusal records nothing, so the same id can be sent again.
func TestADirectChildSendRefusedCanBeRetried(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.childErr = errors.New("Codex said no")
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi", "images": []string{"/tmp/a.png"}}); code(err) != "conflict" {
		t.Fatalf("refusal: %v", err)
	}
	if rc, _ := r.store.GetReceipt(r.ctx, "c1"); rc != nil {
		t.Fatalf("a refused send was recorded")
	}
	r.fake.mu.Lock()
	r.fake.childErr = nil
	r.fake.mu.Unlock()
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi", "images": []string{"/tmp/a.png"}}))
	calls := r.fake.last().Calls()
	if n := strings.Count(strings.Join(calls, "\n"), "subagent.send:direct:hi"); n != 2 {
		t.Fatalf("want the refused send and its retry, got %v", calls)
	}
}

// A send whose answer never came may have arrived: it is said to be uncertain, every retry of
// the same id is refused the same way (never sent, never reported as sent), and the agent's
// conversation says so once.
func TestAnUncertainChildSendIsNeverRepeated(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.childErr = &UncertainError{Err: errors.New("no answer from Codex")}
	_, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"})
	if code(err) != "unavailable" || reason(err) != "uncertain" {
		t.Fatalf("uncertain send: %v", err)
	}
	r.fake.mu.Lock()
	r.fake.childErr = nil
	r.fake.mu.Unlock()
	for range 2 {
		if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"}); reason(err) != "uncertain" {
			t.Fatalf("a retry of an uncertain send: %v", err)
		}
	}
	// Not even by another route.
	r.fake.route = ChildParent
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi", "route": "parent"}); reason(err) != "uncertain" {
		t.Fatalf("a retry by the parent: %v", err)
	}
	if n := strings.Count(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send"); n != 1 {
		t.Fatalf("an uncertain send went again: %v", r.fake.last().Calls())
	}
	if rc, _ := r.store.GetReceipt(r.ctx, "c1"); rc != nil {
		t.Fatal("an uncertain send was recorded as done")
	}
	steps := r.children(id, card)
	if len(steps) != 1 || steps[0].Type != "notice" {
		t.Fatalf("want one notice in the agent's conversation, got %+v", steps)
	}
}

// handedOver records an attempt of command c1 as being handed over and nothing after: what a
// crash, or a commit that failed, leaves behind.
func handedOver(r *rig, id string, card *Item) {
	r.t.Helper()
	attempt := childAttempt(id, "c1")
	if _, err := r.store.Commit(r.ctx, Write{Effects: []Effect{{ID: attempt, SessionID: id, Kind: "subagent.send", Payload: body(map[string]string{"itemId": card.ID, "route": "direct"})}},
		Finish: []Finished{{ID: attempt, Status: EffectSending}}}); err != nil {
		r.t.Fatal(err)
	}
}

// After a restart, a send that was being handed over is uncertain: never sent again.
func TestARestartMidChildSendLeavesItUncertain(t *testing.T) {
	r, id, card := childRig(t, true)
	handedOver(r, id, card)
	f := &fake{steer: true}
	svc := New(r.store, f)
	t.Cleanup(func() { _ = svc.Close() })
	if err := svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.store.EffectStatus(r.ctx, childAttempt(id, "c1")); st != EffectUncertain {
		t.Fatalf("recovered attempt is %q", st)
	}
	raw, _ := json.Marshal(map[string]any{"itemId": card.ID, "text": "hi"})
	if _, err := svc.Execute(r.ctx, Command{ID: "c1", SessionID: id, Op: "subagent.send", Args: raw}); reason(err) != "uncertain" {
		t.Fatalf("a retry after the restart: %v", err)
	}
	if rt := f.last(); rt != nil && strings.Contains(strings.Join(rt.Calls(), "\n"), "subagent.send") {
		t.Fatalf("the send went again: %v", rt.Calls())
	}
	if steps := r.children(id, card); len(steps) != 1 || steps[0].Type != "notice" {
		t.Fatalf("steps: %+v", steps)
	}
}

// An attempt left handed over without a restart (its outcome failed to commit) is uncertain too.
func TestAnUnsettledChildSendIsNotSentAgain(t *testing.T) {
	r, id, card := childRig(t, true)
	handedOver(r, id, card)
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"}); reason(err) != "uncertain" {
		t.Fatalf("retry of an unsettled send: %v", err)
	}
	if strings.Contains(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send") {
		t.Fatalf("the send went again: %v", r.fake.last().Calls())
	}
}

// A caller that goes away while the harness has the message does not stop it being recorded.
func TestAChildSendIsRecordedAfterTheCallerLeaves(t *testing.T) {
	r, id, card := childRig(t, true)
	ctx, cancel := context.WithCancel(r.ctx)
	r.fake.childHook = cancel
	raw, _ := json.Marshal(map[string]any{"itemId": card.ID, "text": "hi"})
	if _, err := r.svc.Execute(ctx, Command{ID: "c1", SessionID: id, Op: "subagent.send", Args: raw}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if rc, _ := r.store.GetReceipt(r.ctx, "c1"); rc == nil {
		t.Fatal("no receipt")
	}
	if st, _ := r.store.EffectStatus(r.ctx, childAttempt(id, "c1")); st != EffectDone {
		t.Fatalf("attempt is %q", st)
	}
}

// A runtime that finds the agent takes another route refuses before sending; the client is told
// to look again, and the same id can go once it does.
func TestARouteFoundChangedByTheRuntimeCanBeRetried(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.childErr = fmt.Errorf("restored: %w", ErrRouteChanged)
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"}); reason(err) != "route_changed" {
		t.Fatalf("refusal: %v", err)
	}
	r.fake.mu.Lock()
	r.fake.childErr, r.fake.route = nil, ChildParent
	r.fake.mu.Unlock()
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi", "route": "parent"}))
}

// Mail goes to the runtime and is drawn in the agent's conversation as left for it.
func TestMailToAChildIsDrawnInItsConversation(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.route = ChildMail
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "also check y", "route": "mail"}))
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "also check y", "route": "mail"}))
	if n := strings.Count(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send:mail:also check y"); n != 1 {
		t.Fatalf("calls: %v", r.fake.last().Calls())
	}
	steps := r.children(id, card)
	if len(steps) != 1 || steps[0].Type != "user_message" || !strings.Contains(string(steps[0].Body), `"intent":"mail"`) {
		t.Fatalf("steps: %+v", steps)
	}
}

// Via the parent, a send is an ordinary message of the parent session: steered into its turn
// while it works, tied to the agent's card, and sent once however often it is retried.
func TestAChildSendViaTheParentSteersItsTurn(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.route = ChildParent
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "use the v2 API", "route": "parent"}))
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "use the v2 API", "route": "parent"}))
	rt := r.untilCalls(2)
	want := "steer:relay to " + card.ID + ": use the v2 API"
	if calls := rt.Calls(); calls[1] != want || len(calls) != 2 {
		t.Fatalf("calls: %v", calls)
	}
	msg, err := r.store.Item(r.ctx, "c1")
	if err != nil || msg == nil || msg.ParentItemID != nil || !strings.Contains(string(msg.Body), `"childItemId":"`+card.ID+`"`) {
		t.Fatalf("the parent's message: %+v %v", msg, err)
	}
}

// A parent that cannot take it now gets it next, in a queued turn of its own; one with nothing
// running starts a turn for it.
func TestAChildSendViaABusyOrIdleParent(t *testing.T) {
	r, id, card := childRig(t, false)
	r.fake.route = ChildParent
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "stop at three", "route": "parent"}))
	msg, _ := r.store.Item(r.ctx, "c1")
	if msg == nil || !strings.Contains(string(msg.Body), `"intent":"queued"`) {
		t.Fatalf("not queued behind the running turn: %+v", msg)
	}
	rt := r.fake.last()
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	rt = r.untilCalls(2)
	if got := rt.Calls()[1]; got != "start:relay to "+card.ID+": stop at three" {
		t.Fatalf("the queued relay went as %q", got)
	}
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	r.until(id, "idle", func(s *Session) bool { return s.Status == StatusIdle })
	r.must(r.send(id, "c2", map[string]any{"itemId": card.ID, "text": "and four", "route": "parent"}))
	rt = r.untilCalls(3)
	if got := rt.Calls()[2]; got != "start:relay to "+card.ID+": and four" {
		t.Fatalf("an idle parent got %q", got)
	}
}

// A command id is the client's: one that names an existing item (the card it is sent to, or an
// item of another session) never overwrites it, and the mail is drawn under an id of its own.
func TestMailNeverOverwritesAnItemNamedByItsCommandID(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.route = ChildMail
	other := r.start("")
	if err := r.svc.AddItem(r.ctx, other, "notice", map[string]string{"text": "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	foreign, err := r.store.Items(r.ctx, other, 0, 10)
	if err != nil || len(foreign) == 0 {
		t.Fatalf("other session: %v %v", foreign, err)
	}
	for _, cmdID := range []string{card.ID, foreign[len(foreign)-1].ID} {
		r.must(r.send(id, cmdID, map[string]any{"itemId": card.ID, "text": "check " + cmdID, "route": "mail"}))
	}
	if got, _ := r.store.Item(r.ctx, card.ID); got == nil || got.Type != "subagent" || got.SessionID != id {
		t.Fatalf("the card was overwritten: %+v", got)
	}
	if got, _ := r.store.Item(r.ctx, foreign[len(foreign)-1].ID); got == nil || got.SessionID != other || got.Type != "notice" {
		t.Fatalf("another session's item was overwritten: %+v", got)
	}
	steps := r.children(id, card)
	if len(steps) != 2 || steps[0].ID == card.ID || steps[1].ID == foreign[len(foreign)-1].ID {
		t.Fatalf("mail steps: %+v", steps)
	}
}

// The same client id in another session is another command: an attempt left in one session
// does not hold up, or answer for, a send in another.
func TestAChildSendAttemptBelongsToItsSession(t *testing.T) {
	r, id, card := childRig(t, true)
	handedOver(r, id, card)
	other := r.start("work")
	if err := r.svc.AddItem(r.ctx, other, "subagent", map[string]any{"title": "Other"}); err != nil {
		t.Fatal(err)
	}
	items, _ := r.store.Items(r.ctx, other, 0, 20)
	var otherCard *Item
	for _, it := range items {
		if it.Type == "subagent" {
			otherCard = it
		}
	}
	r.must(r.send(other, "c1", map[string]any{"itemId": otherCard.ID, "text": "elsewhere"}))
	if !strings.Contains(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send:direct:elsewhere") {
		t.Fatalf("the other session's send did not go: %v", r.fake.last().Calls())
	}
	// This session's attempt is untouched, and the id, now another session's command, is refused.
	if st, _ := r.store.EffectStatus(r.ctx, childAttempt(id, "c1")); st != EffectSending {
		t.Fatalf("this session's attempt is %q", st)
	}
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"}); code(err) != "conflict" {
		t.Fatalf("the id reused here: %v", err)
	}
}

func TestAChildSendUsesItsSubscriptionProfile(t *testing.T) {
	r := newRig(t, true)
	personal := r.fake
	work := &fake{steer: true, route: ChildParent}
	r.svc.AddProfile("Work", work)
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": "profile-child", "cwd": "/work", "harness": "fake", "profile": "Work"}))
	if err := r.svc.AddItem(r.ctx, "profile-child", "subagent", map[string]string{"title": "Explore"}); err != nil {
		t.Fatal(err)
	}
	items, err := r.store.Items(r.ctx, "profile-child", 0, 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("child card: %v %v", items, err)
	}
	r.must(r.send("profile-child", "profile-send", map[string]any{"itemId": items[0].ID, "text": "check this", "route": "parent"}))
	r.fake = work
	if calls := r.untilCalls(1).Calls(); calls[0] != "start:relay to "+items[0].ID+": check this" || personal.last() != nil {
		t.Fatalf("relay used the wrong subscription: %v", calls)
	}
}

func TestAChildSendChecksAttachmentPathsBeforeDispatch(t *testing.T) {
	r, id, card := childRig(t, true)
	r.svc.Attachment = func(string) error { return errf("forbidden", "protected image") }
	before := len(r.fake.last().Calls())
	if _, err := r.send(id, "protected-image", map[string]any{"itemId": card.ID, "text": "look", "images": []string{"/protected/image.png"}}); code(err) != "forbidden" {
		t.Fatalf("protected attachment: %v", err)
	}
	if calls := r.fake.last().Calls(); len(calls) != before {
		t.Fatalf("a protected attachment reached the child: %v", calls)
	}
}

// ask opens a question answered by a message: from the sub-agent's card when child, else from
// the parent.
func (r *rig) ask(id, key string, child bool) *Request {
	r.t.Helper()
	open := &RequestOpen{Key: key, Kind: "question", Answer: AnswerMessage, Questions: []Question{{ID: "q", Text: key + "?"}}}
	if child {
		open.ParentKey = "agent:child"
	}
	if err := r.svc.apply(r.ctx, id, r.fake.last(), AdapterEvent{Kind: EventRequestOpened, Request: open}); err != nil {
		r.t.Fatal(err)
	}
	req, err := r.store.RequestByNative(r.ctx, id, key)
	if err != nil || req == nil {
		r.t.Fatalf("%s: %v", key, err)
	}
	return req
}

func (r *rig) answer(id, cmdID string, req *Request, ctx context.Context) (int64, error) {
	raw, _ := json.Marshal(map[string]any{"requestId": req.ID, "decision": "accept", "answers": map[string][]string{"q": {"Yes"}}})
	return r.svc.Execute(ctx, Command{ID: cmdID, SessionID: id, Op: "request.answer", Args: raw})
}

func (r *rig) pending(req *Request) bool {
	r.t.Helper()
	got, err := r.store.Request(r.ctx, req.ID)
	if err != nil || got == nil {
		r.t.Fatalf("request: %+v %v", got, err)
	}
	return got.Status == RequestPending
}

// A message to the parent would be taken as the answer to a question the parent parked, so a
// relay waits for that question to be answered or dismissed: refused, nothing sent, the
// question still open; a question of the agent's own is no bar.
func TestARelayWaitsForTheParentsOwnQuestion(t *testing.T) {
	r, id, card := childRig(t, true)
	r.fake.route = ChildParent
	r.ask(id, "child-asks", true)
	parent := r.ask(id, "parent-asks", false)
	before := len(r.fake.last().Calls())
	if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "use v2", "route": "parent"}); code(err) != "conflict" || reason(err) != "parent_question" {
		t.Fatalf("a relay past the parent's question: %v", err)
	}
	if calls := r.fake.last().Calls(); len(calls) != before {
		t.Fatalf("a refused relay reached the harness: %v", calls)
	}
	if !r.pending(parent) {
		t.Fatal("the relay answered the parent's question")
	}
	if rc, _ := r.store.GetReceipt(r.ctx, "c1"); rc != nil {
		t.Fatal("a refused relay was recorded")
	}
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": parent.ID, "decision": "decline"}))
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "use v2", "route": "parent"}))
}

// A complete session's agents are messaged after reopening it, never by reopening it quietly.
func TestAChildOfACompleteSessionIsNotMessaged(t *testing.T) {
	for _, route := range []string{ChildDirect, ChildParent} {
		r, id, card := childRig(t, true)
		r.fake.route = route
		r.must(r.cmd(id, "session.archive", nil))
		if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi", "route": route}); code(err) != "conflict" || reason(err) != "complete" {
			t.Fatalf("%s: a send to a complete session: %v", route, err)
		}
		if s, _ := r.store.Session(r.ctx, id); s.ArchivedAt == nil {
			t.Fatalf("%s: the send reopened the session", route)
		}
		r.fake.mu.Lock()
		rts := append([]*fakeRuntime(nil), r.fake.rts...)
		r.fake.mu.Unlock()
		for _, rt := range rts {
			if calls := strings.Join(rt.Calls(), "\n"); strings.Contains(calls, "subagent.send") || strings.Contains(calls, "relay") {
				t.Fatalf("%s: reached the harness: %v", route, calls)
			}
		}
	}
}

// An answer to a sub-agent's question goes to that agent, directly or by its mailbox, and the
// question is settled with the attempt, once however often the answer is retried.
func TestAChildsQuestionIsAnsweredByItsRoute(t *testing.T) {
	for _, route := range []string{ChildDirect, ChildMail} {
		r, id, _ := childRig(t, true)
		r.fake.route = route
		req := r.ask(id, "child-asks", true)
		r.must(r.answer(id, "a1", req, r.ctx))
		r.must(r.answer(id, "a1", req, r.ctx))
		if r.pending(req) {
			t.Fatalf("%s: the question is still open", route)
		}
		if st, _ := r.store.EffectStatus(r.ctx, childAttempt(id, "answer_"+req.ID)); st != EffectDone {
			t.Fatalf("%s: attempt is %q", route, st)
		}
		if n := strings.Count(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send:"+route+":child-asks? Yes"); n != 1 {
			t.Fatalf("%s: calls %v", route, r.fake.last().Calls())
		}
		// Another command id is the same answer: the question is already answered.
		if _, err := r.answer(id, "a2", req, r.ctx); code(err) != "conflict" {
			t.Fatalf("%s: a second answer: %v", route, err)
		}
	}
}

// A refused answer leaves the question open, to be answered again.
func TestARefusedChildAnswerLeavesTheQuestionOpen(t *testing.T) {
	r, id, _ := childRig(t, true)
	req := r.ask(id, "child-asks", true)
	r.fake.childErr = errors.New("Codex said no")
	if _, err := r.answer(id, "a1", req, r.ctx); code(err) != "conflict" {
		t.Fatalf("refusal: %v", err)
	}
	if !r.pending(req) {
		t.Fatal("a refused answer settled the question")
	}
	r.fake.mu.Lock()
	r.fake.childErr = nil
	r.fake.mu.Unlock()
	r.must(r.answer(id, "a2", req, r.ctx))
	if r.pending(req) {
		t.Fatal("the retry did not settle the question")
	}
}

// An agent that can only be reached through its parent now is not answered by charging the
// parent a turn: refused, pointing at Send via parent, the question left open.
func TestAChildReachedOnlyViaItsParentIsNotAnsweredHere(t *testing.T) {
	r, id, _ := childRig(t, true)
	r.fake.route = ChildParent
	req := r.ask(id, "child-asks", true)
	before := len(r.fake.last().Calls())
	if _, err := r.answer(id, "a1", req, r.ctx); code(err) != "conflict" || reason(err) != "parent_only" {
		t.Fatalf("answer via parent: %v", err)
	}
	if calls := r.fake.last().Calls(); len(calls) != before {
		t.Fatalf("reached the harness: %v", calls)
	}
	if !r.pending(req) {
		t.Fatal("the question was settled")
	}
}

// An answer whose delivery is uncertain is never sent again, not under another command id.
func TestAnUncertainChildAnswerIsNeverRepeated(t *testing.T) {
	r, id, _ := childRig(t, true)
	req := r.ask(id, "child-asks", true)
	r.fake.childErr = &UncertainError{Err: errors.New("no answer from Codex")}
	if _, err := r.answer(id, "a1", req, r.ctx); reason(err) != "uncertain" {
		t.Fatalf("uncertain answer: %v", err)
	}
	r.fake.mu.Lock()
	r.fake.childErr = nil
	r.fake.mu.Unlock()
	for _, cmdID := range []string{"a1", "a2"} {
		if _, err := r.answer(id, cmdID, req, r.ctx); reason(err) != "uncertain" {
			t.Fatalf("retry %s: %v", cmdID, err)
		}
	}
	if n := strings.Count(strings.Join(r.fake.last().Calls(), "\n"), "subagent.send"); n != 1 {
		t.Fatalf("the answer went again: %v", r.fake.last().Calls())
	}
}

// A caller that goes away while the agent has the answer does not stop it being recorded.
func TestAChildAnswerIsRecordedAfterTheCallerLeaves(t *testing.T) {
	r, id, _ := childRig(t, true)
	req := r.ask(id, "child-asks", true)
	ctx, cancel := context.WithCancel(r.ctx)
	r.fake.childHook = cancel
	if _, err := r.answer(id, "a1", req, ctx); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if r.pending(req) {
		t.Fatal("the question is still open")
	}
	if rc, _ := r.store.GetReceipt(r.ctx, "a1"); rc == nil {
		t.Fatal("no receipt")
	}
}

func TestAQueuedRelayDoesNotAnswerALaterParentQuestion(t *testing.T) {
	r, id, card := childRig(t, false)
	r.fake.route = ChildParent
	r.must(r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "use v2", "route": "parent"}))
	req := r.ask(id, "parent-asks-later", false)
	rt := r.fake.last()
	if err := r.svc.apply(r.ctx, id, rt, AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}); err != nil {
		t.Fatal(err)
	}
	r.untilCalls(2)
	if !r.pending(req) {
		t.Fatal("the queued relay answered the parent's later question")
	}
}

func TestCompletionRetainsUnsettledChildSendsForTheRetryWindow(t *testing.T) {
	for _, recovery := range []bool{false, true} {
		t.Run(fmt.Sprint("recovery=", recovery), func(t *testing.T) {
			r, id, card := childRig(t, true)
			handedOver(r, id, card)
			if recovery {
				sess, err := r.store.Session(r.ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				now := time.Now().UTC()
				sess.ArchivedAt = &now
				if _, err := r.store.Commit(r.ctx, Write{Changes: []any{sess}}); err != nil {
					t.Fatal(err)
				}
				svc := New(r.store, &fake{})
				t.Cleanup(func() { _ = svc.Close() })
				if err := svc.Recover(r.ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				r.must(r.cmd(id, "session.archive", nil))
			}
			if err := r.store.Prune(r.ctx, retention, time.Now().Add(25*time.Hour)); err != nil {
				t.Fatal(err)
			}
			if status, err := r.store.EffectStatus(r.ctx, childAttempt(id, "c1")); err != nil || status != EffectUncertain {
				t.Fatalf("unfinished attempt after completion and pruning: %q, %v", status, err)
			}
			if steps := r.children(id, card); len(steps) != 1 || steps[0].Type != "notice" {
				t.Fatalf("missing uncertainty notice: %+v", steps)
			}
			r.must(r.cmd(id, "session.archive", map[string]any{"archived": false}))
			if _, err := r.send(id, "c1", map[string]any{"itemId": card.ID, "text": "hi"}); reason(err) != "uncertain" {
				t.Fatalf("retry after reopening: %v", err)
			}
		})
	}
}
