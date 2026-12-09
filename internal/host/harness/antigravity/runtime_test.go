//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package antigravity

import (
	"encoding/json"
	"errors"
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

func TestOverlappingSteerAndAnswer(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess})
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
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
	// The fixture replies end_turn to the original before opening the question.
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
	for e = harnesstest.Next(t, rt); e.Kind != session.EventTurnEnded; e = harnesstest.Next(t, rt) {
	}
	if e.Status != session.TurnInterrupted {
		t.Fatal(e)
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

// What the shared ACP code makes of the stream is tested in package acp. These tests keep to
// what is Antigravity's own: its launch arguments, sign-in, session parameters and modes.
func TestStartupCommands(t *testing.T) {
	rt := harnesstest.Open(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess}).(*acp.Runtime)
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("lost command update before session identity")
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

func TestPermissionModesAndRequests(t *testing.T) {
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

	// Command permission request merges details from the earlier tool_call and maps allow_always.
	if err := rt.StartTurn(session.TurnInput{Text: "ask-cmd"}); err != nil {
		t.Fatal(err)
	}
	opened := func(e session.AdapterEvent) bool { return e.Kind == session.EventRequestOpened }
	req := harnesstest.Until(t, rt, opened).Request
	if req.Kind != "command" || req.Title != "Run tests" || !strings.Contains(string(req.Detail), "go test ./...") {
		t.Fatalf("bad command request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err != nil {
		t.Fatal(err)
	}
	if replied := harnesstest.Said(harnesstest.Rest(t, rt, false)); replied != "perm:p1:allow-always" {
		t.Fatalf("missing permission outcome: %s", replied)
	}

	// File-change permission request refuses an unoffered accept_session and cancels cleanly.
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

	// Full access launches with --dangerously-skip-permissions.
	full := harnesstest.Open(t, a, session.Session{Cwd: cwd, Mode: session.ModeFullAccess})
	if e := harnesstest.Next(t, full); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	report(full, "mode=default skip=True")
}
