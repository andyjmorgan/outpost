//go:build unix

// They drive a stand-in CLI that is a script (testdata), so they need a Unix system.
//
// What the shared ACP code makes of the stream, of a steer and of the agent's requests is
// tested in package acp. These tests keep to what is Antigravity's own: its launch arguments,
// sign-in, session parameters, modes and options.

package antigravity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

func fixture(t *testing.T, extra ...string) *Adapter {
	t.Helper()
	return &Adapter{Env: harnesstest.Env(t, "testdata/fakecli", extra...)}
}

func TestAskQuestion(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	ask := func(prompt string) *session.RequestOpen {
		t.Helper()
		if err := rt.StartTurn(session.TurnInput{Text: prompt}); err != nil {
			t.Fatal(err)
		}
		return harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
	}
	answer := func(r *session.RequestOpen, a session.Answer, want string) {
		t.Helper()
		if err := rt.Answer(r.Key, a); err != nil {
			t.Fatal(err)
		}
		if got := harnesstest.Said(harnesstest.Rest(t, rt, false)); got != want {
			t.Fatalf("Gemini received %s, want %s", got, want)
		}
	}
	r := ask("ask-questions")
	if r.Kind != "question" || r.Answer != session.AnswerLive || len(r.Questions) != 3 {
		t.Fatalf("expected a wizard, got %+v", r)
	}
	for i, title := range []string{"Which colour?", "Which season?", "Which fruit?"} {
		q := r.Questions[i]
		if q.Text != title || !q.FreeText || q.Optional || q.Multi || len(q.Options) != 2 {
			t.Fatalf("question %d: %+v", i, q)
		}
	}
	answer(r, session.Answer{Decision: "accept", Answers: map[string][]string{"q1": {"1"}, "q2": {"Winter"}, "q3": {"Pear"}}},
		`{"action": "accept", "content": {"q1_other": "1", "q2": "2", "q3": "1"}}`)

	r = ask("ask-multiple")
	if r.Kind != "question" || len(r.Questions) != 3 || !r.Questions[1].Multi {
		t.Fatalf("expected a multi-select question, got %+v", r)
	}
	answer(r, session.Answer{Decision: "accept", Answers: map[string][]string{"q1": {"Blue"}, "q2": {"Winter", "Spring", "Autumn"}, "q3": {"Cherry"}}},
		`{"action": "accept", "content": {"q1": "2", "q2": ["2", "1"], "q2_other": "Autumn", "q3_other": "Cherry"}}`)
	answer(ask("ask-questions"), session.Answer{Decision: "decline"}, `{"action": "decline"}`)

	// Even an identical form from a different tool stays a form. Never hide
	// fields if a future version of ask_question changes the pairing.
	for prompt, count := range map[string]int{"other-form": 6, "partial-form": 5} {
		r = ask(prompt)
		if r.Kind != "elicitation" || len(r.Questions) != count {
			t.Fatalf("%s: %+v", prompt, r)
		}
		answer(r, session.Answer{Decision: "cancel"}, `{"action": "cancel"}`)
	}
}

func TestResumeForkAndExit(t *testing.T) {
	a := fixture(t)
	sid := "original"
	s := session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess, NativeID: &sid}
	rt := harnesstest.Open(t, a, s)
	if id := harnesstest.Next(t, rt).NativeSessionID; id == nil || *id != sid {
		t.Fatal("resume lost identity")
	}
	if _, err := fixture(t, "WRONG_RESUME=1").Open(t.Context(), s); err == nil {
		t.Fatal("accepted incorrect resume")
	}
	s.NativeID = nil
	s.ForkedFrom = &session.ForkedFrom{NativeID: sid}
	fork := harnesstest.Open(t, a, s)
	if id := harnesstest.Next(t, fork).NativeSessionID; id == nil || *id == sid {
		t.Fatal("fork lost identity")
	}
	if err := rt.StartTurn(session.TurnInput{Text: "crash"}); err != nil {
		t.Fatal(err)
	}
	if harnesstest.Next(t, rt).Kind != session.EventTurnStarted {
		t.Fatal("missing turn")
	}
	if e := harnesstest.Next(t, rt); e.Kind != session.EventExit || e.Status != session.TurnFailed || e.Failure == nil || e.Failure.Class != "transport" {
		t.Fatal(e)
	}
}

