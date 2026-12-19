//go:build unix

// They drive a stand-in CLI that is a script (testdata), so they need a Unix system.

package grok

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/harnesstest"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

func fixture(t *testing.T, extra ...string) *Adapter {
	t.Helper()
	return &Adapter{Env: harnesstest.Env(t, "testdata/fakecli", extra...), OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown shape: %s", where) }}
}

// connect opens s and reads the session's identity.
func connect(t *testing.T, a *Adapter, s session.Session) session.Runtime {
	t.Helper()
	if s.Cwd == "" {
		s.Cwd = testdir.New(t)
	}
	rt := harnesstest.Open(t, a, s)
	if e := harnesstest.Next(t, rt); e.NativeSessionID == nil || *e.NativeSessionID == "" {
		t.Fatalf("missing identity: %+v", e)
	}
	return rt
}

// items is the last state of each item in events as "type status body", in the order the
// items first appeared, with text and reasoning left out.
func items(events []session.AdapterEvent) (order []string, last map[string]string) {
	return harnesstest.Items(events, "assistant_message", "reasoning")
}

func end(t *testing.T, events []session.AdapterEvent) session.AdapterEvent {
	t.Helper()
	e := events[len(events)-1]
	if e.Kind != session.EventTurnEnded {
		t.Fatalf("not a turn's end: %+v", e)
	}
	return e
}

// report asks the stand-in what state its session is in.
func report(t *testing.T, rt session.Runtime) string {
	t.Helper()
	events := harnesstest.Turn(t, rt, "report")
	if e := end(t, events); e.Status != session.TurnCompleted {
		t.Fatalf("report: %+v", e)
	}
	return harnesstest.Said(events)
}

func TestOpenResumeAndSignedOut(t *testing.T) {
	a := fixture(t)
	local := []string{"/opt/outpost-host", "mcp", "--socket", "/run/mcp.sock"}
	rt := connect(t, a, session.Session{Mode: session.ModeAsk, LocalMCP: local, MCPURL: "https://outpost.example/mcp", Instructions: "Be brief."})
	// Outpost's servers go by names the person's own configuration will not have taken.
	if got := report(t, rt); !strings.Contains(got, "servers=outpost-session-local,outpost-session ") || !strings.Contains(got, "launch=") {
		t.Fatalf("new session: %s", got)
	}
	details, err := rt.(*acp.Runtime).Inspect(t.Context())
	if err != nil || len(details.MCPServers) != 2 || details.MCPServers[0].Name != "outpost-session-local" || details.MCPServers[1].Name != "outpost-session" {
		t.Fatalf("inspect: %+v %v", details, err)
	}
	// The session's instructions are Grok's rules; without any, what every harness is told.
	if got := harnesstest.Said(harnesstest.Turn(t, rt, "rules")); got != "Be brief." {
		t.Fatalf("rules: %q", got)
	}
	if got := harnesstest.Said(harnesstest.Turn(t, connect(t, a, session.Session{Mode: session.ModeAsk}), "rules")); got != session.ClientNotes {
		t.Fatalf("default rules: %q", got)
	}
	// /context does nothing over ACP and /always-approve belongs to the mode picker.
	list, _ := rt.(*acp.Runtime).ComposerCommands()
	var tokens []string
	for _, c := range list {
		tokens = append(tokens, c.Token+" "+c.ArgumentHint)
	}
	if !slices.Equal(tokens, []string{"/compact ", "/review [focus]"}) {
		t.Fatalf("commands: %q", tokens)
	}

	// Resume answers with the id under _meta. It must be the one asked for.
	sid := "original"
	s := session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk, NativeID: &sid, RequireResume: true}
	resumed, err := a.Open(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	if id := harnesstest.Next(t, resumed).NativeSessionID; id == nil || *id != sid {
		t.Fatal("resume lost identity")
	}
	resumed.Close()
	if _, err := fixture(t, "WRONG_RESUME=1").Open(t.Context(), s); err == nil {
		t.Fatal("accepted another session's identity")
	}
	// A conversation with history that Grok cannot open is an error, in Grok's words.
	if _, err := fixture(t, "FAKE_GROK_HELD=1").Open(t.Context(), s); err == nil || !strings.HasSuffix(err.Error(), "This conversation is open in another Grok process.") {
		t.Fatalf("held elsewhere: %v", err)
	}
	if _, err := fixture(t, "FAKE_GROK_LOST=1").Open(t.Context(), s); err == nil || !strings.Contains(err.Error(), "session not found") {
		t.Fatalf("lost with history: %v", err)
	}
	// One in which nothing was said yet is made again.
	s.RequireResume = false
	again := connect(t, fixture(t, "FAKE_GROK_LOST=1"), s)
	if got := report(t, again); !strings.Contains(got, "mode=default") {
		t.Fatalf("remade session: %s", got)
	}
	s.NativeID, s.RequireResume = nil, true
	if _, err := a.Open(t.Context(), s); err == nil {
		t.Fatal("started a new conversation in place of one with history")
	}
	// Signed out, Grok still answers initialize; it lists no cached token.
	var failure *session.Failure
	_, err = fixture(t, "FAKE_GROK_SIGNED_OUT=1").Open(t.Context(), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk})
	if !errors.As(err, &failure) || failure.Class != "permission" || !strings.Contains(failure.Message, "grok login --device-code") {
		t.Fatalf("signed out: %v", err)
	}
	if _, err := fixture(t, "FAKE_GROK_VERSION=2.0.14").Open(t.Context(), session.Session{Cwd: testdir.New(t), Mode: session.ModeAsk}); err == nil || !strings.Contains(err.Error(), "2.0.15") {
		t.Fatalf("old CLI: %v", err)
	}
	if !SupportsACP("2.0.15") || !SupportsACP("2.1.0") || SupportsACP("2.0.14") || SupportsACP("") {
		t.Fatal("version gate")
	}
}

