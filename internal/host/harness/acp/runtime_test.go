//go:build unix

// They drive a stand-in agent that is a script (testdata), so they need a Unix system.

package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// fake is a flavour for the stand-in agent and its made-up _fake/ extensions. With plain set
// it uses none of them, as an agent with no extensions would: what it is asked is Standard's
// to answer.
type fake struct {
	Standard
	plain bool
	home  string
	// applying, when set, runs inside Apply: what the agent does while choices are applied.
	applying func(*Runtime)
}

func (f *fake) Command(ctx context.Context, _ session.Session) (*exec.Cmd, error) {
	path, err := filepath.Abs("testdata/fakeagent/agent")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path)
	cmd.Env = []string{"PATH=/bin:/usr/bin", "HOME=" + f.home}
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func (f *fake) Open(ctx context.Context, rt *Runtime, s session.Session) (Setup, error) {
	var result Setup
	if err := rt.Initialize(ctx, nil); err != nil {
		return result, err
	}
	servers, configured := MCPServers(s)
	err := rt.Call(ctx, "session/new", Object{"cwd": s.Cwd, "mcpServers": servers}, &result)
	result.Servers = configured
	return result, err
}

func (f *fake) Apply(_ context.Context, rt *Runtime, _ session.Config) error {
	if f.applying != nil {
		f.applying(rt)
	}
	return nil
}

// Steer with a request of the agent's own, not a second prompt.
func (f *fake) Steer(rt *Runtime, in session.TurnInput, blocks []Object) error {
	if f.plain {
		return f.Standard.Steer(rt, in, blocks)
	}
	var err error
	rt.Do(func(s *State) { err = s.Steerable(in) })
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rt.Call(ctx, "_fake/interject", Object{"sessionId": rt.SessionID(), "text": in.Text}, nil)
}

func (f *fake) Request(s *State, id json.RawMessage, method string, params json.RawMessage) bool {
	if f.plain || method != "_fake/ask" {
		return f.Standard.Request(s, id, method, params)
	}
	var p struct{ Question string }
	_ = json.Unmarshal(params, &p)
	s.OpenRequest(id, &session.RequestOpen{Kind: "question", Title: p.Question, Answer: session.AnswerLive}, func(a session.Answer) (Object, error) {
		if a.Decision != "accept" {
			return nil, errors.New("the fake agent only takes an answer")
		}
		return Object{"outcome": "accepted", "answer": a.Feedback}, nil
	}, Object{"outcome": "cancelled"})
	return true
}

func (f *fake) Notification(s *State, method string, params json.RawMessage) bool {
	if f.plain {
		return f.Standard.Notification(s, method, params)
	}
	switch method {
	case "_fake/wake_started":
		s.BeginTurn()
	case "_fake/wake_ended":
		var p struct{ OutputTokens int64 }
		_ = json.Unmarshal(params, &p)
		s.EndTurn(session.TurnCompleted, nil, &session.Usage{Output: p.OutputTokens})
	default:
		return false
	}
	return true
}

// The notification's own _meta comes with an update: here it says how the update is to be read.
func (f *fake) Update(s *State, update, meta json.RawMessage) bool {
	var m struct{ Hidden bool }
	return !f.plain && json.Unmarshal(meta, &m) == nil && m.Hidden
}

func (f *fake) ForeignUpdate(s *State, sessionID string, update json.RawMessage) bool {
	if f.plain {
		return f.Standard.ForeignUpdate(s, sessionID, update)
	}
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: "from-" + sessionID, ParentKey: s.SessionID(), Type: "subagent", Status: session.ItemRunning, Body: update}})
	return true
}

func (f *fake) ToolCall(s *State, id string, t *Tool, update json.RawMessage) bool {
	var u struct {
		Meta map[string]string `json:"_meta"`
	}
	if f.plain || json.Unmarshal(update, &u) != nil || u.Meta["fake/tool"] != "search" {
		return f.Standard.ToolCall(s, id, t, update)
	}
	// t carries what earlier updates said: this one has no title.
	s.Send(session.AdapterEvent{Kind: session.EventItem, Item: &session.ItemUpdate{Key: id, Type: "web_search", Status: t.Status, Body: json.RawMessage(`{"title":"` + t.Title + `"}`)}})
	return true
}

