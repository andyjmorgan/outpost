//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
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
	r.must(r.commandFrom(rpc.Caller{Scopes: steerOnly, Delegated: true, Name: "Claude (MCP)"},
		Command{ID: "answer-1", SessionID: id, Op: "request.answer", Args: body(map[string]any{"requestId": got.Waiting.ID, "decision": "decline", "feedback": "not now"})}))
	r.until(id, "the session to stop waiting", func(s *Session) bool { return s.PendingRequest == nil })
	after, err := r.svc.Recent(r.ctx, id, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if asked := after.Entries[3]; after.Waiting != nil || asked.Status != "resolved" || asked.Text != "Asked permission. Run ls: ls -la\nAnswered: Deny\nWith the note: not now\n(answered through Claude (MCP), not by the person directly)" {
		t.Fatalf("an answered request: %+v, waiting %+v", asked, after.Waiting)
	}
}

// A client that cannot reach git asks the machine to make the session's worktree, and the
// session starts in it on its branch.
func TestStartOnABranchOfItsOwn(t *testing.T) {
	r := newRig(t, false)
	if _, err := r.cmd("", "session.start", map[string]any{"sessionId": "ses-none", "harness": "fake", "cwd": "/work", "worktree": map[string]any{"branch": "x"}}); code(err) != "unavailable" {
		t.Fatalf("a machine that cannot make worktrees: %v", err)
	}
	var asked []string
	r.svc.Worktree = func(_ context.Context, folder, branch, from string) (string, string, error) {
		asked = append(asked, folder+"|"+branch+"|"+from)
		if branch == "taken" {
			return "", "", errors.New("there is already a worktree there")
		}
		return "/work", "/work/.claude/worktrees/" + branch, nil
	}
	if _, err := r.cmd("", "session.start", map[string]any{"sessionId": "ses-taken", "harness": "fake", "cwd": "/work/pkg", "worktree": map[string]any{"branch": "taken"}}); code(err) != "invalid" {
		t.Fatalf("a worktree that cannot be made: %v", err)
	}
	if s, _ := r.store.Session(r.ctx, "ses-taken"); s != nil {
		t.Fatal("a session was started without its worktree")
	}
	r.must(r.cmd("", "session.start", map[string]any{"sessionId": "ses-own", "harness": "fake", "cwd": "/work/pkg", "title": "Try it",
		"worktree": map[string]any{"branch": " try-it ", "from": "main"}}))
	s, err := r.store.Session(r.ctx, "ses-own")
	if err != nil || s == nil {
		t.Fatalf("the session: %v", err)
	}
	if s.Cwd != "/work/.claude/worktrees/try-it" || s.Git == nil || s.Git.Repo != "/work" || *s.Git.Branch != "try-it" || *s.Git.Worktree != s.Cwd {
		t.Fatalf("started in %q with %+v", s.Cwd, s.Git)
	}
	if got := asked[len(asked)-1]; got != "/work/pkg|try-it|main" {
		t.Fatalf("the machine was asked for %q", got)
	}
}

// A compaction says how it went: under way, done, or not done.
func TestRecentSaysHowACompactionWent(t *testing.T) {
	for status, want := range map[string]string{
		ItemRunning:     "Compacting the conversation…",
		ItemCompleted:   "The conversation was compacted.",
		ItemFailed:      "The conversation was not compacted.",
		ItemInterrupted: "The conversation was not compacted.",
	} {
		e, ok := recentEntry(&Item{Type: "compaction", Status: status, Body: []byte(`{}`)}, false)
		if !ok || e.Kind != "notice" || e.Text != want {
			t.Errorf("%s: %+v", status, e)
		}
	}
}

func TestRecentGoal(t *testing.T) {
	e, ok := recentEntry(&Item{Type: "goal", Status: ItemCompleted, Body: []byte(`{"objective":"Ship it","status":"user_paused"}`)}, false)
	if !ok || e.Kind != "step" || e.Text != "Goal (user paused): Ship it" {
		t.Errorf("goal: %+v", e)
	}
	e, ok = recentEntry(&Item{Type: "goal_end", Status: ItemCompleted, Body: []byte(`{"end":"complete","objective":"Ship it"}`)}, false)
	if !ok || e.Kind != "notice" || e.Text != "Goal complete." {
		t.Errorf("goal_end: %+v", e)
	}
}