// Each permission mode is a launch flag, a session parameter or a session mode, and the two
// that are not launch flags change on an open session.
func TestPermissionModes(t *testing.T) {
	for _, tc := range []struct {
		mode string
		plan bool
		want string
	}{
		{session.ModeAsk, false, "mode=default yolo=False auto=False"},
		{session.ModeAcceptEdits, false, "mode=default yolo=False auto=False"},
		{session.ModeAuto, false, "mode=default yolo=False auto=True"},
		{session.ModeFullAccess, false, "mode=default yolo=True auto=False"},
		{session.ModeAsk, true, "mode=plan yolo=False auto=False"},
		{session.ModeFullAccess, true, "mode=plan yolo=True auto=False"},
		{"a mode from the future", false, "mode=default yolo=False auto=False"}, // asks first
	} {
		rt := connect(t, fixture(t), session.Session{Mode: tc.mode, Plan: tc.plan})
		launch := map[string]string{session.ModeAcceptEdits: "acceptEdits", session.ModeAuto: "auto"}[tc.mode]
		// A session opened in the mode it wants never needs /always-approve.
		if got := report(t, rt); !strings.HasPrefix(got, tc.want) || !strings.HasSuffix(got, "toggles=None launch="+launch) {
			t.Errorf("%s plan=%v: %s", tc.mode, tc.plan, got)
		}
	}

	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	for _, step := range []struct {
		cfg  session.Config
		want string
	}{
		{session.Config{Mode: session.ModeFullAccess}, "mode=default yolo=True auto=False model=grok-4.7 effort=high servers= toggles=1"},
		{session.Config{Mode: session.ModeFullAccess}, "mode=default yolo=True auto=False model=grok-4.7 effort=high servers= toggles=1"},
		{session.Config{Mode: session.ModeFullAccess, Plan: true}, "mode=plan yolo=True auto=False model=grok-4.7 effort=high servers= toggles=1"},
		{session.Config{Mode: session.ModeAsk}, "mode=default yolo=False auto=False model=grok-4.7 effort=high servers= toggles=2"},
		// The process was not started for accept-edits. Until the service restarts it, it asks.
		{session.Config{Mode: session.ModeAcceptEdits}, "mode=default yolo=False auto=False model=grok-4.7 effort=high servers= toggles=2"},
	} {
		if err := rt.Configure(step.cfg); err != nil {
			t.Fatal(err)
		}
		// The command that switches full access is not a turn: report's is the only one.
		if got := report(t, rt); got != step.want+" launch=" {
			t.Errorf("%+v: %s", step.cfg, got)
		}
	}

	// A process started to approve edits by itself must not run a turn for a mode that asks.
	rt = connect(t, fixture(t), session.Session{Mode: session.ModeAcceptEdits})
	if err := rt.Configure(session.Config{Mode: session.ModeAsk}); err != nil {
		t.Fatal(err)
	}
	if err := rt.StartTurn(session.TurnInput{Text: "report"}); err == nil || !strings.Contains(err.Error(), "restarted") {
		t.Fatalf("a turn ran in a more permissive process: %v", err)
	}

	// A resumed session may have been left in full access, and Grok does not say: it is told.
	sid := "original"
	rt = connect(t, fixture(t, "FAKE_GROK_LEFT_YOLO=1"), session.Session{Mode: session.ModeAsk, NativeID: &sid})
	if got := report(t, rt); !strings.Contains(got, "yolo=False") || !strings.Contains(got, "toggles=1 ") {
		t.Fatalf("resumed: %s", got)
	}
	if got := report(t, rt); !strings.Contains(got, "toggles=1 ") {
		t.Fatalf("told again: %s", got)
	}
}