func (f *fake) TurnEnding(_ *State, t *Turn) {
	var r struct {
		Meta map[string]int64 `json:"_meta"`
	}
	if !f.plain && json.Unmarshal(t.Result, &r) == nil && r.Meta["fake/tokens"] > 0 {
		t.Usage = &session.Usage{Input: r.Meta["fake/tokens"]}
	}
}

func connect(t *testing.T, f *fake, cfg Config) *Runtime {
	t.Helper()
	f.home = testdir.New(t)
	cfg.Name, cfg.CLI = "Fake", "Fake CLI"
	rt, err := Open(t.Context(), cfg, f, session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	harnesstest.CloseAfter(t, rt)
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil || *e.NativeSessionID != "native" || e.Model == nil || *e.Model != "fixture" {
		t.Fatalf("missing identity: %+v", e)
	}
	return rt
}

func TestExtensionRequestAnswered(t *testing.T) {
	rt := connect(t, &fake{}, Config{})
	ask := func() *session.RequestOpen {
		t.Helper()
		if err := rt.StartTurn(session.TurnInput{Text: "ask"}); err != nil {
			t.Fatal(err)
		}
		if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnStarted {
			t.Fatal(e)
		}
		for {
			e := harnesstest.Next(t, rt)
			if e.Kind == session.EventRequestOpened {
				return e.Request
			}
			// The text streamed before the request is closed before the request is shown.
			if e.Item == nil || e.Item.Type != "assistant_message" {
				t.Fatalf("lost the request: %+v", e)
			}
		}
	}
	req := ask()
	if req.Kind != "question" || req.Title != "Which colour?" || req.Key != `"x1"` {
		t.Fatalf("bad request: %+v", req)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "decline"}); err == nil {
		t.Fatal("an answer the flavour refused was sent")
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept", Feedback: "blue"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept", Feedback: "red"}); err == nil {
		t.Fatal("answered twice")
	}
	events := harnesstest.Rest(t, rt, false)
	if end := events[len(events)-1]; end.Status != session.TurnCompleted || harnesstest.Said(events) != `answer {"answer": "blue", "outcome": "accepted"}` {
		t.Fatalf("answer did not reach the agent: %+v %q", end, harnesstest.Said(events))
	}

	// An interrupt withdraws the request with the flavour's own cancelled result. The stand-in
	// ends the turn only once it has read exactly that.
	req = ask()
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventRequestClosed || e.RequestKey != req.Key || e.Outcome != session.RequestCancelled {
		t.Fatalf("request not withdrawn: %+v", e)
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnEnded || e.Status != session.TurnInterrupted {
		t.Fatalf("interrupt: %+v", e)
	}
}

// A permission request is shown with what the call it is for has said, in the request or in an
// earlier tool_call, and takes only the answers the agent offered.
func TestPermissionRequests(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }})
	opened := func(e session.AdapterEvent) bool { return e.Kind == session.EventRequestOpened }

	// The request names only the call: the command is from the tool_call before it. "For this
	// session" is the agent's allow_always option.
	if err := rt.StartTurn(session.TurnInput{Text: "ask-cmd"}); err != nil {
		t.Fatal(err)
	}
	req := harnesstest.Until(t, rt, opened).Request
	if req.Kind != "command" || req.Title != "Run tests" || !strings.Contains(string(req.Detail), "go test ./...") {
		t.Fatalf("bad command request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err != nil {
		t.Fatal(err)
	}
	if got := harnesstest.Said(harnesstest.Rest(t, rt, false)); got != "perm:p1:allow-always" {
		t.Fatalf("missing permission outcome: %s", got)
	}

	// A file change the agent did not offer to allow for the session. "Deny and stop" withdraws
	// the request and stops the turn.
	if err := rt.StartTurn(session.TurnInput{Text: "ask-edit"}); err != nil {
		t.Fatal(err)
	}
	req = harnesstest.Until(t, rt, opened).Request
	if req.Kind != "file_change" || !strings.Contains(string(req.Detail), "README.md") {
		t.Fatalf("bad file_change request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err == nil {
		t.Fatal("accepted unoffered accept_session option")
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "cancel"}); err != nil {
		t.Fatal(err)
	}
	if events := harnesstest.Rest(t, rt, false); events[len(events)-1].Status != session.TurnInterrupted {
		t.Fatalf("cancel ended with %v, want interrupted", events[len(events)-1].Status)
	}
}

