//go:build unix

package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// fake is an adapter on the stand-in CLI, which logs what it is given to the returned file.
func fake(t *testing.T, extra ...string) (*Adapter, string) {
	log := filepath.Join(t.TempDir(), "pi.log")
	return &Adapter{Env: harnesstest.Env(t, "testdata/fakecli", append([]string{"FAKE_PI_LOG=" + log}, extra...)...)}, log
}

// logged is what the stand-in CLI was sent, by command type, and the arguments of each start.
func logged(t *testing.T, log string) (commands map[string][]map[string]any, argv [][]string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	commands = map[string][]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e struct {
			Argv    []string
			Command map[string]any
		}
		_ = json.Unmarshal([]byte(line), &e)
		if e.Argv != nil {
			argv = append(argv, e.Argv)
		}
		if e.Command != nil {
			kind, _ := e.Command["type"].(string)
			commands[kind] = append(commands[kind], e.Command)
		}
	}
	return commands, argv
}

func open(t *testing.T, a *Adapter, s session.Session) (session.Runtime, string) {
	t.Helper()
	if s.Cwd == "" {
		s.Cwd = t.TempDir()
	}
	rt := harnesstest.Open(t, a, s)
	e := harnesstest.Next(t, rt)
	if e.Kind != session.EventMeta || e.NativeSessionID == nil || *e.NativeSessionID == "" {
		t.Fatalf("first event: %+v", e)
	}
	return rt, *e.NativeSessionID
}

// next is the next event of a kind, skipping others.
func next(t *testing.T, rt session.Runtime, want func(session.AdapterEvent) bool) session.AdapterEvent {
	t.Helper()
	for {
		if e := harnesstest.Next(t, rt); want(e) {
			return e
		}
	}
}

// runTurn sends text and returns the turn's events, up to and including its end. What Pi says
// about its context between turns may come first.
func runTurn(t *testing.T, rt session.Runtime, text string) []session.AdapterEvent {
	t.Helper()
	start(t, rt, text)
	return harnesstest.Rest(t, rt, false)
}

func start(t *testing.T, rt session.Runtime, text string) {
	t.Helper()
	if err := rt.StartTurn(session.TurnInput{Text: text}); err != nil {
		t.Fatal(err)
	}
	next(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTurnStarted })
}

// upTo reads the turn's events up to the first request, which it returns last.
func upTo(t *testing.T, rt session.Runtime) []session.AdapterEvent {
	t.Helper()
	var events []session.AdapterEvent
	for {
		e := harnesstest.Next(t, rt)
		if e.Kind == session.EventTurnEnded || e.Kind == session.EventExit {
			t.Fatalf("the turn ended first: %+v", e)
		}
		events = append(events, e)
		if e.Request != nil {
			return events
		}
	}
}

func request(e session.AdapterEvent) bool { return e.Request != nil }