func TestModelAndUsageCatalog(t *testing.T) {
	a := fixture(t)
	models, err := a.Models(t.Context())
	if err != nil || len(models) != 2 || strings.Join(models[0].Efforts, ",") != "low,high" || models[0].ID != "gemini-fixture" {
		t.Fatalf("models: %v %v", models, err)
	}
	u, err := a.Usage(t.Context())
	if err != nil || len(u.Limits) != 4 {
		t.Fatalf("usage: %v %v", u, err)
	}
	if l := u.Limits[0]; l.UsedPercent != 12.5 || l.ResetsAt != "" || l.WindowSeconds != 18000 {
		t.Fatal(l)
	}
	if _, err := usage([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[{"id":"unknown"}]}]}}}`)); err == nil {
		t.Fatal("missing reading reported as measured")
	}
}

func TestStartupCommands(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess}).(*acp.Runtime)
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("lost command update before session identity")
	}
}

// Antigravity's to-do list is a tool call, update_steps. It is shown as the turn's plan, one
// item holding the latest list, and a call that did not go through stays a tool call.
func TestStepsArePlan(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	order, last := harnesstest.Items(harnesstest.Turn(t, rt, "steps"))
	if len(order) != 1 || !strings.HasPrefix(order[0], "plan:") ||
		last[order[0]] != `plan running {"steps":[{"status":"completed","text":"Fix add"},{"status":"in_progress","text":"Verify the fix"}]}` {
		t.Fatalf("items: %q %q", order, last)
	}
	order, last = harnesstest.Items(harnesstest.Turn(t, rt, "steps-refused"))
	if len(order) != 2 || order[0] == order[1] ||
		last[order[0]] != `plan running {"steps":[{"status":"in_progress","text":"Fix add"},{"status":"pending","text":"Verify the fix"}]}` ||
		last["steps-2"] != `tool failed {"input":{"steps":[{"status":"done","title":"Fix add"},{"status":"in_progress","title":"Verify the fix"}]},"isError":true,"name":"update_steps","output":""}` {
		t.Fatalf("items: %q %q", order, last)
	}
}

// A shape nothing maps is reported under the harness's name, as Claude's and Codex's are.
func TestUnknownShapeReported(t *testing.T) {
	a := fixture(t)
	var seen []string // written on the reader's goroutine before the turn's end is sent
	a.OnUnknown = func(where string, _ json.RawMessage) { seen = append(seen, where) }
	rt := harnesstest.Open(t, a, session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	if err := rt.StartTurn(session.TurnInput{Text: "odd"}); err != nil {
		t.Fatal(err)
	}
	harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTurnEnded })
	if len(seen) != 1 || seen[0] != "gemini update mystery_update" {
		t.Fatalf("reported %q", seen)
	}
}

// Effort is Antigravity's thought_level option. An empty choice goes back to what the session
// started with.
func TestModelAndEffortOptions(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	model, low, unset := "partner", "low", ""
	for _, tc := range []struct {
		cfg  session.Config
		want string
	}{
		{session.Config{Mode: session.ModeAsk, Model: &model, Effort: &low}, "model=partner thought_level=low"},
		{session.Config{Mode: session.ModeAsk, Model: &unset, Effort: &unset}, "model=gemini-fixture thought_level=high"},
	} {
		if err := rt.Configure(tc.cfg); err != nil {
			t.Fatal(err)
		}
		if got := harnesstest.Said(harnesstest.Turn(t, rt, "report-options")); got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestPermissionModes(t *testing.T) {
	a := fixture(t)
	cwd := testdir.New(t)
	rt := harnesstest.Open(t, a, session.Session{Cwd: cwd, Mode: session.ModeAsk})
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	report := func(rt session.Runtime, want string) {
		t.Helper()
		events := harnesstest.Turn(t, rt, "report-mode")
		if e := events[len(events)-1]; e.Status != session.TurnCompleted {
			t.Fatalf("turn ended %v: %+v", e.Status, e.Failure)
		}
		if got := harnesstest.Said(events); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	report(rt, "mode=default skip=False")
	for _, tc := range []struct {
		cfg  session.Config
		want string
	}{
		{session.Config{Mode: session.ModeAcceptEdits}, "mode=accept-edits skip=False"},
		{session.Config{Mode: session.ModeAuto}, "mode=auto skip=False"},
		{session.Config{Mode: session.ModeAsk, Plan: true}, "mode=plan skip=False"},
		{session.Config{Mode: session.ModeAsk}, "mode=default skip=False"},
	} {
		if err := rt.Configure(tc.cfg); err != nil {
			t.Fatal(err)
		}
		report(rt, tc.want)
	}

	// Full access launches with --dangerously-skip-permissions.
	full := harnesstest.Open(t, a, session.Session{Cwd: cwd, Mode: session.ModeFullAccess})
	if e := harnesstest.Next(t, full); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	report(full, "mode=default skip=True")
}