func TestForeignSessionUpdate(t *testing.T) {
	rt := connect(t, &fake{}, Config{OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }})
	events := harnesstest.Turn(t, rt, "child")
	var child *session.ItemUpdate
	for _, e := range events {
		if e.Item != nil && e.Item.Type == "subagent" {
			child = e.Item
		}
	}
	if child == nil || child.Key != "from-child" || child.ParentKey != "native" || !strings.Contains(string(child.Body), "from the child") {
		t.Fatalf("the flavour was not given the other session's update: %+v", child)
	}
	if got := harnesstest.Said(events); got != "parent" {
		t.Fatalf("another session's text entered this one: %q", got)
	}
}

func TestFlavourOpensAndEndsTurn(t *testing.T) {
	rt := connect(t, &fake{}, Config{})
	if end := harnesstest.Turn(t, rt, "wake"); end[len(end)-1].Usage.Input != 17 {
		t.Fatalf("prompted turn: %+v", end)
	}
	// The agent now starts a turn by itself. No prompt is out, so no reply will end it.
	events := harnesstest.Rest(t, rt, true)
	end := events[len(events)-1]
	if harnesstest.Said(events) != "woke" || end.Status != session.TurnCompleted || end.Usage == nil || end.Usage.Output != 3 {
		t.Fatalf("wake turn: %q %+v", harnesstest.Said(events), end)
	}
	// Both turns count: a steer chosen for the first of them has missed its turn.
	var missed *session.TurnEndedError
	if err := rt.Steer(session.TurnInput{Text: "late", TurnsEnded: 2}); !errors.As(err, &missed) {
		t.Fatalf("steer with no turn open: %v", err)
	}
	if events := harnesstest.Turn(t, rt, "plain"); harnesstest.Said(events) != "done" {
		t.Fatalf("turn after a wake turn: %q", harnesstest.Said(events))
	}
	rt.Do(func(s *State) {
		if s.Active() || rt.ended != 3 {
			t.Errorf("active=%v ended=%d", s.Active(), rt.ended)
		}
		// With no turn of the flavour's open there is nothing for it to end.
		s.EndTurn(session.TurnFailed, nil, nil)
		if rt.ended != 3 {
			t.Error("EndTurn ended a turn that was not open")
		}
	})
}

func TestAgentTurnOpenedWhileApplying(t *testing.T) {
	f := &fake{}
	rt := connect(t, f, Config{})
	f.applying = func(rt *Runtime) { rt.Do(func(s *State) { s.BeginTurn() }) }
	// The agent's own turn opened first: the prompt must not start a second one over it.
	if err := rt.StartTurn(session.TurnInput{Text: "plain"}); err == nil || !strings.Contains(err.Error(), "running a turn") {
		t.Fatalf("prompt sent into the agent's turn: %v", err)
	}
	f.applying = nil
	rt.Do(func(s *State) { s.EndTurn(session.TurnCompleted, nil, nil) })
	if events := harnesstest.Rest(t, rt, true); len(events) != 1 {
		t.Fatalf("the agent's turn: %+v", events)
	}
}