// Model and effort are session options. Their own notifications run one change behind, so the
// answer to the request is what is believed.
func TestModelAndEffort(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	composer, auto, low, xhigh, unset := "composer-2.5", "default", "low", "xhigh", ""
	for _, tc := range []struct {
		cfg  session.Config
		want string
	}{
		{session.Config{Model: &composer, Effort: &low}, "model=composer-2.5 effort=low"},
		{session.Config{Model: &composer, Effort: &xhigh}, "model=composer-2.5 effort=xhigh"},
		// Auto has no effort option: the effort chosen for another model is left, not refused.
		{session.Config{Model: &auto, Effort: &low}, "model=default effort=high"},
		// A model starts at its own default effort, so the choice is made again after it.
		{session.Config{Model: &composer, Effort: &low}, "model=composer-2.5 effort=low"},
		{session.Config{Model: &unset, Effort: &unset}, "model=grok-4.7 effort=high"},
	} {
		tc.cfg.Mode = session.ModeAsk
		if err := rt.Configure(tc.cfg); err != nil {
			t.Fatal(err)
		}
		if got := report(t, rt); !strings.Contains(got, tc.want+" ") {
			t.Errorf("want %s: %s", tc.want, got)
		}
	}
}

func TestTurn(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
	events := harnesstest.Turn(t, rt, "work")
	if got := harnesstest.Said(events); got != "I'll fix it. Done: add returns 5." {
		t.Fatalf("said %q", got)
	}
	var title string
	var context []session.ContextUsage
	for _, e := range events {
		if e.Title != nil {
			title = *e.Title
		}
		if e.ContextUsage != nil {
			context = append(context, *e.ContextUsage)
		}
	}
	if title != "Fix calc.py add bug and verify" {
		t.Errorf("title %q", title)
	}
	// After each tool call, and with the turn's end: the model's own window.
	if !slices.Equal(context, []session.ContextUsage{{Used: 27991, Window: 256000}, {Used: 28745, Window: 256000}, {Used: 26488, Window: 256000}}) {
		t.Errorf("context: %+v", context)
	}
	// Grok counts cached tokens in its input.
	if e := end(t, events); e.Status != session.TurnCompleted || e.Usage == nil || *e.Usage != (session.Usage{Input: 23046, Output: 239, CacheRead: 107520, CacheWrite: 1000, Reasoning: 88}) {
		t.Errorf("turn end: %+v %+v", e, e.Usage)
	}

	order, got := items(events)
	key := func(n int) string {
		return fmt.Sprintf("call-14aff42a-3b8b-4cd4-9389-124884014e4d-%d%%0Afc_0e972f39-3624-9415-8185-d44455b0752%d_0", n, n)
	}
	hunk := `@@ -2,1 +2,1 @@\n-    return a - b\n+    return a + b\n`
	want := []struct{ key, item string }{
		{key(0), `tool completed {"input":{"target_file":"/repo/calc.py"},"isError":false,"name":"Read","output":"1→def add(a, b):\n    return a - b\n","server":null}`},
		{key(1), `file_change completed {"changes":[{"diff":"` + hunk + `","kind":"update","path":"/repo/calc.py"}]}`},
		{key(2), `command completed {"background":false,"command":"python3 -c 'import calc; print(calc.add(2,3))'","description":"Run calc.add(2, 3)","exitCode":0,"output":"5\n","outputTruncated":false}`},
		// Grok calls a command that exited 3 completed.
		{key(3), `command failed {"background":false,"command":"echo to-err \u003e\u00262; exit 3","description":"Write stderr and exit 3","exitCode":3,"output":"to-err\n","outputTruncated":false}`},
		// The search of the tool catalogue (4) is not shown; the call it led to is the server's tool.
		{key(5), `tool completed {"input":{"limit":3},"isError":false,"name":"sessions_list","output":"3 sessions","server":"outpost-session-local"}`},
		{key(6), `tool failed {"input":{},"isError":true,"name":"always_fails","output":"boom: deliberate failure","server":"probe"}`},
		// The to-do list is the plan update, not the tool call (7) that also carried it.
		{"plan", `plan running {"steps":[{"status":"completed","text":"Fix add"},{"status":"in_progress","text":"Verify the fix"}]}`},
		{key(8), `web_search completed {"query":"agent client protocol","results":[]}`},
		{key(9), `web_search completed {"query":"https://example.com","results":[]}`},
		{key(10), `file_change completed {"changes":[{"diff":"","kind":"delete","path":"/repo/old.txt"}]}`},
		{key(11), `tool completed {"input":{"path":"/repo","pattern":"TODO"},"isError":false,"name":"Search","output":"/repo/multi.py:2:     value = 1  # TODO one\n","server":null}`},
		{key(12), `file_change completed {"changes":[{"diff":"one","kind":"add","path":"/repo/one.txt"}]}`},
		// Known only from the update that said it failed.
		{key(13), `file_change failed {"changes":[{"diff":"","kind":"update","path":"/repo/calc.py"}],"error":"old_string was not found in the file"}`},
	}
	if len(order) != len(want) {
		t.Fatalf("items: %q", order)
	}
	for i, w := range want {
		k := order[i]
		if strings.ContainsAny(k, "\n") {
			t.Errorf("item key %q has a newline", k)
		}
		if strings.HasPrefix(w.key, "call-") && k != w.key {
			t.Errorf("item %d is %q, want %q", i, k, w.key)
		}
		if got[k] != w.item {
			t.Errorf("item %d:\n got %s\nwant %s", i, got[k], w.item)
		}
	}

	// A command still running shows what it has printed so far, and no exit code: the 0 Grok
	// sends with it means nothing.
	var running []string
	for _, e := range events {
		if e.Item != nil && e.Item.Key == key(2) && e.Item.Status == session.ItemRunning {
			running = append(running, string(e.Item.Body))
		}
	}
	if n := len(running); n != 3 || running[n-1] != `{"background":false,"command":"python3 -c 'import calc; print(calc.add(2,3))'","description":"Run calc.add(2, 3)","exitCode":null,"output":"5\n","outputTruncated":false}` {
		t.Errorf("running command: %q", running)
	}
}

