package session

import (
	"encoding/json"
	"strings"
	"testing"
)

// A session read through session.recent tells what was said and, as a line each, what was done.
// It never tells a login link, what a command printed, or what the agent thought.
func TestRecentTellsWhatWasSaidAndNothingPrivate(t *testing.T) {
	r := newRig(t, false)
	id := r.start("list the files")
	rt := r.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "t1", Type: "reasoning", Status: ItemCompleted, Body: body(map[string]any{"text": "private thinking"})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "a1", Type: "assistant_message", Status: ItemCompleted, Body: body(map[string]any{"text": "I will look. " + strings.Repeat("x", 6000) + " the end"})}}
	rt.events <- AdapterEvent{Kind: EventItem, Item: &ItemUpdate{Key: "c1", Type: "command", Status: ItemRunning, Body: body(map[string]any{"command": "ls -la\nsecond line", "output": "secret output"})}}
	rt.events <- AdapterEvent{Kind: EventRequestOpened, Request: &RequestOpen{Key: "n-req-1", Kind: "command", Title: "Run ls",
		Detail:  body(map[string]any{"command": "ls -la", "input": map[string]any{"token": "do-not-tell"}}),
		Options: []Option{{Decision: "accept", Label: "Allow"}, {Decision: "decline", Label: "Deny"}}}}
	r.until(id, "the session to wait on the user", func(s *Session) bool { return s.Status == StatusWaiting })
	if err := r.svc.AddItem(r.ctx, id, "link", map[string]any{"url": "https://login.example/secret-code"}); err != nil {
		t.Fatal(err)
	}

	got, err := r.svc.Recent(r.ctx, id, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	for _, private := range []string{"secret-code", "login.example", "secret output", "private thinking", "do-not-tell", "second line"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("recent tells %q: %s", private, raw)
		}
	}
	kinds := []string{}
	for _, e := range got.Entries {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, ",") != "user,assistant,step,request" {
		t.Fatalf("entries are %v: %s", kinds, raw)
	}
	said := got.Entries[1]
	if !said.Clipped || !strings.HasPrefix(said.Text, "I will look.") || !strings.HasSuffix(said.Text, "the end") || len([]rune(said.Text)) > recentText+8 {
		t.Fatalf("a long reply keeps its start and its end: clipped %v, %d runes", said.Clipped, len([]rune(said.Text)))
	}
	if step := got.Entries[2]; step.Text != "Ran ls -la …" || step.Status != ItemRunning {
		t.Fatalf("the step: %+v", step)
	}
	if asked := got.Entries[3]; asked.Status != "pending" || asked.Text != "Asked permission. Run ls: ls -la\nNot answered yet." || asked.Detail != "" {
		t.Fatalf("what was asked: %+v", asked)
	}
	if w := got.Waiting; w == nil || w.Kind != "command" || w.Title != "Run ls" || w.Command != "ls -la" || len(w.Options) != 2 || w.AnswerBy == "" || w.Detail != "" {
		t.Fatalf("what it is waiting on: %+v", w)
	}
	if got.Session == nil || got.Session.Status != StatusWaiting {
		t.Fatalf("the session: %+v", got.Session)
	}

	// A key that may steer reads the rest: what was thought, and what the command printed. Still
	// not the login link.
	full, err := r.svc.Recent(r.ctx, id, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(full)
	for _, told := range []string{"private thinking", "secret output", "second line", "do-not-tell"} {
		if !strings.Contains(string(raw), told) {
			t.Errorf("a full read leaves out %q: %s", told, raw)
		}
	}
	for _, private := range []string{"secret-code", "login.example"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("a full read tells %q", private)
		}
	}
	if full.Entries[1].Kind != "thought" || full.Waiting.Command != "ls -la" {
		t.Fatalf("a full read: %+v, waiting %+v", full.Entries[1], full.Waiting)
	}

	// Only as many things said as asked for, counted from the newest.
	one, err := r.svc.Recent(r.ctx, id, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(one.Entries) != 3 || one.Entries[0].Kind != "assistant" || !one.HasMore {
		t.Fatalf("the last message and what followed it: %+v, more %v", one.Entries, one.HasMore)
	}
	if _, err := r.svc.Recent(r.ctx, "no-such", 0, false); code(err) != "not_found" {
		t.Fatalf("a session that is not there: %v", err)
	}

	// Once answered, the read says how.
	r.must(r.cmd(id, "request.answer", map[string]any{"requestId": got.Waiting.ID, "decision": "decline", "feedback": "not now", "via": "Claude (MCP)"}))
	r.until(id, "the session to stop waiting", func(s *Session) bool { return s.PendingRequest == nil })
	after, err := r.svc.Recent(r.ctx, id, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if asked := after.Entries[3]; after.Waiting != nil || asked.Status != "resolved" || asked.Text != "Asked permission. Run ls: ls -la\nAnswered: Deny\nWith the note: not now\n(answered through Claude (MCP), not by the person directly)" {
		t.Fatalf("an answered request: %+v, waiting %+v", asked, after.Waiting)
	}
}