func TestSteeredFailureOutlastsEndTurn(t *testing.T) {
	rt := connect(t, &fake{}, Config{})
	rt.Do(func(s *State) {
		s.BeginTurn()
		// A prompt steered into the turn has failed; the flavour then ends the turn as usual.
		rt.turnStatus, rt.failure = session.TurnFailed, &session.Failure{Class: "provider", Message: "steered prompt failed"}
		s.EndTurn(session.TurnCompleted, nil, nil)
	})
	events := harnesstest.Rest(t, rt, true)
	if end := events[len(events)-1]; end.Status != session.TurnFailed || end.Failure == nil || end.Failure.Message != "steered prompt failed" {
		t.Fatalf("the failure was lost: %+v", end)
	}
}

// The standard way to steer is a second session/prompt while the first is running. The agent
// may answer the first before it has done with the second: the turn is one turn until every
// prompt has its reply. What the agent asks with a form in between is a request.
func TestOverlappingSteerAndAnswer(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }})
	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnStarted {
		t.Fatal(e)
	}
	if e := harnesstest.Next(t, rt); e.Item == nil || e.Item.Key != "t1" {
		t.Fatal(e)
	}
	if err := rt.Steer(session.TurnInput{Text: "steer"}); err != nil {
		t.Fatal(err)
	}
	// The stand-in replies end_turn to the original before opening the question.
	e := harnesstest.Next(t, rt)
	if e.Request == nil || len(e.Request.Questions) != 1 {
		t.Fatalf("early turn end or lost question: %+v", e)
	}
	if err := rt.Answer(e.Request.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"word": {"blue"}}}); err != nil {
		t.Fatal(err)
	}
	var text, tool bool
	for {
		e = harnesstest.Next(t, rt)
		if e.Kind == session.EventTurnStarted {
			t.Fatal("steer opened a second turn")
		}
		if e.Item != nil && e.Item.Status == session.ItemCompleted {
			text = text || e.Item.Type == "assistant_message" && strings.Contains(string(e.Item.Body), "steered blue")
			tool = tool || e.Item.Type == "tool" && e.Item.Key == "t1" && strings.Contains(string(e.Item.Body), "checkpoint")
		}
		if e.Kind == session.EventTurnEnded {
			break
		}
	}
	if e.Status != session.TurnCompleted || e.Usage == nil || e.Usage.Input != 17 || !tool || !text {
		t.Fatalf("bad aggregate turn: %+v, tool=%v text=%v", e, tool, text)
	}
	var missed *session.TurnEndedError
	if err := rt.Steer(session.TurnInput{Text: "late"}); !errors.As(err, &missed) {
		t.Fatalf("late steer: %v", err)
	}
	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Steer(session.TurnInput{Text: "old turn", TurnsEnded: 0}); !errors.As(err, &missed) {
		t.Fatal("stale steer entered new turn")
	}
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if events := harnesstest.Rest(t, rt, true); events[len(events)-1].Status != session.TurnInterrupted {
		t.Fatal(events[len(events)-1])
	}
}

func TestFlavourSteerToolAndTurnEnd(t *testing.T) {
	rt := connect(t, &fake{}, Config{})
	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Steer(session.TurnInput{Text: "more"}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, true)
	if harnesstest.Said(events) != "interjected more" || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("steer: %q %+v", harnesstest.Said(events), events[len(events)-1])
	}
	var missed *session.TurnEndedError
	if err := rt.Steer(session.TurnInput{Text: "late", TurnsEnded: 1}); !errors.As(err, &missed) {
		t.Fatalf("late steer: %v", err)
	}

	events = harnesstest.Turn(t, rt, "tool")
	types := map[string]string{}
	for _, e := range events {
		if e.Item != nil && e.Item.Status == session.ItemCompleted {
			types[e.Item.Key] = e.Item.Type + " " + string(e.Item.Body)
		}
	}
	if types["s1"] != `web_search {"title":"search"}` || !strings.HasPrefix(types["s2"], "tool ") {
		t.Fatalf("tool mapping: %v", types)
	}
	if end := events[len(events)-1]; end.Usage == nil || end.Usage.Input != 99 {
		t.Fatalf("the flavour's reading of the prompt reply was lost: %+v", end)
	}
}