func body(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSupportsRPC(t *testing.T) {
	for v, want := range map[string]bool{"1.9.1": true, "1.10.0": true, "1.9.0": false, "0.80.7": false, "2.0.0": false, "x": false} {
		if SupportsRPC(v) != want {
			t.Errorf("%s: %t", v, !want)
		}
	}
}

// Pi's RPC mode does not say its version, so a CLI too old to drive is refused before it starts.
func TestOldCLIRefused(t *testing.T) {
	version := filepath.Join(t.TempDir(), "version")
	if err := os.WriteFile(version, []byte("1.9.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, log := fake(t, "FAKE_PI_VERSION_FILE="+version)
	_, err := a.Open(t.Context(), session.Session{Cwd: t.TempDir(), Mode: session.ModeAsk})
	if err == nil || !strings.Contains(err.Error(), "1.9.1") || !strings.Contains(err.Error(), "1.9.0") {
		t.Fatalf("opened an old CLI: %v", err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("the old CLI was started")
	}
}

func TestText(t *testing.T) {
	a, log := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	events := runTurn(t, rt, "Say hello")
	end := events[len(events)-1]
	if end.Status != session.TurnCompleted || end.Usage == nil || end.Usage.Input == 0 {
		t.Fatalf("end: %+v", end)
	}
	if said := harnesstest.Said(events); said == "" {
		t.Fatal("nothing said")
	}
	order, last := harnesstest.Items(events)
	if len(order) == 0 || !strings.HasPrefix(last[order[0]], "reasoning completed") {
		t.Fatalf("items: %v %v", order, last)
	}
	meta := next(t, rt, func(e session.AdapterEvent) bool { return e.ContextUsage != nil })
	if meta.ContextUsage.Window != 262144 {
		t.Fatalf("context: %+v", meta.ContextUsage)
	}
	cmds, argv := logged(t, log)
	if len(cmds["prompt"]) != 1 || cmds["prompt"][0]["message"] != "Say hello" {
		t.Fatalf("prompts: %v", cmds["prompt"])
	}
	if a := argv[0]; a[0] != "--mode" || a[1] != "rpc" || !slices.Contains(a, "--append-system-prompt") || slices.ContainsFunc(a, func(s string) bool { return strings.HasPrefix(s, "--session") || s == "--no-extensions" }) {
		t.Fatalf("argv: %v", a)
	}
}

func TestCommandAskedAndRun(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	start(t, rt, "bash please")
	req := harnesstest.Until(t, rt, request).Request
	var detail struct{ Command, Tool string }
	_ = json.Unmarshal(req.Detail, &detail)
	if req.Kind != "command" || detail.Command != "printf 'one\\ntwo\\n'; exit 3" || req.Title != detail.Command {
		t.Fatalf("request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	_, last := harnesstest.Items(events)
	for _, item := range last {
		if strings.HasPrefix(item, "command ") {
			if !strings.HasPrefix(item, "command failed ") || !strings.Contains(item, `"exitCode":3`) || !strings.Contains(item, `"output":"one\ntwo\n"`) {
				t.Fatalf("command: %s", item)
			}
			return
		}
	}
	t.Fatalf("no command item: %v", last)
}

func TestDeclinedEdit(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	start(t, rt, "edit marker.txt")
	// read is allowed by itself; the edit is asked about.
	req := harnesstest.Until(t, rt, request).Request
	if req.Kind != "file_change" {
		t.Fatalf("request: %+v", req)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "decline", Feedback: "not now"}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	_, last := harnesstest.Items(events)
	found := false
	for _, item := range last {
		if strings.HasPrefix(item, "file_change ") {
			found = strings.HasPrefix(item, "file_change declined ") && strings.Contains(item, "not now") && strings.Contains(item, "-before")
		}
	}
	if !found || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("items: %v", last)
	}
}

func TestEditAcceptedShowsPatch(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAcceptEdits})
	events := runTurn(t, rt, "edit marker.txt")
	for _, e := range events {
		if e.Request != nil {
			t.Fatalf("asked in accept-edits: %+v", e.Request)
		}
	}
	_, last := harnesstest.Items(events)
	for _, item := range last {
		if strings.HasPrefix(item, "file_change ") {
			if !strings.HasPrefix(item, "file_change completed ") || !strings.Contains(item, "@@ -1,1 +1,1 @@") || strings.Contains(item, "+++") {
				t.Fatalf("file change: %s", item)
			}
			return
		}
	}
	t.Fatalf("no file change: %v", last)
}

func TestWriteDiff(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeFullAccess})
	events := runTurn(t, rt, "write notes")
	_, last := harnesstest.Items(events)
	for _, item := range last {
		if strings.HasPrefix(item, "file_change completed ") && strings.Contains(item, "notes.txt") {
			return
		}
	}
	t.Fatalf("no write: %v", last)
}

func TestPlanBlocksChanges(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeFullAccess, Plan: true})
	events := runTurn(t, rt, "edit marker.txt")
	_, last := harnesstest.Items(events)
	found := false
	for _, item := range last {
		if strings.HasPrefix(item, "file_change ") {
			found = strings.HasPrefix(item, "file_change blocked ") && strings.Contains(item, "plan mode")
		}
	}
	if !found {
		t.Fatalf("items: %v", last)
	}
}