func TestApproval(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	ask := func() *session.RequestOpen {
		t.Helper()
		if err := rt.StartTurn(session.TurnInput{Text: "ask-edit"}); err != nil {
			t.Fatal(err)
		}
		return harnesstest.Until(t, rt, func(e session.AdapterEvent) bool { return e.Request != nil }).Request
	}
	req := ask()
	var detail struct{ Paths []string }
	_ = json.Unmarshal(req.Detail, &detail)
	var decisions []string
	for _, o := range req.Options {
		decisions = append(decisions, o.Decision)
	}
	if req.Kind != "file_change" || !slices.Equal(detail.Paths, []string{"/repo/calc.py"}) || !slices.Equal(decisions, []string{"accept", "accept_session", "decline", "cancel"}) {
		t.Fatalf("request: %+v %s", req, req.Detail)
	}
	if err := rt.Answer(req.Key, session.Answer{Decision: "accept_session"}); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	if _, got := items(events); harnesstest.Said(events) != "perm:allow-edits-session" || !strings.HasPrefix(got[itemKey("call-14aff42a-3b8b-4cd4-9389-124884014e4d-1\nfc_0e972f39-3624-9415-8185-d44455b07521_0")], "file_change completed ") {
		t.Fatalf("allowed: %q %v", harnesstest.Said(events), got)
	}

	// Saying no ends Grok's turn as cancelled. The call is declined; the turn was not
	// interrupted, and did not fail.
	req = ask()
	if err := rt.Answer(req.Key, session.Answer{Decision: "decline"}); err != nil {
		t.Fatal(err)
	}
	events = harnesstest.Rest(t, rt, false)
	order, got := items(events)
	if len(order) != 1 || !strings.HasPrefix(got[order[0]], `file_change declined {"changes":[{"diff":"@@ -2,1 +2,1 @@`) || strings.Contains(got[order[0]], "error") {
		t.Fatalf("declined call: %v", got)
	}
	if e := end(t, events); e.Status != session.TurnCompleted || e.Failure != nil {
		t.Fatalf("declined turn: %+v", e)
	}

	// "Deny and stop" is the person stopping the turn.
	req = ask()
	if err := rt.Answer(req.Key, session.Answer{Decision: "cancel"}); err != nil {
		t.Fatal(err)
	}
	if e := end(t, harnesstest.Rest(t, rt, false)); e.Status != session.TurnInterrupted {
		t.Fatalf("stopped turn: %+v", e)
	}
	if got := report(t, rt); !strings.Contains(got, "mode=default") {
		t.Fatalf("the session did not go on: %s", got)
	}
}