func TestPlanUpdateIsOnePlanItem(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }})
	var keys []string
	for range 2 {
		events := harnesstest.Turn(t, rt, "plan")
		if len(events) != 3 || events[0].Item == nil || events[0].Item.Status != session.ItemRunning || events[0].Item.Key != events[1].Item.Key {
			t.Fatalf("plan: %+v", events)
		}
		// The second list replaces the first in the same item, which is done when every step is.
		want := `plan completed {"steps":[{"status":"completed","text":"Read the code"},{"status":"completed","text":"Fix the bug"}]}`
		if _, got := harnesstest.Items(events); len(got) != 1 || got[events[0].Item.Key] != want {
			t.Fatalf("plan: %v", got)
		}
		keys = append(keys, events[0].Item.Key)
	}
	if keys[0] == keys[1] {
		t.Fatal("a later turn's plan overwrote an earlier one's")
	}
}

func TestDiffContentIsFileChange(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{})
	events := harnesstest.Turn(t, rt, "edit")
	if first := events[0].Item; first == nil || first.Type != "file_change" || first.Status != session.ItemRunning {
		t.Fatalf("a call is a file change from the first diff it shows: %+v", events[0])
	}
	_, got := harnesstest.Items(events)
	hunk := `@@ -3,7 +3,7 @@\n line 3\n line 4\n line 5\n-line 6\n+line six\n line 7\n line 8\n line 9\n`
	for key, want := range map[string]string{
		"e1": `file_change completed {"changes":[{"diff":"` + hunk + `","kind":"update","path":"/repo/calc.py"}]}`,
		// A file that did not exist is sent whole, as a client draws an added file.
		"e2": `file_change completed {"changes":[{"diff":"print(1)\n","kind":"add","path":"/repo/new.py"}]}`,
		// The failure's content has no diff: the call is still that file change, with the reason.
		"e3": `file_change failed {"changes":[{"diff":"` + hunk + `","kind":"update","path":"/repo/calc.py"}],"error":"old text not found"}`,
	} {
		if got[key] != want {
			t.Errorf("%s: %s", key, got[key])
		}
	}
}

func TestUnifiedDiff(t *testing.T) {
	for _, c := range []struct {
		old, new       string
		oldLine, newLn int
		want           string
	}{
		{"    return a - b", "    return a + b", 2, 2, "@@ -2,1 +2,1 @@\n-    return a - b\n+    return a + b\n"},
		{"a\nb\n", "a\nb\nc\n", 0, 0, "@@ -1,2 +1,3 @@\n a\n b\n+c\n"},
		{"a\nb\n", "b\n", 0, 0, "@@ -1,2 +1,1 @@\n-a\n b\n"},
		{"", "a\n", 0, 0, "@@ -0,0 +1,1 @@\n+a\n"},
		{"same\n", "same\n", 0, 0, ""},
		// A newline added to or taken from the last line is a change, and the only one.
		{"hello", "hello\n", 0, 0, "@@ -1,1 +1,1 @@\n-hello\n\\ No newline at end of file\n+hello\n"},
		{"a\nb\n", "a\nb", 0, 0, "@@ -1,2 +1,2 @@\n a\n-b\n+b\n\\ No newline at end of file\n"},
		// Part of a file, neither side ending in a newline: nothing is said about the end.
		{"x\ny", "x\nz", 5, 5, "@@ -5,2 +5,2 @@\n x\n-y\n+z\n"},
	} {
		if got := unified(c.old, c.new, c.oldLine, c.newLn, TextLimit); got != c.want {
			t.Errorf("unified(%q, %q) = %q", c.old, c.new, got)
		}
	}
	// A hunk too long to keep is cut at a line, and its header counts the lines that are left.
	if got, want := unified("a\nb\nc\n", "a\nB\nC\n", 0, 0, 9), "@@ -1,3 +1,1 @@\n a\n-b\n-c\n"; got != want {
		t.Errorf("cut hunk = %q", got)
	}
}