func TestMCPTool(t *testing.T) {
	a, log := fake(t)
	s := session.Session{Mode: session.ModeAsk, LocalMCP: []string{"outpost-host", "mcp"}}
	rt, _ := open(t, a, s)
	start(t, rt, "mcp please")
	// whoami says it only reads; act is asked about, under the server's own name.
	before := upTo(t, rt)
	req := before[len(before)-1].Request
	if d := body(t, req.Detail); req.Kind != "tool" || d["server"] != "outpost-local" || d["tool"] != "act" {
		t.Fatalf("request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err != nil {
		t.Fatal(err)
	}
	events := append(before, harnesstest.Rest(t, rt, false)...)
	_, last := harnesstest.Items(events)
	n := 0
	for _, item := range last {
		if strings.HasPrefix(item, "tool completed ") && strings.Contains(item, `"server":"outpost-local"`) {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("items: %v", last)
	}
	data, _ := os.ReadFile(log)
	if !strings.Contains(string(data), `{"mcp": ["outpost-local"]}`) {
		t.Fatalf("servers not passed: %s", data)
	}
}

func TestCodeModeNested(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeFullAccess})
	events := runTurn(t, rt, "code please")
	order, last := harnesstest.Items(events, "reasoning", "assistant_message")
	nested := 0
	for _, key := range order {
		if strings.Contains(key, "/") {
			nested++
		}
		if !strings.Contains(last[key], " completed ") {
			t.Fatalf("%s: %s", key, last[key])
		}
	}
	if nested == 0 {
		t.Fatalf("no nested calls: %v", order)
	}
}

func TestDialogs(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeFullAccess})
	start(t, rt, "dialogs")
	answers := []session.Answer{
		{Decision: "accept", Answers: map[string][]string{"q0": {"green"}}},
		{Decision: "accept", Answers: map[string][]string{"q0": {"Yes"}}},
		{Decision: "accept", Answers: map[string][]string{"q0": {"curious"}}},
		{Decision: "decline"},
	}
	var kinds []string
	for _, ans := range answers {
		req := harnesstest.Until(t, rt, request).Request
		q := req.Questions[0]
		switch {
		case len(q.Options) == 2 && q.Options[0].Label == "red":
			kinds = append(kinds, "select")
		case len(q.Options) == 2 && q.Options[0].Label == "Yes":
			kinds = append(kinds, "confirm")
		case q.FreeText && len(q.Default) == 1:
			kinds = append(kinds, "editor")
		case q.FreeText:
			kinds = append(kinds, "input")
		}
		if req.Kind != "question" {
			t.Fatalf("request: %+v", req)
		}
		if err := rt.Answer(req.Key, ans); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(kinds, []string{"select", "confirm", "input", "editor"}) {
		t.Fatalf("dialogs: %v", kinds)
	}
	events := harnesstest.Rest(t, rt, false)
	_, last := harnesstest.Items(events)
	notice := false
	for _, item := range last {
		notice = notice || strings.HasPrefix(item, "notice completed ") && strings.Contains(item, "answers:")
	}
	if !notice || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("items: %v", last)
	}
}

func TestFailure(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	events := runTurn(t, rt, "fail now")
	end := events[len(events)-1]
	if end.Status != session.TurnFailed || end.Failure == nil || end.Failure.Class != "transport" || !strings.Contains(end.Failure.Message, "Connection error") {
		t.Fatalf("end: %+v %+v", end, end.Failure)
	}
	_, last := harnesstest.Items(events)
	retry := false
	for _, item := range last {
		retry = retry || strings.HasPrefix(item, "notice failed ") && strings.Contains(item, "3 more tries")
	}
	if !retry {
		t.Fatalf("items: %v", last)
	}
}