func TestInterruptClosesTheRunningCall(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
	if err := rt.StartTurn(session.TurnInput{Text: "hold"}); err != nil {
		t.Fatal(err)
	}
	harnesstest.Until(t, rt, func(e session.AdapterEvent) bool {
		return e.Item != nil && e.Item.Type == "command" && strings.Contains(string(e.Item.Body), `"description":"Sleep 30 seconds in foreground"`)
	})
	if err := rt.Interrupt(); err != nil {
		t.Fatal(err)
	}
	events := harnesstest.Rest(t, rt, false)
	// Grok sends no last update for the call it cut off. What it was is not lost with it.
	order, got := items(events)
	if len(order) != 1 || got[order[0]] != `command interrupted {"background":false,"command":"sleep 30","description":"Sleep 30 seconds in foreground","exitCode":null,"output":"","outputTruncated":false}` {
		t.Fatalf("dangling call: %v", got)
	}
	if e := end(t, events); e.Status != session.TurnInterrupted {
		t.Fatalf("turn: %+v", e)
	}
}

// A command the turn ended without: Grok's last word on it was a snapshot whose exit code of 0
// means nothing, so none is given.
func TestDanglingCommandHasNoExitCode(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess})
	order, got := items(harnesstest.Turn(t, rt, "dangle"))
	if len(order) != 1 || !strings.HasPrefix(got[order[0]], "command ") || !strings.Contains(got[order[0]], `"exitCode":null`) || !strings.Contains(got[order[0]], `"output":"go"`) {
		t.Fatalf("dangling command: %v", got)
	}
}