func TestFileChangesShareOneAllowance(t *testing.T) {
	big := strings.Repeat(strings.Repeat("x", 99)+"\n", session.MaxItemBody/100/10)
	empty := ""
	tool := &Tool{}
	for i := range 30 {
		tool.Diffs = append(tool.Diffs, Diff{Path: fmt.Sprintf("/repo/%d", i), New: big})
	}
	// A file that was there and empty is changed, not added.
	tool.Diffs = append(tool.Diffs, Diff{Path: "/repo/empty", Old: &empty, New: "a\n"})
	body, err := json.Marshal(tool.Changes(""))
	if err != nil || len(body) > session.MaxItemBody {
		t.Fatalf("body is %d bytes of %d: %v", len(body), session.MaxItemBody, err)
	}
	changes := tool.Changes("")["changes"].([]Object)
	if first := changes[0]["diff"].(string); changes[0]["kind"] != "add" || !strings.HasSuffix(first, "\n") || len(first) > TextLimit {
		t.Errorf("first change: %v, %d bytes", changes[0]["kind"], len(first))
	}
	if last := changes[len(changes)-1]; last["kind"] != "update" {
		t.Errorf("an empty file's change is %v", last["kind"])
	}
}

func TestRefusedCommandIsNotSent(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{RefuseCommands: map[string]string{"always-approve": "set with the mode"}})
	for _, text := range []string{"/always-approve on", "  /Always-Approve", "/always-approve\ton"} {
		if err := rt.StartTurn(session.TurnInput{Text: text}); err == nil || err.Error() != "set with the mode" {
			t.Errorf("%q: %v", text, err)
		}
	}
	if err := rt.StartTurn(session.TurnInput{Text: "/always-approved is a word"}); err != nil {
		t.Errorf("another command: %v", err)
	}
}

func TestOpenToolCallsCloseWithTheTurn(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown: %s", where) }})
	events := harnesstest.Turn(t, rt, "dangle")
	_, got := harnesstest.Items(events)
	// The turn completed without the call's result, so the call failed. The update for a call
	// that was never announced is still an item.
	if !strings.HasPrefix(got["d1"], "tool failed ") || !strings.HasPrefix(got["d2"], `tool failed {"input":null,"isError":true,"name":"unannounced"`) {
		t.Fatalf("items: %v", got)
	}
	if last := events[len(events)-2]; last.Item == nil || last.Item.Key != "d1" {
		t.Fatalf("the open call was not closed before the turn ended: %+v", last)
	}

	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnStarted {
		t.Fatal(e)
	}
	if e := harnesstest.Next(t, rt); e.Item == nil || e.Item.Key != "t1" || e.Item.Status != session.ItemRunning {
		t.Fatal(e)
	}
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if e := harnesstest.Next(t, rt); e.Item == nil || e.Item.Key != "t1" || e.Item.Status != session.ItemInterrupted {
		t.Fatalf("the interrupted call was left running: %+v", e)
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventTurnEnded || e.Status != session.TurnInterrupted {
		t.Fatal(e)
	}
}

func TestStdoutLineThatIsNotJSON(t *testing.T) {
	var seen []string // written on the reader's goroutine before the turn's end is sent
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: func(where string, raw json.RawMessage) { seen = append(seen, where+" "+string(raw)) }})
	if events := harnesstest.Turn(t, rt, "noise"); harnesstest.Said(events) != "after the noise" || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("the session did not outlive the line: %+v", events)
	}
	if !slices.Equal(seen, []string{`stdout line "warning: something that is not JSON"`}) {
		t.Fatalf("reported %q", seen)
	}
}

func TestUpdateMetaReachesFlavour(t *testing.T) {
	rt := connect(t, &fake{}, Config{})
	if events := harnesstest.Turn(t, rt, "meta"); harnesstest.Said(events) != "shown" {
		t.Fatalf("said %q", harnesstest.Said(events))
	}
}