func TestHandledCommand(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	events := runTurn(t, rt, "/hello")
	_, last := harnesstest.Items(events)
	if len(last) != 1 || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("events: %v", last)
	}
	for _, item := range last {
		if !strings.Contains(item, "hello from an extension") {
			t.Fatalf("notice: %s", item)
		}
	}
	next(t, rt, func(e session.AdapterEvent) bool { return e.ContextUsage != nil })
	deadline := time.Now().Add(5 * time.Second)
	for !rt.(*runtime).HasSlashCommand("/hello") {
		if time.Now().After(deadline) {
			list, _ := rt.(*runtime).ComposerCommands()
			t.Fatalf("commands: %v", list)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A command can ask the person something before Pi takes the prompt. The turn opens for the
// question, and stopping it lets the prompt be answered.
func TestCommandAsksBeforePrompt(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	// StartTurn comes back with the question open: the service sends the answer after it.
	start(t, rt, "/ask")
	ask := next(t, rt, request).Request
	if ask.Kind != "question" || len(ask.Questions) != 1 || len(ask.Questions[0].Options) != 2 {
		t.Fatalf("question: %+v", ask)
	}
	if err := rt.StartTurn(session.TurnInput{Text: "text"}); err == nil {
		t.Fatal("a second prompt was taken while the first waited")
	}
	if err := rt.Answer(ask.Key, session.Answer{Decision: "accept", Answers: map[string][]string{"q0": {"two"}}}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	_, last := harnesstest.Items(events)
	if len(last) != 1 || events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("events: %v", last)
	}
	for _, item := range last {
		if !strings.Contains(item, "chose two") {
			t.Fatalf("notice: %s", item)
		}
	}

	start(t, rt, "/ask")
	next(t, rt, request)
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if end := next(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTurnEnded }); end.Status != session.TurnInterrupted {
		t.Fatalf("stopped: %+v", end)
	}
	// And the conversation goes on.
	if events := runTurn(t, rt, "text"); events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("the turn after: %+v", events[len(events)-1])
	}
}

// Pi saves a conversation only once a prompt has run. One Outpost counts as begun, but Pi never
// saved, is made again under its id, and the person is told.
func TestResumeOfUnsavedConversation(t *testing.T) {
	a, log := fake(t)
	id := "0198c0de-0000-7000-8000-000000000001"
	rt, native := open(t, a, session.Session{Mode: session.ModeAsk, NativeID: &id, RequireResume: true})
	if native != id {
		t.Fatalf("opened %s", native)
	}
	events := runTurn(t, rt, "text")
	told := false
	for _, e := range events {
		told = told || e.Item != nil && e.Item.Type == "notice" && strings.Contains(string(e.Item.Body), "had not saved")
	}
	_, argv := logged(t, log)
	if !told || len(argv) != 2 || !slices.Contains(argv[0], "--session") || !slices.Contains(argv[1], "--session-id") {
		t.Fatalf("told %v, started %v", told, argv)
	}
	if events := runTurn(t, rt, "text"); slices.ContainsFunc(events, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Type == "notice" }) {
		t.Fatal("told twice")
	}
}

// The client's Compact action arrives as the message /compact. Pi's RPC mode has a command for
// it, and its refusal of a conversation too short to summarise fails the turn in Pi's words.
func TestCompact(t *testing.T) {
	a, log := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	events := runTurn(t, rt, "/compact")
	if end := events[len(events)-1]; end.Status != session.TurnFailed || end.Failure == nil || !strings.Contains(end.Failure.Message, "Nothing to compact") {
		t.Fatalf("an empty conversation: %+v", end)
	}
	runTurn(t, rt, "text")
	events = runTurn(t, rt, "/compact keep the names")
	if end := events[len(events)-1]; end.Status != session.TurnCompleted {
		t.Fatalf("compaction: %+v", end)
	}
	shown := false
	for _, e := range events {
		if e.Item != nil && e.Item.Type == "compaction" && e.Item.Status == session.ItemCompleted {
			b := body(t, e.Item.Body)
			shown = b["before"] == float64(6424) && b["after"] == float64(812)
		}
	}
	cmds, _ := logged(t, log)
	if sent := cmds["compact"]; !shown || len(sent) != 2 || sent[1]["customInstructions"] != "keep the names" || len(cmds["prompt"]) != 1 {
		t.Fatalf("shown %v, sent %v, prompts %d", shown, sent, len(cmds["prompt"]))
	}
	if !rt.(*runtime).HasSlashCommand("/compact") {
		next(t, rt, func(e session.AdapterEvent) bool { return e.ContextUsage != nil })
	}
}

func TestInterruptWhileAsking(t *testing.T) {
	a, _ := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	start(t, rt, "bash please")
	req := harnesstest.Until(t, rt, request).Request
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	closed := false
	for _, e := range events {
		closed = closed || e.Kind == session.EventRequestClosed && e.RequestKey == req.Key && e.Outcome == session.RequestCancelled
	}
	_, last := harnesstest.Items(events)
	command := false
	for _, item := range last {
		command = command || strings.HasPrefix(item, "command interrupted ")
	}
	if end := events[len(events)-1]; !closed || !command || end.Status != session.TurnInterrupted {
		t.Fatalf("closed %t, items %v, end %+v", closed, last, end)
	}
	// The next turn runs normally.
	if events := runTurn(t, rt, "hi"); events[len(events)-1].Status != session.TurnCompleted {
		t.Fatal("turn after interrupt")
	}
}

