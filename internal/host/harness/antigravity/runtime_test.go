//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package antigravity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

func fixture(t *testing.T, extra ...string) *Adapter {
	t.Helper()
	bin, err := filepath.Abs("testdata/fakecli")
	if err != nil {
		t.Fatal(err)
	}
	env := append([]string{"PATH=" + bin + ":/bin:/usr/bin", "HOME=" + testdir.New(t)}, extra...)
	return &Adapter{Env: func() []string { return env }}
}
func connect(t *testing.T, a *Adapter, s session.Session) session.Runtime {
	t.Helper()
	rt, err := a.Open(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rt.Close()
		<-rt.Done()
		for range rt.Events() {
		}
	})
	return rt
}
func next(t *testing.T, rt session.Runtime) session.AdapterEvent {
	t.Helper()
	select {
	case e, ok := <-rt.Events():
		if !ok {
			t.Fatal("early exit")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("missing ACP event")
		return session.AdapterEvent{}
	}
}
func TestOverlappingSteerAndAnswer(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess})
	if e := next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	if e := next(t, rt); e.Kind != session.EventTurnStarted {
		t.Fatal(e)
	}
	if e := next(t, rt); e.Item == nil || e.Item.Key != "t1" {
		t.Fatal(e)
	}
	if err := rt.Steer(session.TurnInput{Text: "steer"}); err != nil {
		t.Fatal(err)
	}
	// The fixture replies end_turn to the original before opening the question.
	e := next(t, rt)
	if e.Request == nil || len(e.Request.Questions) != 1 {
		t.Fatalf("early turn end or lost question: %+v", e)
	}
	if err := rt.Answer(e.Request.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"word": {"blue"}}}); err != nil {
		t.Fatal(err)
	}
	var text, tool bool
	for {
		e = next(t, rt)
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
	for e = next(t, rt); e.Kind != session.EventTurnEnded; e = next(t, rt) {
	}
	if e.Status != session.TurnInterrupted {
		t.Fatal(e)
	}
}
func TestResumeForkAndExit(t *testing.T) {
	a := fixture(t)
	sid := "original"
	s := session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess, NativeID: &sid}
	rt := connect(t, a, s)
	if id := next(t, rt).NativeSessionID; id == nil || *id != sid {
		t.Fatal("resume lost identity")
	}
	if _, err := fixture(t, "WRONG_RESUME=1").Open(t.Context(), s); err == nil {
		t.Fatal("accepted incorrect resume")
	}
	s.NativeID = nil
	s.ForkedFrom = &session.ForkedFrom{NativeID: sid}
	fork := connect(t, a, s)
	if id := next(t, fork).NativeSessionID; id == nil || *id == sid {
		t.Fatal("fork lost identity")
	}
	if err := rt.StartTurn(session.TurnInput{Text: "crash"}); err != nil {
		t.Fatal(err)
	}
	if next(t, rt).Kind != session.EventTurnStarted {
		t.Fatal("missing turn")
	}
	if e := next(t, rt); e.Kind != session.EventExit || e.Status != session.TurnFailed || e.Failure == nil || e.Failure.Class != "transport" {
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

func TestLongAssistantTextAndCommand(t *testing.T) {
	rt := &runtime{out: feed.New(), prompts: map[int64]bool{1: true}, tools: map[string]*tool{}}
	defer rt.out.Stop()
	want := strings.Repeat("👩🏽‍💻<&", 6000)
	rt.appendText("assistant_message", want)
	rt.finishText()
	rt.update(update{SessionUpdate: "tool_call", ToolCallID: "shell", Kind: "execute", RawInput: json.RawMessage(`{"CommandLine":"pwd"}`)})
	rt.update(update{SessionUpdate: "tool_call_update", ToolCallID: "shell", Status: "completed", RawOutput: json.RawMessage(`{"exit_code":1,"output":"a message"}`)})
	var got strings.Builder
	for {
		e := next(t, rt)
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
	rt := connect(t, fixture(t), session.Session{Cwd: testdir.New(t), Mode: session.ModeFullAccess}).(*runtime)
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("lost command update before session identity")
	}
	rt.receive(frame{Method: "session/update", Params: json.RawMessage(`{"sessionId":"other","update":{"sessionUpdate":"available_commands_update","availableCommands":[]}}`)})
	if !rt.HasSlashCommand("/compact") {
		t.Fatal("accepted another session's commands")
	}
	rt.receive(frame{Method: "session/update", Params: json.RawMessage(`{"sessionId":"google-native","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"plan","description":"Plan a task","input":{"hint":"topic"}}]}}`)})
	list, _ := rt.ComposerCommands()
	if len(list) != 1 || list[0].Token != "/plan" || list[0].ArgumentHint != "topic" {
		t.Fatal(list)
	}
}

func TestPermissionModesAndRequests(t *testing.T) {
	a := fixture(t)
	cwd := testdir.New(t)
	rt := connect(t, a, session.Session{Cwd: cwd, Mode: session.ModeAsk})
	if e := next(t, rt); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	report := func(want string) {
		t.Helper()
		if err := rt.StartTurn(session.TurnInput{Text: "report-mode"}); err != nil {
			t.Fatal(err)
		}
		var got string
		for {
			e := next(t, rt)
			if e.Item != nil && e.Item.Type == "assistant_message" && e.Item.Status == session.ItemCompleted {
				var b struct{ Text string }
				_ = json.Unmarshal(e.Item.Body, &b)
				got += b.Text
			}
			if e.Kind == session.EventTurnEnded {
				if e.Status != session.TurnCompleted {
					t.Fatalf("turn ended %v: %+v", e.Status, e.Failure)
				}
				break
			}
		}
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	report("mode=default skip=False")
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
		report(tc.want)
	}

	// Command permission request merges details from the earlier tool_call and maps allow_always.
	if err := rt.StartTurn(session.TurnInput{Text: "ask-cmd"}); err != nil {
		t.Fatal(err)
	}
	var req *session.RequestOpen
	for req == nil {
		e := next(t, rt)
		if e.Kind == session.EventRequestOpened {
			req = e.Request
		}
	}
	if req.Kind != "command" || req.Title != "Run tests" || !strings.Contains(string(req.Detail), "go test ./...") {
		t.Fatalf("bad command request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err != nil {
		t.Fatal(err)
	}
	var replied string
	for {
		e := next(t, rt)
		if e.Item != nil && e.Item.Type == "assistant_message" && e.Item.Status == session.ItemCompleted {
			replied += string(e.Item.Body)
		}
		if e.Kind == session.EventTurnEnded {
			break
		}
	}
	if !strings.Contains(replied, "perm:p1:allow-always") {
		t.Fatalf("missing permission outcome: %s", replied)
	}

	// File-change permission request refuses an unoffered accept_session and cancels cleanly.
	if err := rt.StartTurn(session.TurnInput{Text: "ask-edit"}); err != nil {
		t.Fatal(err)
	}
	req = nil
	for req == nil {
		e := next(t, rt)
		if e.Kind == session.EventRequestOpened {
			req = e.Request
		}
	}
	if req.Kind != "file_change" || !strings.Contains(string(req.Detail), "README.md") {
		t.Fatalf("bad file_change request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err == nil {
		t.Fatal("accepted unoffered accept_session option")
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "cancel"}); err != nil {
		t.Fatal(err)
	}
	for {
		e := next(t, rt)
		if e.Kind == session.EventTurnEnded {
			if e.Status != session.TurnInterrupted {
				t.Fatalf("cancel ended with %v, want interrupted", e.Status)
			}
			break
		}
	}

	// Full access launches with --dangerously-skip-permissions.
	full := connect(t, a, session.Session{Cwd: cwd, Mode: session.ModeFullAccess})
	if e := next(t, full); e.NativeSessionID == nil {
		t.Fatal("missing identity")
	}
	if err := full.StartTurn(session.TurnInput{Text: "report-mode"}); err != nil {
		t.Fatal(err)
	}
	var fullText string
	for {
		e := next(t, full)
		if e.Item != nil && e.Item.Type == "assistant_message" && e.Item.Status == session.ItemCompleted {
			fullText += string(e.Item.Body)
		}
		if e.Kind == session.EventTurnEnded {
			break
		}
	}
	if !strings.Contains(fullText, "mode=default skip=True") {
		t.Fatalf("full access mode report: %s", fullText)
	}
}