func TestUnknownShapesReported(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	record := func(where string, raw json.RawMessage) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, where+" "+string(raw))
	}
	rt := connect(t, &fake{plain: true}, Config{OnUnknown: record})
	// The stand-in ends this turn only once its unknown request has been refused with -32601.
	for _, word := range []string{"odd", "child"} {
		if events := harnesstest.Turn(t, rt, word); events[len(events)-1].Status != session.TurnCompleted || strings.Contains(harnesstest.Said(events), "child") {
			t.Fatalf("%s: %+v %q", word, events[len(events)-1], harnesstest.Said(events))
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		`update mystery_update {"sessionUpdate": "mystery_update", "detail": 1}`,
		`update shaped_update {"sessionUpdate": "shaped_update", "status": {"percent": 50}}`,
		`notification _fake/mystery {"n": 1}`,
		`request _fake/unasked {"n": 2}`,
		`foreign update agent_message_chunk {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "from the child"}}`,
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("reported %q", seen)
	}
}

func TestLongAssistantTextAndCommand(t *testing.T) {
	rt := &Runtime{flavour: &fake{}, out: feed.New(), prompts: map[int64]bool{1: true}}
	defer rt.out.Stop()
	want := strings.Repeat("👩🏽‍💻<&", 6000)
	rt.appendText("assistant_message", want)
	rt.finishText()
	rt.update(update{SessionUpdate: "tool_call", ToolCallID: "shell", Kind: "execute", RawInput: json.RawMessage(`{"CommandLine":"pwd"}`)}, nil)
	rt.update(update{SessionUpdate: "tool_call_update", ToolCallID: "shell", Status: "completed", RawOutput: json.RawMessage(`{"exit_code":1,"output":"a message"}`)}, nil)
	var got strings.Builder
	for {
		e := harnesstest.Next(t, rt)
		if e.Item == nil || len(e.Item.Body) > session.MaxItemBody {
			t.Fatalf("invalid item %v", e.Kind)
		}
		if e.Item.Type == "assistant_message" && e.Item.Status == session.ItemCompleted {
			var body struct{ Text string }
			if err := json.Unmarshal(e.Item.Body, &body); err != nil {
				t.Fatal(err)
			}
			got.WriteString(body.Text)
		}
		if e.Item.Type == "command" && e.Item.Status == session.ItemFailed {
			var b struct {
				Command, Output string
				ExitCode        int
			}
			if err := json.Unmarshal(e.Item.Body, &b); err != nil {
				t.Fatal(err)
			}
			if b.Command != "pwd" || b.Output != "a message" || b.ExitCode != 1 {
				t.Fatal(b)
			}
			break
		}
	}
	if got.String() != want {
		t.Fatal("long text was lost across item boundaries")
	}
}
func TestImageBlocks(t *testing.T) {
	path := filepath.Join(testdir.New(t), "photo")
	if err := os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	blocks, err := promptBlocks(session.TurnInput{Text: "check", Images: []string{path}})
	if err != nil || len(blocks) != 2 || blocks[1]["mimeType"] != "image/png" {
		t.Fatalf("attachment: %v %v", blocks, err)
	}
	if err := os.WriteFile(path, []byte("plain text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := promptBlocks(session.TurnInput{Images: []string{path}}); err == nil {
		t.Fatal("accepted a non-image")
	}
}

func TestStartupAndReplacementCommands(t *testing.T) {
	rt := connect(t, &fake{plain: true}, Config{SkipCommands: []string{"context"}})
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("lost command update before session identity")
	}
	if rt.HasSlashCommand("/context") {
		t.Fatal("offered a command the adapter leaves out")
	}
	rt.receive(frame{Method: "session/update", Params: json.RawMessage(`{"sessionId":"other","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}`)})
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("accepted another session's commands")
	}
	rt.receive(frame{Method: "session/update", Params: json.RawMessage(`{"sessionId":"native","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"plan","description":"Plan a task","input":{"hint":"topic"}}]}}`)})
	list, _ := rt.ComposerCommands()
	if len(list) != 1 || list[0].Token != "/plan" || list[0].ArgumentHint != "topic" {
		t.Fatal(list)
	}
}