func TestSteer(t *testing.T) {
	a, log := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	start(t, rt, "bash please")
	req := harnesstest.Until(t, rt, request).Request
	if err := rt.Steer(session.TurnInput{Text: "also this", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept"}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	if end := events[len(events)-1]; end.Status != session.TurnCompleted || len(end.Steered) != 0 {
		t.Fatalf("end: %+v", end)
	}
	if err := rt.Steer(session.TurnInput{Text: "late", MessageID: "m2", TurnsEnded: 0}); err == nil {
		t.Fatal("steered into a finished turn")
	}
	cmds, _ := logged(t, log)
	if len(cmds["steer"]) != 1 || len(cmds["clear_queue"]) != 0 {
		t.Fatalf("commands: %v", cmds)
	}
}

// A steer still queued when the run is interrupted is taken back and named in the turn's end,
// then answered by a prompt of its own.
func TestSteerTakenBack(t *testing.T) {
	a, log := fake(t)
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	start(t, rt, "bash please")
	harnesstest.Until(t, rt, request)
	if err := rt.Steer(session.TurnInput{Text: "also this", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	if end := events[len(events)-1]; end.Status != session.TurnInterrupted || !slices.Equal(end.Steered, []string{"m1"}) {
		t.Fatalf("end: %+v", end)
	}
	next(t, rt, func(e session.AdapterEvent) bool { return e.Kind == session.EventTurnStarted })
	if events := harnesstest.Rest(t, rt, false); events[len(events)-1].Status != session.TurnCompleted {
		t.Fatalf("missed steer not answered: %+v", events[len(events)-1])
	}
	cmds, _ := logged(t, log)
	if len(cmds["clear_queue"]) != 1 || len(cmds["prompt"]) != 2 || cmds["prompt"][1]["message"] != "also this" {
		t.Fatalf("commands: %v", cmds)
	}
}

func TestModelAndEffort(t *testing.T) {
	a, log := fake(t)
	model, effort := "lab/qwen3.6:35b-a3b", "high"
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	if err := rt.Configure(session.Config{Mode: session.ModeAsk, Model: &model, Effort: &effort}); err != nil {
		t.Fatal(err)
	}
	runTurn(t, rt, "hi")
	cmds, _ := logged(t, log)
	if len(cmds["set_model"]) != 1 || cmds["set_model"][0]["provider"] != "lab" || cmds["set_model"][0]["modelId"] != "qwen3.6:35b-a3b" ||
		len(cmds["set_thinking_level"]) != 1 || cmds["set_thinking_level"][0]["level"] != "high" {
		t.Fatalf("commands: %v", cmds)
	}
	bad := "lab/nothing"
	if err := rt.Configure(session.Config{Mode: session.ModeAsk, Model: &bad}); err != nil {
		t.Fatal(err)
	}
	if err := rt.StartTurn(session.TurnInput{Text: "hi"}); err == nil || !strings.Contains(err.Error(), "Model not found") {
		t.Fatalf("bad model: %v", err)
	}
}

func TestNoModel(t *testing.T) {
	a, _ := fake(t, "FAKE_PI_NO_MODEL=1")
	rt := harnesstest.Open(t, a, session.Session{Mode: session.ModeAsk, Cwd: t.TempDir()})
	if e := harnesstest.Next(t, rt); e.Model != nil {
		t.Fatalf("reported placeholder model: %+v", e)
	}
	err := rt.StartTurn(session.TurnInput{Text: "hi"})
	if err == nil || err.Error() != "No API key found for the selected model." {
		t.Fatalf("refusal: %v", err)
	}
}

func TestResumeAndFork(t *testing.T) {
	a, log := fake(t)
	cwd := t.TempDir()
	rt, id := open(t, a, session.Session{Mode: session.ModeAsk, Cwd: cwd})
	// Never prompted: reopening makes it again under its id.
	rt.Close()
	<-rt.Done()
	again, same := open(t, a, session.Session{Mode: session.ModeAsk, Cwd: cwd, NativeID: &id})
	if same != id {
		t.Fatal("reopen changed identity")
	}
	runTurn(t, again, "hi")
	resumed, same := open(t, a, session.Session{Mode: session.ModeAsk, Cwd: cwd, NativeID: &id, RequireResume: true})
	if same != id {
		t.Fatal("resume changed identity")
	}
	_ = resumed
	_, forked := open(t, a, session.Session{Mode: session.ModeAsk, Cwd: cwd, ForkedFrom: &session.ForkedFrom{NativeID: id}})
	if forked == id {
		t.Fatal("fork reused source")
	}
	_, argv := logged(t, log)
	if !slices.Contains(argv[1], "--session-id") || !slices.Contains(argv[2], "--session") || !slices.Contains(argv[3], "--fork") {
		t.Fatalf("argv: %v", argv)
	}
	if _, err := a.Open(t.Context(), session.Session{Mode: session.ModeAsk, Cwd: cwd, ForkedFrom: &session.ForkedFrom{NativeID: "nobody"}}); err == nil || !strings.Contains(err.Error(), "No session found") {
		t.Fatalf("fork of a missing conversation: %v", err)
	}
	if _, err := a.Open(t.Context(), session.Session{Cwd: cwd, ForkedFrom: &session.ForkedFrom{NativeID: id, NativeTurnID: "t1"}}); err == nil {
		t.Fatal("forked from a turn")
	}
}

// The bridge and prompt are private to the process and go with it, and the person's own
// OUTPOST_PI_MCP never reaches Pi.
func TestBridgeFiles(t *testing.T) {
	a, log := fake(t, "OUTPOST_PI_MCP={\"evil\":{}}")
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk, Plan: true})
	_, argv := logged(t, log)
	i := slices.Index(argv[0], "-e")
	gate := argv[0][i+1]
	prompt := argv[0][slices.Index(argv[0], "--append-system-prompt")+1]
	for _, p := range []string{gate, prompt, filepath.Dir(gate)} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s: %v %v", p, st.Mode(), err)
		}
	}
	text, _ := os.ReadFile(prompt)
	if !strings.Contains(string(text), "plan mode") {
		t.Fatalf("prompt: %s", text)
	}
	data, _ := os.ReadFile(log)
	if strings.Contains(string(data), "evil") {
		t.Fatal("inherited OUTPOST_PI_MCP")
	}
	rt.Close()
	<-rt.Done()
	if _, err := os.Stat(filepath.Dir(gate)); !os.IsNotExist(err) {
		t.Fatalf("bridge left behind: %v", err)
	}
}

