//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

type cliRig struct {
	t     *testing.T
	ctx   context.Context
	store *session.Store
	svc   *session.Service
	a     *Adapter
	log   string
	n     int
}

func newCLIRig(t *testing.T, extra ...string) *cliRig {
	t.Helper()
	dir := testdir.New(t)
	fake, _ := filepath.Abs("testdata/fakecli")
	store, err := session.Open(filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	log := filepath.Join(dir, "cli.log")
	env := []string{"HOME=" + dir, "PATH=" + fake + ":/usr/bin:/bin", "FAKE_CLAUDE_LOG=" + log,
		"ANTHROPIC_API_KEY=sk-should-never-reach-the-cli", "CLAUDE_CODE_OAUTH_TOKEN=nor-this"}
	env = append(env, extra...)
	a := &Adapter{Env: func() []string { return env }, InterruptGrace: 150 * time.Millisecond, Logf: t.Logf,
		OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown shape from the fake CLI: %s", where) }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	if err := os.Mkdir(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &cliRig{t: t, ctx: ctx, store: store, svc: session.New(store, a), a: a, log: log}
}

func (r *cliRig) cmd(sessionID, op string, args any) {
	r.t.Helper()
	r.n++
	raw, _ := json.Marshal(args)
	if _, err := r.svc.Execute(r.ctx, session.Command{ID: op + string(rune('a'+r.n)), SessionID: sessionID, Op: op, Args: raw}); err != nil {
		r.t.Fatalf("%s: %v", op, err)
	}
}

func (r *cliRig) until(id, what string, pred func(*session.Session) bool) *session.Session {
	r.t.Helper()
	sub, _, _, err := r.svc.Watch(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	defer sub.Close()
	for {
		s, _ := r.store.Session(r.ctx, id)
		if s != nil && pred(s) {
			return s
		}
		select {
		case <-sub.C:
		case <-r.ctx.Done():
			r.t.Fatalf("timed out waiting for %s; session is %+v", what, s)
		}
	}
}

func (r *cliRig) launches() []map[string]any {
	data, _ := os.ReadFile(r.log)
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// The real adapter, a real process, and the session service on top: a prompt, a streamed reply,
// an approval, and the end of the turn.
func TestASessionThroughTheCLI(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_1"
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": cwd, "mode": session.ModeAsk, "model": "m-9",
		"prompt": "the files", "messageId": "11111111-2222-4333-8444-555555555555"})
	s := r.until(id, "an approval to be needed", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	if s.NativeID == nil || s.PendingRequest == nil || s.PendingRequest.Kind != "command" {
		t.Fatalf("waiting session: %+v", s)
	}
	// Until the agent names the conversation, it is called by the first thing asked.
	if s.Title == nil || *s.Title != "the files" || s.TitleBy != "prompt" {
		t.Fatalf("the first title: %v by %q", s.Title, s.TitleBy)
	}

	launch := r.launches()[0]
	argv := strings.Join(toStrings(launch["argv"]), " ")
	for _, want := range []string{"-p --input-format stream-json --output-format stream-json --verbose", "--include-partial-messages", "--replay-user-messages",
		"--permission-prompt-tool stdio", "--permission-mode default", "--allow-dangerously-skip-permissions",
		"--append-system-prompt You are running inside Outpost.",
		"--session-id " + *s.NativeID, "--model m-9"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q: %s", want, argv)
		}
	}
	// The user's own settings (a gateway, telemetry) must load: no --setting-sources.
	if strings.Contains(argv, "--setting-sources") {
		t.Errorf("argv limits setting sources: %s", argv)
	}
	if launch["cwd"] != cwd || len(toStrings(launch["leaked"])) != 0 {
		t.Fatalf("launched in %v with keys %v", launch["cwd"], launch["leaked"])
	}

	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	s = r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	// Claude Code named it in its transcript; that replaces the prompt.
	if s.Title == nil || *s.Title != "Listing the files" || s.TitleBy != "harness" {
		t.Fatalf("the agent's title: %v by %q", s.Title, s.TitleBy)
	}
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	var got []string
	for _, it := range items {
		got = append(got, it.Type+":"+it.Status)
	}
	want := "user_message:completed assistant_message:completed command:completed request:completed"
	if strings.Join(got, " ") != want {
		t.Fatalf("items: %v", got)
	}
	var reply, command map[string]any
	_ = json.Unmarshal(items[1].Body, &reply)
	_ = json.Unmarshal(items[2].Body, &command)
	if reply["text"] != "Looking at the files" || reply["streaming"] != false || command["output"] != "a.txt\nb.txt" {
		t.Fatalf("reply %v, command %v", reply, command)
	}
	// The echo of our own prompt did not become a second message.
	if items[0].ID != "11111111-2222-4333-8444-555555555555" {
		t.Fatalf("the prompt is item %q", items[0].ID)
	}
	// Asked of the CLI once the turn was over, and kept on the session for the context wheel.
	s = r.until(id, "the context in use", func(s *session.Session) bool { return s.ContextUsage != nil })
	if *s.ContextUsage != (session.ContextUsage{Used: 30000, Window: 200000}) {
		t.Fatalf("context usage: %+v", *s.ContextUsage)
	}
	turns, _ := r.store.Turns(r.ctx, id)
	if len(turns) != 1 || turns[0].Usage == nil || turns[0].Usage.Input != 7 {
		t.Fatalf("turn: %+v", turns[0])
	}

	// A second turn uses the same process; a denied command is reported as failed.
	r.cmd(id, "turn.send", map[string]any{"text": "again"})
	s = r.until(id, "the second approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "decline", "feedback": "not now"})
	r.until(id, "the second turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	if n := len(r.launches()); n != 1 {
		t.Fatalf("%d processes for one session", n)
	}
	items, _ = r.store.Items(r.ctx, id, 0, 50)
	if last := items[len(items)-2]; last.Type != "command" || last.Status != session.ItemFailed {
		t.Fatalf("the denied command is %s:%s", last.Type, last.Status)
	}
}

// An interrupt the CLI acknowledges and then says nothing about still ends the turn.
func TestAnInterruptAlwaysEndsTheTurn(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_2"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "hang"})
	r.until(id, "the reply to arrive", func(s *session.Session) bool {
		items, _ := r.store.Items(r.ctx, id, 0, 10)
		return s.Status == session.StatusRunning && len(items) == 2 && items[1].Status == session.ItemCompleted
	})
	if argv := strings.Join(toStrings(r.launches()[0]["argv"]), " "); !strings.Contains(argv, "--permission-mode bypassPermissions") {
		t.Fatalf("a session with no mode given is not full access: %s", argv)
	}
	r.cmd(id, "turn.interrupt", nil)
	r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	turns, _ := r.store.Turns(r.ctx, id)
	if turns[0].Status != session.TurnInterrupted {
		t.Fatalf("the turn ended as %s", turns[0].Status)
	}
	// The process is still there for the next prompt, and deleting the session ends it.
	r.cmd(id, "turn.send", map[string]any{"text": "next"})
	r.until(id, "the next turn", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	if n := len(r.launches()); n != 1 {
		t.Fatalf("%d processes after an interrupt", n)
	}
	r.cmd(id, "session.delete", nil)
}

func TestCompletingASessionStopsTheCLIAndResumesItsConversation(t *testing.T) {
	r := newCLIRig(t)
	defer r.svc.Close()
	exits := make(chan struct{}, 2)
	r.a.Spawn = func(string) ([]string, func(int), func()) {
		return nil, func(int) {}, func() { exits <- struct{}{} }
	}
	const id = "ses_complete"
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": cwd, "prompt": "first"})
	first := r.until(id, "the first approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	// The stand-in writes its transcript when its first turn ends.
	r.cmd(id, "request.answer", map[string]any{"requestId": first.PendingRequest.ID, "decision": "accept"})
	r.until(id, "the saved first turn", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	r.cmd(id, "turn.send", map[string]any{"text": "hang"})
	r.until(id, "the running turn", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "session.archive", nil)
	select {
	case <-exits:
	case <-r.ctx.Done():
		t.Fatal("completion did not stop the Claude Code process")
	}
	r.cmd(id, "session.archive", map[string]any{"archived": false})
	if n := len(r.launches()); n != 1 {
		t.Fatalf("reopening started a process: %d launches", n)
	}
	r.cmd(id, "turn.send", map[string]any{"text": "follow-up"})
	second := r.until(id, "the follow-up approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	launches := r.launches()
	if len(launches) != 2 || *second.NativeID != *first.NativeID {
		t.Fatalf("follow-up did not resume in a new process: %d launches, session %+v", len(launches), second)
	}
	if args := strings.Join(toStrings(launches[1]["argv"]), " "); !strings.Contains(args, "--resume "+*first.NativeID) {
		t.Fatalf("follow-up did not resume the saved conversation: %s", args)
	}
}

// A message queued behind a running turn is steered into it when sent now: one turn, the message
// in it once, and the CLI told it is a steer.
func TestSendingAQueuedMessageNowSteersIt(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_steer"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "hang"})
	r.until(id, "the reply to arrive", func(s *session.Session) bool {
		items, _ := r.store.Items(r.ctx, id, 0, 10)
		return s.Status == session.StatusRunning && len(items) == 2 && items[1].Status == session.ItemCompleted
	})
	msg := "aaaaaaaa-2222-4333-8444-555555555555"
	r.cmd(id, "turn.send", map[string]any{"messageId": msg, "text": "also this"})
	if turns, _ := r.store.Turns(r.ctx, id); len(turns) != 2 || turns[1].Status != session.TurnQueued {
		t.Fatalf("a message during a turn did not queue")
	}
	r.cmd(id, "message.send_now", map[string]any{"messageId": msg})
	r.until(id, "the steer to be delivered", func(s *session.Session) bool {
		item, _ := r.store.Item(r.ctx, msg)
		return item != nil && item.TurnID == *s.ActiveTurnID && item.Status == session.ItemCompleted
	})
	time.Sleep(100 * time.Millisecond) // the echo has come back by now
	turns, _ := r.store.Turns(r.ctx, id)
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	var users int
	for _, it := range items {
		if it.Type == "user_message" {
			users++
		}
	}
	if len(turns) != 1 || users != 2 {
		t.Fatalf("%d turns and %d user messages after a steer", len(turns), users)
	}
	r.cmd(id, "turn.interrupt", nil)
	r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
}

// With no turn to steer into, a steer is refused as one that missed its turn, so the service
// queues it rather than the CLI starting a turn nobody expects.
func TestASteerWithNoTurnIsRefused(t *testing.T) {
	rt := &runtime{tr: NewTranslator()}
	var ended interface{ TurnEnded() bool }
	if err := rt.Steer(session.TurnInput{Text: "late"}); !errors.As(err, &ended) || !ended.TurnEnded() {
		t.Fatalf("steer with no turn: %v", err)
	}
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// The reasoning effort is a launch flag, so changing it between turns starts the CLI again and
// resumes the same conversation; changing the mode or the model does not.
func TestChangingTheEffortRestartsTheCLI(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_effort"
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": cwd, "mode": session.ModeAsk, "prompt": "one"})
	s := r.until(id, "an approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	s = r.until(id, "idle", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	native := *s.NativeID

	r.cmd(id, "session.configure", map[string]any{"mode": session.ModeAcceptEdits})
	r.cmd(id, "turn.send", map[string]any{"text": "two"})
	s = r.until(id, "a second approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	r.until(id, "idle again", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	if n := len(r.launches()); n != 1 {
		t.Fatalf("a mode change started the CLI again (%d launches)", n)
	}

	r.cmd(id, "session.configure", map[string]any{"effort": "high"})
	r.cmd(id, "turn.send", map[string]any{"text": "three"})
	s = r.until(id, "a third approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	launches := r.launches()
	if len(launches) != 2 {
		t.Fatalf("%d launches after an effort change", len(launches))
	}
	argv := strings.Join(toStrings(launches[1]["argv"]), " ")
	if !strings.Contains(argv, "--effort high") || !strings.Contains(argv, "--resume "+native) {
		t.Fatalf("the second launch: %s", argv)
	}
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	r.until(id, "idle at the end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	turns, _ := r.store.Turns(r.ctx, id)
	for _, turn := range turns {
		if turn.Status != session.TurnCompleted {
			t.Fatalf("turn %d ended %s", turn.Ordinal, turn.Status)
		}
	}
}

// What a session is running with, asked of the CLI without sending the model anything.
func TestInspectingASession(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_inspect"
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": cwd, "mode": session.ModeAsk, "prompt": "one"})
	s := r.until(id, "an approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	r.until(id, "idle", func(s *session.Session) bool { return s.Status == session.StatusIdle })

	d, err := r.svc.Inspect(r.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Context
	if c == nil || c.Used != 30000 || c.Window != 200000 || c.AutoCompactAt != 167000 || c.MCPTools != 2 || c.Skills != 4 || c.Commands != 6 {
		t.Fatalf("context: %+v", c)
	}
	var parts []string
	for _, p := range c.Parts {
		parts = append(parts, p.Name+":"+p.Kind)
	}
	// Free space is not a part; what the named parts do not account for is the conversation.
	if got := strings.Join(parts, ","); got != "System prompt:used,System tools:used,MCP tools:deferred,Memory files:used,Autocompact buffer:reserved,Messages:used" {
		t.Fatalf("parts: %s", got)
	}
	if last := c.Parts[len(c.Parts)-1]; last.Tokens != 30000-2800-21000-700 {
		t.Fatalf("the conversation's share: %+v", last)
	}
	if len(c.MemoryFiles) != 1 || c.MemoryFiles[0].Path != "/work/CLAUDE.md" {
		t.Fatalf("memory files: %+v", c.MemoryFiles)
	}
	if len(d.MCPServers) != 3 || d.MCPServers[0] != (session.MCPServer{Name: "github", Status: "connected", Tools: 3, Scope: "user", SignIn: true}) ||
		d.MCPServers[1].Status != "needs_auth" || !d.MCPServers[1].SignIn || d.MCPServers[2].Error != "spawn ENOENT" || d.MCPServers[2].SignIn {
		t.Fatalf("servers: %+v", d.MCPServers)
	}
	// A server's address stays on the machine.
	if raw, _ := json.Marshal(d); strings.Contains(string(raw), "secret.example.invalid") {
		t.Fatal("a server's address was passed on")
	}
	if d.Total == nil || d.Total.Input != 7 || d.LastTurn == nil {
		t.Fatalf("tokens: %+v %+v", d.Total, d.LastTurn)
	}
	if n := len(r.launches()); n != 1 {
		t.Fatalf("inspecting started the CLI again (%d launches)", n)
	}

	// A server that needs signing in is signed in from here: the CLI answers with the page.
	in, err := r.svc.SignInMCP(r.ctx, id, "drive")
	if err != nil {
		t.Fatal(err)
	}
	if !in.Callback || !strings.Contains(in.URL, "redirect_uri=http%3A%2F%2Flocalhost%3A41999") {
		t.Fatalf("sign-in: %+v", in)
	}
	if err := r.svc.ReconnectMCP(r.ctx, id, "local"); err != nil {
		t.Fatal(err)
	}
}

// An MCP App's view is read through the CLI, which holds the server's connection, and so are
// the tool calls the view makes. Only a view a tool of that server names is read, and only a
// tool the server lets a view call is run: one the model could call too goes through the
// session's permissions.
func TestAnMCPAppThroughTheCLI(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_app"
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": cwd, "mode": session.ModeAsk, "prompt": "one"})
	s := r.until(id, "an approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	r.until(id, "idle", func(s *session.Session) bool { return s.Status == session.StatusIdle })

	// JSON as the fake CLI wrote it, without its spacing and in one key order.
	flat := func(raw json.RawMessage) string {
		var v any
		_ = json.Unmarshal(raw, &v)
		b, _ := json.Marshal(v)
		return string(b)
	}
	v, err := r.svc.MCPAppView(r.ctx, id, "github", "ui://github/x.html")
	if err != nil || v.HTML != "<p>the x view</p>" || v.URI != "ui://github/x.html" || flat(v.CSP) != `{"connectDomains":[]}` || v.PrefersBorder == nil || !*v.PrefersBorder {
		t.Fatalf("view: %+v %v", v, err)
	}
	for _, bad := range [][2]string{{"github", "ui://github/other.html"}, {"github", "file:///etc/passwd"}, {"drive", "ui://github/x.html"}, {"nope", "ui://github/x.html"}, {"", "ui://github/x.html"}} {
		if v, err := r.svc.MCPAppView(r.ctx, id, bad[0], bad[1]); err == nil {
			t.Errorf("%v was read: %+v", bad, v)
		}
	}

	call := func(tool, args string) (*session.MCPAppResult, error) {
		return r.svc.CallMCPAppTool(r.ctx, id, "github", tool, json.RawMessage(args))
	}
	// A tool only a view can call runs at once, with the server's own content blocks.
	res, err := call("y", `{"n":1}`)
	if err != nil || res.IsError || flat(res.Content) != `[{"text":"called mcp__github__y","type":"text"}]` || flat(res.Structured) != `{"arguments":{"n":1},"checked":false}` {
		t.Fatalf("an app-only tool: %+v %v", res, err)
	}
	// One the model could call too is decided as the model's call would be.
	if res, err := call("x", ``); err != nil || flat(res.Structured) != `{"arguments":{},"checked":true}` {
		t.Fatalf("a tool the model can call: %+v %v", res, err)
	}
	// A tool that fails is a result for the view to read.
	if res, err := call("y", `{"fail":true}`); err != nil || !res.IsError || flat(res.Content) != `[{"text":"No such issue","type":"text"}]` {
		t.Fatalf("a failed call: %+v %v", res, err)
	}
	// A tool kept from views, one the server does not have, and arguments that are no object.
	for _, bad := range [][2]string{{"z", `{}`}, {"nope", `{}`}, {"", `{}`}, {"y", `[1]`}} {
		if res, err := call(bad[0], bad[1]); err == nil {
			t.Errorf("%v was called: %+v", bad, res)
		}
	}
	if n := len(r.launches()); n != 1 {
		t.Fatalf("a view started the CLI again (%d launches)", n)
	}
}

// A fork is the CLI resuming the source under `--fork-session`: it gets a conversation id of
// its own on its first turn, and the two go their own ways from there.
func TestAForkThroughTheCLI(t *testing.T) {
	r := newCLIRig(t)
	cwd := filepath.Join(filepath.Dir(r.log), "work")
	turn := func(id string) *session.Session {
		s := r.until(id, "an approval to be needed", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
		r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
		return r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	}
	r.cmd("", "session.start", map[string]any{"sessionId": "ses_src", "harness": "claude", "cwd": cwd, "model": "m-9", "effort": "high", "prompt": "the files"})
	src := turn("ses_src")
	items, _ := r.store.Items(r.ctx, "ses_src", 0, 50)

	r.cmd("ses_src", "session.fork", map[string]any{"sessionId": "ses_fork", "fromItemId": items[1].ID, "title": "Another way"})
	// Its process starts at once, so the fork is of the conversation as it is now.
	deadline := time.Now().Add(10 * time.Second)
	for len(r.launches()) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("the fork's CLI was never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	argv := strings.Join(toStrings(r.launches()[1]["argv"]), " ")
	for _, want := range []string{"--resume " + *src.NativeID + " --fork-session", "--model " + *src.Model, "--effort high", "--permission-mode bypassPermissions"} {
		if !strings.Contains(argv, want) {
			t.Errorf("the fork's argv lacks %q: %s", want, argv)
		}
	}
	if strings.Contains(argv, "--session-id") {
		t.Errorf("the fork was given a conversation id: %s", argv)
	}
	if fork, _ := r.store.Session(r.ctx, "ses_fork"); fork.NativeID != nil {
		t.Fatalf("the fork has the conversation %q before its first turn", *fork.NativeID)
	}

	r.cmd("ses_fork", "turn.send", map[string]any{"text": "more"})
	fork := turn("ses_fork")
	if fork.NativeID == nil || *fork.NativeID == *src.NativeID {
		t.Fatalf("the fork's conversation is %v, the source's %s", fork.NativeID, *src.NativeID)
	}
	// The CLI names the fork in its transcript like any conversation; the person's name stays.
	if *fork.Title != "Another way" || fork.TitleBy != "user" {
		t.Fatalf("the fork is called %q by %q", *fork.Title, fork.TitleBy)
	}
	forked, _ := r.store.Items(r.ctx, "ses_fork", 0, 50)
	if len(forked) != 8 || forked[5].Type != "assistant_message" || !strings.Contains(string(forked[5].Body), "Looking at more") {
		t.Fatalf("the fork holds %d items", len(forked))
	}
	if n := len(r.launches()); n != 2 {
		t.Fatalf("%d processes for two sessions", n)
	}
	if again, _ := r.store.Session(r.ctx, "ses_src"); *again.NativeID != *src.NativeID {
		t.Fatalf("the source's conversation changed to %s", *again.NativeID)
	}

	// Claude Code forks a whole conversation, so only its latest reply can be forked from.
	r.cmd("ses_src", "turn.send", map[string]any{"text": "again"})
	turn("ses_src")
	args, _ := json.Marshal(map[string]any{"fromItemId": items[1].ID})
	if _, err := r.svc.Execute(r.ctx, session.Command{ID: "fork-earlier", SessionID: "ses_src", Op: "session.fork", Args: args}); err == nil || !strings.Contains(err.Error(), "latest reply") {
		t.Fatalf("forking from an earlier reply: %v", err)
	}
}

func (r *cliRig) turns(id string) []string {
	turns, _ := r.store.Turns(r.ctx, id)
	var out []string
	for _, t := range turns {
		out = append(out, t.Status)
	}
	return out
}

// A stopped turn's fallback timer ends that turn and no other: when the stop works and the turn
// queued behind it has started by the time the timer fires, that turn carries on.
func TestTheStopTimerEndsOnlyTheStoppedTurn(t *testing.T) {
	r := newCLIRig(t)
	r.a.InterruptGrace = 400 * time.Millisecond
	id := "ses_cli_timer"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "stoppable"})
	r.until(id, "running", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "turn.send", map[string]any{"text": "next"}) // queued behind it
	r.cmd(id, "turn.interrupt", nil)
	r.until(id, "the queued turn to ask", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	time.Sleep(700 * time.Millisecond) // the timer has fired
	if s, _ := r.store.Session(r.ctx, id); s.Status != session.StatusWaiting {
		t.Fatalf("the queued turn was ended by the stop timer: %s, turns %v", s.Status, r.turns(id))
	}
	if got := strings.Join(r.turns(id), " "); got != "interrupted waiting" {
		t.Fatalf("turns: %s", got)
	}
}

// When the CLI says nothing after a stop, the turn is ended here; the result that comes late
// belongs to that turn and does not end the one that started after it.
func TestALateResultEndsNothing(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_late"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "slowstop"})
	r.until(id, "running", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "turn.interrupt", nil)
	r.until(id, "the turn to be ended here", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	r.cmd(id, "turn.send", map[string]any{"text": "next"})
	r.until(id, "the next turn to ask", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	if got := strings.Join(r.turns(id), " "); got != "interrupted waiting" {
		t.Fatalf("turns: %s", got)
	}
}

// The process dying here in the middle of a turn is a transport failure, not the provider's.
func TestTheCLIDyingMidTurn(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_cli_die"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(filepath.Dir(r.log), "work"), "prompt": "die"})
	s := r.until(id, "the failure", func(s *session.Session) bool { return s.Status == session.StatusFailed })
	if s.LastError == nil || s.LastError.Class != "transport" || !strings.Contains(s.LastError.Message, "lost its footing") {
		t.Fatalf("the failure: %+v", s.LastError)
	}
}

func TestNamedAgentLoadsLargePromptAndResumesAfterEdit(t *testing.T) {
	r := newCLIRig(t)
	defer r.svc.Close()
	const id = "navi"
	r.svc.HomeMachine = "agent-test-machine"
	r.svc.MCPURL = "https://outpost.example/mcp"
	dir := filepath.Dir(r.log)
	doc := strings.Repeat("Long standing instruction.\n", 6000)
	settings := session.AgentSettings{Name: "Navi", Job: "Release coordinator", Harness: "claude"}
	agent, err := r.svc.SaveAgent(r.ctx, id, dir, settings, doc)
	if err != nil {
		t.Fatal(err)
	}
	r.cmd(id, "turn.send", map[string]string{"text": "check the changes"})
	waiting := func(s *session.Session) bool { return s.Status == session.StatusWaiting }
	first := r.until(id, "first approval", waiting)
	// An edit while the first turn is waiting must leave its approval intact.
	settings.Revision = agent.Agent.Revision
	_, err = r.svc.SaveAgent(r.ctx, id, dir, settings, doc+"Updated.")
	if err != nil {
		t.Fatal(err)
	}
	r.cmd(id, "request.answer", map[string]string{"requestId": first.PendingRequest.ID, "decision": "accept"})
	r.until(id, "first turn ended", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	r.cmd(id, "turn.send", map[string]string{"text": "check again"})
	second := r.until(id, "second approval", waiting)
	if *first.NativeID != *second.NativeID {
		t.Fatal("edit changed the native conversation")
	}
	launches := r.launches()
	if len(launches) != 2 {
		t.Fatalf("got %d launches", len(launches))
	}
	for i, document := range []string{doc, doc + "Updated."} {
		instructions := session.ClientNotes + "\n\nOutpost home machine ID: \"agent-test-machine\"\nPermanent session ID: \"navi\"\nAgent name: Navi\nJob: Release coordinator\n\n" + document
		args := toStrings(launches[i]["argv"])
		configured := false
		for j := 0; j+1 < len(args); j++ {
			if args[j] == "--mcp-config" && strings.Contains(args[j+1], `"outpost":{"type":"http","url":"https://outpost.example/mcp"}`) {
				configured = true
			}
		}
		if !configured {
			t.Fatal("named Claude launch is missing the Outpost MCP endpoint")
		}
		if launches[i]["promptHash"] != fmt.Sprintf("%x", sha256.Sum256([]byte(instructions))) {
			t.Fatalf("Claude did not read the intended prompt on launch %d", i)
		}
	}
	if !strings.Contains(strings.Join(toStrings(launches[1]["argv"]), " "), "--resume "+*first.NativeID) {
		t.Fatal("second process did not resume the native conversation")
	}
}

func TestReloadWithMissingTranscriptCanBeRetried(t *testing.T) {
	r := newCLIRig(t)
	defer r.svc.Close()
	dir := filepath.Dir(r.log)
	id := "reload-missing"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "claude", "cwd": filepath.Join(dir, "work"), "prompt": "hello"})
	s := r.until(id, "approval", func(s *session.Session) bool { return s.PendingRequest != nil })
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	s = r.until(id, "idle", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	path := filepath.Join(dir, ".claude", "projects", "fake", *s.NativeID+".jsonl")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	cmd := session.Command{ID: "reload", Op: "session.reload", SessionID: id}
	if _, err := r.svc.Execute(r.ctx, cmd); err == nil || !strings.Contains(err.Error(), "transcript") {
		t.Fatalf("reload with missing transcript: %v", err)
	}
	if len(r.launches()) != 1 {
		t.Fatal("started an empty conversation after losing the transcript")
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Execute(r.ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if launches := r.launches(); len(launches) != 2 || !strings.Contains(strings.Join(toStrings(launches[1]["argv"]), " "), "--resume "+*s.NativeID) {
		t.Fatal("retry did not resume the restored conversation")
	}
}