func TestItemKeysAreDistinct(t *testing.T) {
	if a, b := itemKey("a\nb/c"), itemKey("a/b\nc"); a == b || strings.ContainsAny(a+b, "\n") {
		t.Fatalf("%q %q", a, b)
	}
	if a, b := itemKey("a\nb"), itemKey("a%0Ab"); a == b {
		t.Fatalf("%q %q", a, b)
	}
}

// /always-approve is the adapter's to send. As a message it would take full access without
// the session's mode knowing.
func TestAlwaysApproveIsNotAMessage(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	if err := rt.StartTurn(session.TurnInput{Text: "/always-approve on"}); err == nil || !strings.Contains(err.Error(), "permission mode") {
		t.Fatalf("sent: %v", err)
	}
	if got := report(t, rt); !strings.Contains(got, "yolo=False") {
		t.Fatalf("after a refused command: %s", got)
	}
}

func TestFailureClasses(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeAsk})
	for word, want := range map[string]session.Failure{
		"fail-limit":  {Class: "usage_limit", Message: "GPT-5.4 Mini is not included in your weekly usage: Buy credits or switch to a Grok model to continue."},
		"fail-auth":   {Class: "permission", Message: signedOut().Message},
		"fail-net":    {Class: "transport", Message: "Connection failed repeatedly"},
		"fail-filter": {Class: "provider", Message: "The provider refused this content."},
	} {
		e := end(t, harnesstest.Turn(t, rt, word))
		if e.Status != session.TurnFailed || e.Failure == nil || *e.Failure != want {
			t.Errorf("%s: %+v %+v", word, e, e.Failure)
		}
	}
}

func TestUnknownShapesReported(t *testing.T) {
	a := fixture(t)
	var seen []string // written on the reader's goroutine before the turn's end is sent
	a.OnUnknown = func(where string, _ json.RawMessage) { seen = append(seen, where) }
	rt := connect(t, a, session.Session{Mode: session.ModeAsk})
	if e := end(t, harnesstest.Turn(t, rt, "odd")); e.Status != session.TurnCompleted {
		t.Fatal(e)
	}
	want := []string{
		"grok notification _x.ai/session_notification brand_new_kind",
		"grok notification _x.ai/brand/new",
		"grok update mystery_update",
		"grok request _x.ai/unasked",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("reported %q", seen)
	}
}

func TestModelsUpdateRefreshesThePicker(t *testing.T) {
	a := fixture(t)              // fails on any unknown shape
	var pushed [][]catalog.Model // written on the reader's goroutine before the turn's end is sent
	a.OnModels = func(m []catalog.Model) { pushed = append(pushed, m) }
	rt := connect(t, a, session.Session{Mode: session.ModeAsk})
	if e := end(t, harnesstest.Turn(t, rt, "models-update")); e.Status != session.TurnCompleted {
		t.Fatal(e)
	}
	// The empty push is not passed on; the other provider's model is left out, as in Models.
	if len(pushed) != 1 {
		t.Fatalf("pushed %d lists", len(pushed))
	}
	var got []string
	for _, m := range pushed[0] {
		got = append(got, m.ID+" "+m.Label+map[bool]string{true: " default"}[m.Default])
	}
	if !slices.Equal(got, []string{"default Auto", "grok-5 Grok 5 default"}) {
		t.Fatalf("models: %q", got)
	}
}