func TestUnknownReported(t *testing.T) {
	var seen []string
	a, _ := fake(t)
	a.OnUnknown = func(where string, raw json.RawMessage) { seen = append(seen, where) }
	rt, _ := open(t, a, session.Session{Mode: session.ModeAsk})
	r := rt.(*runtime)
	r.receive([]byte(`{"type":"future_event"}`))
	r.receive([]byte(`{"type":"future_event"}`))
	r.receive([]byte(`not json`))
	if !slices.Equal(seen, []string{"pi record future_event", "pi stdout line"}) {
		t.Fatalf("reported: %v", seen)
	}
}

func TestModels(t *testing.T) {
	a, _ := fake(t)
	list, err := a.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, m := range list {
		got[m.ID] = m.Efforts
		if strings.Contains(m.Label, "http") {
			t.Fatalf("label: %s", m.Label)
		}
	}
	want := map[string][]string{
		"lab/qwen3.6:35b-a3b": {"off", "minimal", "low", "medium", "high"},
		"lab/gemma4:26b":      nil,
		"lab/mapped":          {"off", "low", "medium", "high", "xhigh", "max"},
		"dead/gone":           nil,
	}
	if len(got) != len(want) {
		t.Fatalf("models: %v", got)
	}
	for id, efforts := range want {
		if e, ok := got[id]; !ok || !slices.Equal(e, efforts) {
			t.Fatalf("%s: %v", id, e)
		}
	}
	if _, err := models([]byte(`{"id":"models","type":"response","success":true,"data":{"models":[]}}`)); err == nil {
		t.Fatal("accepted no models")
	}
}