func TestCatalog(t *testing.T) {
	a := fixture(t)
	models, err := a.Models(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Another provider's model is listed by Grok and fails on a standard plan: it is left out.
	var got []string
	for _, m := range models {
		got = append(got, m.ID+" "+m.Label+" "+strings.Join(m.Efforts, ",")+map[bool]string{true: " default"}[m.Default])
	}
	if !slices.Equal(got, []string{"default Auto ", "grok-4.7 Grok 4.7 low,medium,high,xhigh default", "composer-2.5 Composer 2.5 "}) {
		t.Fatalf("models: %q", got)
	}
	u, err := a.Usage(t.Context())
	if err != nil || u.Plan != "Premium" || len(u.Limits) != 1 {
		t.Fatalf("usage: %+v %v", u, err)
	}
	if l := u.Limits[0]; l.ID != "weekly" || l.Label != "Weekly" || l.UsedPercent != 4.51 || l.ResetsAt != "2026-12-15T16:15:05Z" || l.WindowSeconds != 604800 {
		t.Fatalf("limit: %+v", l)
	}
	// No sign-in file: the plan is still shown, and stays per machine.
	if u.AccountKey != "" {
		t.Fatalf("account key without a sign-in: %q", u.AccountKey)
	}
	if u, err := usage([]byte(`{"kind":"apiKey"}`)); err != nil || u.Reason != "unsupported" || len(u.Limits) != 0 {
		t.Fatalf("no plan: %+v %v", u, err)
	}
	var failure *session.Failure
	if _, err := fixture(t, "FAKE_GROK_SIGNED_OUT=1").Usage(t.Context()); !errors.As(err, &failure) {
		t.Fatalf("signed out: %v", err)
	}
}

func TestUsageSeat(t *testing.T) {
	home := testdir.New(t)
	auth := filepath.Join(home, "auth.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(auth, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		u, err := fixture(t, "GROK_AUTH_PATH="+auth).Usage(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return u.AccountKey
	}
	write(`{"cursor::api_key":{"user_id":"key-user"},"cursor::session":{"user_id":"person"}}`)
	want := catalog.AccountKey(session.HarnessGrok, "person", "person")
	if read() != want {
		t.Fatalf("session seat: %q", read())
	}
	// The same file read again is the same seat. A second person is not.
	if read() != want {
		t.Fatal("seat changed")
	}
	write(`{"cursor::session":{"user_id":"other"}}`)
	if read() == want || read() == "" {
		t.Fatal("a different sign-in stayed on the first seat")
	}
	// No session entry, and the API key is not a plan: nothing to group on.
	write(`{"cursor::api_key":{"user_id":"key-user"}}`)
	if read() != "" {
		t.Fatalf("api key counted as a seat: %q", read())
	}
	write(`{"xai::login":{"user_id":"person"}}`)
	if read() != want {
		t.Fatal("a lone non-key login was not the seat")
	}
	write(`{"a":{"user_id":"one"},"b":{"user_id":"two"}}`)
	if read() != "" {
		t.Fatal("two logins were merged")
	}
}

// A goal is one item from the turn that sets it to the turn that completes it, kept up to date
// by both of Grok's notifications, and each end of it is a divider where it stopped. The frames
// are a recorded session's: set, a turn Grok added, paused, resumed, complete.
func TestGoal(t *testing.T) {
	rt := connect(t, fixture(t), session.Session{Mode: session.ModeFullAccess}) // any unknown shape fails the test
	const objective = `"objective":"Check every 20 seconds whether ready.txt exists. The goal is met only when it exists."`
	goal := func(status, rest string) string { return "goal " + status + ` {"continuations":` + rest + `}` }
	var all []session.AdapterEvent
	var states []string // every state the goal's item was reported in
	turn := func(events []session.AdapterEvent, said string) {
		t.Helper()
		if e := end(t, events); e.Status != session.TurnCompleted {
			t.Fatalf("turn end: %+v", e)
		}
		if got := harnesstest.Said(events); got != said {
			t.Errorf("said %q, want %q", got, said)
		}
		all = append(all, events...)
	}

	// The turn that sets it, and then one Grok starts by itself to go on.
	turn(harnesstest.Turn(t, rt, "/goal"), "I'll check for the file. Not there yet.")
	turn(harnesstest.Rest(t, rt, true), "Still waiting.")
	// Paused and resumed by the person, and the turn that completes it.
	turn(harnesstest.Turn(t, rt, "/goal pause"), "")
	turn(harnesstest.Turn(t, rt, "/goal resume"), "")
	turn(harnesstest.Rest(t, rt, true), "ready.txt exists.")

	order, last := items(all)
	var goals, ends []string
	for _, k := range order {
		switch {
		case strings.HasPrefix(last[k], "goal_end "):
			ends = append(ends, last[k])
		case strings.HasPrefix(last[k], "goal "):
			goals = append(goals, k)
		case strings.HasPrefix(last[k], "command "):
		default:
			// CreateGoal and UpdateGoal are not steps of their own.
			t.Errorf("item %q: %s", k, last[k])
		}
	}
	if len(goals) != 1 || !strings.HasPrefix(goals[0], "goal:") {
		t.Fatalf("goal items: %q in %q", goals, order)
	}
	for _, e := range all {
		if e.Item != nil && e.Item.Key == goals[0] {
			states = append(states, e.Item.Type+" "+e.Item.Status+" "+strings.Replace(string(e.Item.Body), objective+",", "", 1))
		}
	}
	wantStates := []string{
		goal("running", `0,"elapsedMs":0,"status":"active","tokensUsed":0`),
		goal("running", `0,"elapsedMs":174,"phase":"executing","status":"active","tokensUsed":0`),
		goal("running", `0,"elapsedMs":174,"phase":"executing","status":"active","tokensUsed":1706`), // once: the repeat says nothing new
		goal("running", `1,"elapsedMs":19483,"phase":"executing","status":"active","tokensUsed":2002`),
		goal("running", `1,"elapsedMs":19483,"phase":"executing","status":"active","tokensUsed":3211`),
		// goal_updated says which pause it is, and the notification after it does not take that away.
		goal("interrupted", `1,"elapsedMs":60986,"phase":"idle","status":"user_paused","tokensUsed":5732`),
		goal("interrupted", `2,"elapsedMs":60986,"phase":"idle","status":"user_paused","tokensUsed":5732`),
		goal("running", `2,"elapsedMs":60990,"phase":"executing","status":"active","tokensUsed":5732`),
		goal("running", `3,"elapsedMs":61011,"phase":"executing","status":"active","tokensUsed":5732`),
		goal("completed", `3,"elapsedMs":90737,"phase":"idle","status":"complete","tokensUsed":8050`),
	}
	if !slices.Equal(states, wantStates) {
		t.Errorf("the goal's states:\n got %s\nwant %s", strings.Join(states, "\n     "), strings.Join(wantStates, "\n     "))
	}
	wantEnds := []string{
		`goal_end completed {"continuations":2,"elapsedMs":60986,"end":"paused",` + objective + `}`,
		`goal_end completed {"continuations":3,"elapsedMs":90737,"end":"complete",` + objective + `}`,
	}
	if !slices.Equal(ends, wantEnds) {
		t.Errorf("the goal's ends:\n got %q\nwant %q", ends, wantEnds)
	}
	// The session goes on after it.
	if got := report(t, rt); !strings.Contains(got, "mode=default") {
		t.Fatalf("the session did not go on: %s", got)
	}
}

func TestGoalTurn(t *testing.T) {
	for id, want := range map[string]string{
		"notifications-goal-35056c7a-71d2-47a5-961b-159f9d7c10a2": "remote-turn-35056c7a-71d2-47a5-961b-159f9d7c10a2",
		"notifications-goal-": "", "387a7f96-8aa8-46c8-aa43-ba4358e592f9": "", "": "",
	} {
		if got := ownTurn(id); got != want {
			t.Errorf("ownTurn(%q) = %q, want %q", id, got, want)
		}
	}
}
