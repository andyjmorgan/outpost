//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

type cliRig struct {
	t     *testing.T
	ctx   context.Context
	store *session.Store
	svc   *session.Service
	a     *Adapter
	log   string
	cwd   string
	n     int
}

func newCLIRig(t *testing.T, extra ...string) *cliRig {
	t.Helper()
	dir := t.TempDir()
	fake, _ := filepath.Abs("testdata/fakecli")
	store, err := session.Open(filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	log := filepath.Join(dir, "cli.log")
	env := append([]string{"HOME=" + dir, "PATH=" + fake + ":/usr/bin:/bin", "FAKE_CODEX_LOG=" + log}, extra...)
	a := &Adapter{Env: func() []string { return env }, Logf: t.Logf,
		OnUnknown: func(where string, _ json.RawMessage) { t.Errorf("unknown shape from the stand-in: %s", where) }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cwd := filepath.Join(dir, "work")
	if err := os.Mkdir(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	svc := session.New(store, a)
	t.Cleanup(func() { _ = svc.Close() })
	return &cliRig{t: t, ctx: ctx, store: store, svc: svc, a: a, log: log, cwd: cwd}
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

// sent is what the stand-in was asked, by method.
func (r *cliRig) sent(method string) []map[string]any {
	data, _ := os.ReadFile(r.log)
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &m) == nil && m.Method == method {
			out = append(out, m.Params)
		}
	}
	return out
}

func (r *cliRig) items(id string) (types []string, bodies []map[string]any) {
	items, _ := r.store.Items(r.ctx, id, 0, 50)
	for _, it := range items {
		var b map[string]any
		_ = json.Unmarshal(it.Body, &b)
		types, bodies = append(types, it.Type+":"+it.Status), append(bodies, b)
	}
	return
}

// The real adapter, a real process, and the session service on top.
func TestASessionThroughTheAppServer(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_codex_1"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "mode": session.ModeAsk, "model": "gpt-9", "prompt": "the files", "messageId": "msg-1"})
	s := r.until(id, "an approval to be needed", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	if s.NativeID == nil || *s.NativeID != "thr-1" || s.PendingRequest == nil || s.PendingRequest.Kind != "command" || s.Model == nil || *s.Model != "gpt-9" {
		t.Fatalf("waiting session: %+v", s)
	}
	// Ask mode is a read-only sandbox that asks first, on the thread and again on the turn.
	start := r.sent("thread/start")[0]
	if start["approvalPolicy"] != "untrusted" || start["sandbox"] != "read-only" || start["cwd"] != r.cwd || start["model"] != "gpt-9" {
		t.Fatalf("thread/start: %v", start)
	}
	if notes, _ := start["developerInstructions"].(string); !strings.Contains(notes, "Markdown image") {
		t.Fatalf("the agent was not told how to show an image: %q", notes)
	}
	turn := r.sent("turn/start")[0]
	if turn["approvalPolicy"] != "untrusted" || turn["sandboxPolicy"].(map[string]any)["type"] != "readOnly" || turn["clientUserMessageId"] != "msg-1" || turn["threadId"] != "thr-1" {
		t.Fatalf("turn/start: %v", turn)
	}

	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
	r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	types, bodies := r.items(id)
	if strings.Join(types, " ") != "user_message:completed assistant_message:completed command:completed request:completed" {
		t.Fatalf("items: %v", types)
	}
	if bodies[1]["text"] != "Looking at the files" || bodies[1]["streaming"] != false || bodies[2]["command"] != "ls" || bodies[2]["output"] != "a.txt\nb.txt\n" {
		t.Fatalf("reply %v, command %v", bodies[1], bodies[2])
	}
	turns, _ := r.store.Turns(r.ctx, id)
	if len(turns) != 1 || turns[0].Status != session.TurnCompleted || turns[0].Usage == nil || turns[0].Usage.Input != 7 {
		t.Fatalf("turn: %+v", turns[0])
	}
	if s, _ := r.store.Session(r.ctx, id); s.ContextUsage == nil || s.ContextUsage.Window != 1000 {
		t.Fatalf("context usage: %+v", s.ContextUsage)
	}

	// The mode is changed between turns: the next turn carries it, with no new process.
	r.cmd(id, "session.configure", map[string]any{"mode": session.ModeFullAccess})
	r.cmd(id, "turn.send", map[string]any{"text": "again"})
	s = r.until(id, "the second approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	second := r.sent("turn/start")[1]
	if _, granular := second["approvalPolicy"].(map[string]any)["granular"]; !granular || second["sandboxPolicy"].(map[string]any)["type"] != "dangerFullAccess" {
		t.Fatalf("the second turn's policy: %v", second)
	}
	if len(r.sent("initialize")) != 1 {
		t.Fatal("a second process was started")
	}
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "decline"})
	r.until(id, "the second turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	types, _ = r.items(id)
	if got := strings.Join(types[4:], " "); got != "user_message:completed assistant_message:completed command:declined request:declined" {
		t.Fatalf("the second turn's items: %v", got)
	}

	// A message sent while it works is delivered into the turn, and a stop ends it.
	r.cmd(id, "turn.send", map[string]any{"text": "hang"})
	r.until(id, "running", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "turn.send", map[string]any{"text": "and the tests"})
	deadline := time.After(10 * time.Second)
	for len(r.sent("turn/steer")) == 0 {
		select {
		case <-deadline:
			t.Fatal("the message was not steered into the turn")
		case <-time.After(5 * time.Millisecond):
		}
	}
	if steer := r.sent("turn/steer")[0]; steer["expectedTurnId"] != "turn-3" {
		t.Fatalf("turn/steer: %v", steer)
	}
	r.cmd(id, "turn.interrupt", map[string]any{})
	r.until(id, "stopped", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	turns, _ = r.store.Turns(r.ctx, id)
	if last := turns[len(turns)-1]; last.Status != session.TurnInterrupted {
		t.Fatalf("the stopped turn: %+v", last)
	}
}

func TestCompletingASessionStopsTheAppServerAndResumesItsThread(t *testing.T) {
	r := newCLIRig(t)
	exits := make(chan struct{}, 2)
	r.a.Spawn = func(string) ([]string, func(int), func()) {
		return nil, func(int) {}, func() { exits <- struct{}{} }
	}
	const id = "ses_complete"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": "first"})
	first := r.until(id, "the first approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	r.cmd(id, "session.archive", nil)
	select {
	case <-exits:
	case <-r.ctx.Done():
		t.Fatal("completion did not stop the app-server process")
	}
	r.cmd(id, "session.archive", map[string]any{"archived": false})
	if n := len(r.sent("initialize")); n != 1 {
		t.Fatalf("reopening started a process: %d launches", n)
	}
	r.cmd(id, "turn.send", map[string]any{"text": "follow-up"})
	r.until(id, "the follow-up approval", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	resume := r.sent("thread/resume")
	if len(r.sent("initialize")) != 2 || len(resume) != 1 || resume[0]["threadId"] != *first.NativeID {
		t.Fatalf("follow-up did not resume in a new process: %v", resume)
	}
}

// After the agent restarts, the conversation is resumed by its id, not started over.
func TestAsyncQuestionAnsweredAsMessage(t *testing.T) {
	const title = "What would you most like to try first with Agent Outpost?"
	const choice = "Review an agent’s work from my phone"
	for _, test := range []struct{ prompt, status, method string }{
		{"ask asynchronously", session.StatusWaiting, "turn/start"},
		{"ask and keep working", session.StatusRunning, "turn/steer"},
	} {
		t.Run(test.prompt, func(t *testing.T) {
			r := newCLIRig(t)
			id := "ses_async"
			r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": test.prompt})
			s := r.until(id, "the question", func(s *session.Session) bool { return s.PendingRequest != nil && s.Status == test.status })
			req, err := r.store.Request(r.ctx, s.PendingRequest.ID)
			if err != nil || req.Kind != "question" || req.Answer != session.AnswerMessage || len(req.Questions) != 1 {
				t.Fatalf("question: %+v, %v", req, err)
			}
			q := req.Questions[0]
			if !q.FreeText || q.Text != title || len(q.Options) != 3 || q.Options[1].Label != choice {
				t.Fatalf("question fields: %+v", q)
			}
			if rows, _ := r.items(id); strings.Join(rows, " ") != "user_message:completed request:waiting" {
				t.Fatalf("streamed rows: %v", rows)
			}
			r.cmd(id, "request.answer", map[string]any{"requestId": req.ID, "decision": "accept", "answers": map[string][]string{q.ID: {choice}}})
			r.until(id, "the reply to reach Codex", func(s *session.Session) bool {
				rows, _ := r.items(id)
				return len(rows) >= 4
			})
			sent := r.sent(test.method)
			if len(sent) == 0 {
				t.Fatalf("no %s", test.method)
			}
			last := sent[len(sent)-1]
			if last["threadId"] != "thr-1" || last["input"].([]any)[0].(map[string]any)["text"] != title+" "+choice {
				t.Fatalf("%s: %v", test.method, last)
			}
			req, _ = r.store.Request(r.ctx, req.ID)
			if req.Status != session.RequestResolved || req.Resolution.Answers[q.ID][0] != choice {
				t.Fatalf("answered card: %+v", req)
			}
		})
	}
}

func TestAsyncQuestionFromAChild(t *testing.T) {
	r := newCLIRig(t)
	id := "ses_child_question"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": "ask from a child"})
	s := r.until(id, "the child's question after the parent finishes", func(s *session.Session) bool {
		return s.PendingRequest != nil && s.Status == session.StatusIdle
	})
	r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept", "answers": map[string][]string{"q0": {"README.md"}}})
	sent := r.sent("turn/start")
	if len(sent) != 2 || sent[1]["threadId"] != "child-counts" || sent[1]["input"].([]any)[0].(map[string]any)["text"] != "Which file? README.md" {
		t.Fatalf("child reply: %v", sent)
	}
}

func TestResumingAThread(t *testing.T) {
	r := newCLIRig(t)
	native := "thr-from-before"
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAcceptEdits, NativeID: &native})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	resume := r.sent("thread/resume")
	if len(resume) != 1 || resume[0]["threadId"] != native || resume[0]["approvalPolicy"] != "on-request" || resume[0]["sandbox"] != "workspace-write" || len(r.sent("thread/start")) != 0 {
		t.Fatalf("resume: %v", resume)
	}
	if e := <-rt.Events(); e.Kind != session.EventMeta || *e.NativeSessionID != native {
		t.Fatalf("first event: %+v", e)
	}
}

func TestTheCatalog(t *testing.T) {
	r := newCLIRig(t)
	c := &Catalog{Adapter: r.a, Dir: r.cwd}
	models, err := c.Models(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "gpt-fake" || models[0].Label != "GPT Fake" || !models[0].Default || strings.Join(models[0].Efforts, ",") != "low,high" {
		t.Fatalf("models: %+v", models)
	}
	usage, err := c.Usage(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(usage.Limits) != 2 || usage.Limits[0].Label != "Session" || usage.Limits[0].UsedPercent != 39 || usage.Limits[0].WindowSeconds != 18000 ||
		usage.Limits[1].Label != "Weekly" || usage.Limits[1].ResetsAt == "" || usage.Plan != "ChatGPT Pro" || usage.AccountKey == "" {
		t.Fatalf("usage: %+v", usage)
	}
	if len(r.sent("thread/start")) != 0 || len(r.sent("turn/start")) != 0 {
		t.Fatal("the catalog started a conversation")
	}
}

func TestInspectingASession(t *testing.T) {
	r := newCLIRig(t)
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	d, err := rt.(session.Inspector).Inspect(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.MCPServers) != 2 || d.MCPServers[0] != (session.MCPServer{Name: "github", Status: "connected", Tools: 3}) || d.MCPServers[1].Status != "needs_auth" {
		t.Fatalf("servers: %+v", d.MCPServers)
	}
	if asked := r.sent("mcpServerStatus/list"); len(asked) != 1 || asked[0]["threadId"] != "thr-1" {
		t.Fatalf("asked: %v", asked)
	}
}

// A fork is `thread/fork` through the turn the reply ended: a new thread, made as soon as the
// fork is, that the forked session's turns then go to.
func TestAForkThroughTheAppServer(t *testing.T) {
	r := newCLIRig(t)
	turn := func(id string) {
		s := r.until(id, "an approval to be needed", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
		r.cmd(id, "request.answer", map[string]any{"requestId": s.PendingRequest.ID, "decision": "accept"})
		r.until(id, "the turn to end", func(s *session.Session) bool { return s.Status == session.StatusIdle })
	}
	r.cmd("", "session.start", map[string]any{"sessionId": "ses_src", "harness": "codex", "cwd": r.cwd, "mode": session.ModeAsk, "model": "gpt-9", "prompt": "the files"})
	turn("ses_src")
	r.cmd("ses_src", "turn.send", map[string]any{"text": "again"})
	turn("ses_src")
	turns, _ := r.store.Turns(r.ctx, "ses_src")
	if len(turns) != 2 || turns[0].NativeID == nil || *turns[0].NativeID != "turn-1" || *turns[1].NativeID != "turn-2" {
		t.Fatalf("the turns do not carry Codex's ids: %+v", turns)
	}
	items, _ := r.store.Items(r.ctx, "ses_src", 0, 50)

	// From the first reply, with a second turn after it.
	r.cmd("ses_src", "session.fork", map[string]any{"sessionId": "ses_fork", "fromItemId": items[1].ID, "title": "Another way"})
	fork := r.until("ses_fork", "the thread to be forked", func(s *session.Session) bool { return s.NativeID != nil })
	if *fork.NativeID != "fork-of-thr-1" || *fork.Title != "Another way" {
		t.Fatalf("the fork: %+v", fork)
	}
	asked := r.sent("thread/fork")
	if len(asked) != 1 || asked[0]["threadId"] != "thr-1" || asked[0]["lastTurnId"] != "turn-1" || asked[0]["excludeTurns"] != true ||
		asked[0]["cwd"] != r.cwd || asked[0]["approvalPolicy"] != "untrusted" || asked[0]["sandbox"] != "read-only" || asked[0]["model"] != "gpt-9" {
		t.Fatalf("thread/fork: %v", asked)
	}
	if notes, _ := asked[0]["developerInstructions"].(string); !strings.Contains(notes, "Markdown image") {
		t.Fatalf("the fork's agent was not told where it is running: %q", notes)
	}
	if types, _ := r.items("ses_fork"); len(types) != 4 {
		t.Fatalf("the fork starts with %v", types)
	}

	r.cmd("ses_fork", "turn.send", map[string]any{"text": "more"})
	turn("ses_fork")
	starts := r.sent("turn/start")
	if last := starts[len(starts)-1]; last["threadId"] != "fork-of-thr-1" {
		t.Fatalf("the fork's turn went to %v", last["threadId"])
	}
	types, bodies := r.items("ses_fork")
	if len(types) != 8 || bodies[5]["text"] != "Looking at more" {
		t.Fatalf("the fork after a turn: %v", types)
	}
	if n := len(r.sent("thread/fork")); n != 1 {
		t.Fatalf("the thread was forked %d times", n)
	}
	if src, _ := r.store.Session(r.ctx, "ses_src"); *src.NativeID != "thr-1" {
		t.Fatalf("the source's thread changed to %s", *src.NativeID)
	}
}

// drain reads a runtime's events until it closes them.
func drain(t *testing.T, rt session.Runtime) []session.AdapterEvent {
	t.Helper()
	var out []session.AdapterEvent
	timeout := time.After(15 * time.Second)
	for {
		select {
		case e, ok := <-rt.Events():
			if !ok {
				return out
			}
			out = append(out, e)
		case <-timeout:
			t.Fatalf("the events never ended; %d so far", len(out))
		}
	}
}

// The app-server exits just after answering thread/start. Open still reports which thread it
// opened, before the exit, and nothing sends on a closed channel.
func TestAnExitRightAfterOpening(t *testing.T) {
	for i := 0; i < 5; i++ {
		r := newCLIRig(t, "FAKE_CODEX_EXIT_AFTER_OPEN=1")
		rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
		if err != nil {
			continue // it may also be gone before it answers; that is a plain error
		}
		events := drain(t, rt)
		var meta, exit int
		for i, e := range events {
			if e.Kind == session.EventMeta && e.NativeSessionID != nil {
				meta = i + 1
			}
			if e.Kind == session.EventExit {
				exit = i + 1
			}
		}
		if meta == 0 || exit != len(events) {
			t.Fatalf("the thread id at %d, the exit at %d of %d", meta, exit, len(events))
		}
		_ = rt.Close()
	}
}

// More is said before thread/start is answered than a channel holds, and nobody reads events
// until Open returns. Open still gets its answer, and Close still finishes.
func TestOpenWithABacklog(t *testing.T) {
	r := newCLIRig(t, "FAKE_CODEX_FLOOD=600")
	start := time.Now()
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("Open took %v", took)
	}
	closed := make(chan struct{})
	go func() { _ = rt.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not finish")
	}
	if events := drain(t, rt); len(events) < 600 {
		t.Fatalf("%d events", len(events))
	}
}

// A stop that comes before Codex says the turn started is not lost: whether turn/start has
// answered yet or not, the turn is interrupted as soon as its id is known.
func TestAStopBeforeTheTurnStarted(t *testing.T) {
	for _, whileAsking := range []bool{false, true} {
		r := newCLIRig(t, "FAKE_CODEX_SLOW_START=1")
		rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
		if err != nil {
			t.Fatal(err)
		}
		started := make(chan error, 1)
		go func() { started <- rt.StartTurn(session.TurnInput{Text: "hang"}) }()
		if whileAsking {
			for len(r.sent("turn/start")) == 0 {
				time.Sleep(5 * time.Millisecond)
			}
		} else if err := <-started; err != nil {
			t.Fatal(err)
		}
		if err := rt.Interrupt(); err != nil {
			t.Fatal(err)
		}
		if whileAsking {
			if err := <-started; err != nil {
				t.Fatal(err)
			}
		}
		var ended *session.AdapterEvent
		for e := range rt.Events() {
			if e.Kind == session.EventTurnEnded {
				ended = &e
				break
			}
		}
		if stops := r.sent("turn/interrupt"); len(stops) != 1 || stops[0]["turnId"] != "turn-1" {
			t.Fatalf("while asking %v: interrupts sent %v", whileAsking, stops)
		}
		if ended == nil || ended.Status != session.TurnInterrupted {
			t.Fatalf("while asking %v: the turn ended as %+v", whileAsking, ended)
		}
		_ = rt.Close()
	}
}

// A message steered at a turn that has ended comes back as an error that says so. It is not
// made into a turn of its own behind the caller's back.
func TestASteerAfterTheTurnEnded(t *testing.T) {
	r := newCLIRig(t)
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	isEnded := func(err error) bool {
		var ended interface{ TurnEnded() bool }
		return errors.As(err, &ended) && ended.TurnEnded()
	}
	if err := rt.Steer(session.TurnInput{Text: "and another thing"}); !isEnded(err) {
		t.Fatalf("a steer with no turn: %v", err)
	}
	if n := len(r.sent("turn/start")); n != 0 {
		t.Fatalf("a steer became %d turns", n)
	}
	// Codex refuses one aimed at a turn that has just ended.
	if err := rt.StartTurn(session.TurnInput{Text: "hang"}); err != nil {
		t.Fatal(err)
	}
	for e := range rt.Events() {
		if e.Kind == session.EventTurnStarted {
			break
		}
	}
	rt.(*runtime).mu.Lock()
	rt.(*runtime).tr.turnID = "turn-gone"
	rt.(*runtime).mu.Unlock()
	if err := rt.Steer(session.TurnInput{Text: "late"}); !isEnded(err) || !strings.Contains(err.Error(), "no active turn to steer") {
		t.Fatalf("a steer Codex refused: %v", err)
	}
}

// A thread Codex named but never wrote down (opened, then never prompted) cannot be resumed
// after a restart. A new one takes its place, and the session is told its id.
func TestResumingAThreadThatWasNeverPrompted(t *testing.T) {
	r := newCLIRig(t)
	native := "unborn-1"
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk, NativeID: &native})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if len(r.sent("thread/resume")) != 1 || len(r.sent("thread/start")) != 1 {
		t.Fatalf("resumes %v, starts %v", r.sent("thread/resume"), r.sent("thread/start"))
	}
	if start := r.sent("thread/start")[0]; start["threadId"] != nil || start["cwd"] != r.cwd || start["approvalPolicy"] != "untrusted" {
		t.Fatalf("thread/start: %v", start)
	}
	if e := <-rt.Events(); e.Kind != session.EventMeta || e.NativeSessionID == nil || *e.NativeSessionID != "thr-1" {
		t.Fatalf("first event: %+v", e)
	}
}

// The process dying here in the middle of a turn is a transport failure, not the provider's.
func TestTheProcessDyingMidTurn(t *testing.T) {
	r := newCLIRig(t)
	rt, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if err := rt.StartTurn(session.TurnInput{Text: "die"}); err != nil {
		t.Fatal(err)
	}
	events := drain(t, rt)
	exit := events[len(events)-1]
	if exit.Kind != session.EventExit || exit.Status != session.TurnFailed || exit.Failure == nil || exit.Failure.Class != "transport" ||
		!strings.Contains(exit.Failure.Message, "lost its footing") {
		t.Fatalf("the exit: %+v %+v", exit, exit.Failure)
	}
}

func TestMissingRolloutCannotReplaceEstablishedThread(t *testing.T) {
	r := newCLIRig(t)
	native := "unborn-1" // the stand-in reports a missing rollout for this ID
	_, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk, NativeID: &native, RequireResume: true})
	if err == nil || !strings.Contains(err.Error(), "rollout") || len(r.sent("thread/start")) != 0 {
		t.Fatalf("opened an empty thread after losing history: %v", err)
	}
}

func TestComposerSkillsAndCommands(t *testing.T) {
	r := newCLIRig(t, "FAKE_SKILLS_CHANGED=1")
	opened, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: r.cwd, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	rt := opened.(*runtime)
	list, err := rt.ComposerCommands()
	if err != nil || !session.HasCommand(list, "$check-worktree") || session.HasCommand(list, "$disabled-skill") {
		t.Fatalf("commands: %v %v", list, err)
	}
	for i := 0; i < 100; i++ {
		rt.mu.Lock()
		changed := rt.tr.skillRevision > 0
		rt.mu.Unlock()
		if changed {
			break
		}
		time.Sleep(time.Millisecond)
	}
	input := rt.skillInput(session.TurnInput{Text: "Please use $check-worktree and $check-worktree here"})
	if len(r.sent("skills/list")) != 2 || len(input) != 2 || input[1]["type"] != "skill" || input[1]["path"] != filepath.Join(r.cwd, ".agents/skills/check-worktree/SKILL.md") {
		t.Fatalf("skill input: %#v", input)
	}
	for _, turn := range []struct{ text, want string }{
		{"/review find regressions", "Found a regression."}, {"/goal finish the test", ""}, {"/goal", "finish the test"},
		{"/goal pause", "paused"}, {"/goal resume", ""}, {"/goal clear", "Goal cleared."},
	} {
		if err := rt.StartTurn(session.TurnInput{MessageID: turn.text, Text: turn.text}); err != nil {
			t.Fatal(err)
		}
		var output string
		for {
			select {
			case <-r.ctx.Done():
				t.Fatal("missing turn end for", turn.text)
			case event := <-rt.Events():
				if event.Item != nil {
					output += string(event.Item.Body)
				}
				if event.Kind != session.EventTurnEnded {
					continue
				}
			}
			break
		}
		if !strings.Contains(output, turn.want) {
			t.Fatalf("%s output: %s", turn.text, output)
		}
	}
	if len(r.sent("turn/start")) != 0 {
		t.Fatal("a command was delivered as chat")
	}
}

func TestSlashCommandWaitsForItsOwnTurn(t *testing.T) {
	r := newCLIRig(t)
	const id = "ses_queued_command"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": "hang"})
	r.until(id, "running", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "turn.send", map[string]any{"messageId": "review", "text": "/review", "delivery": "steer"})
	queued, err := r.store.TurnsWithStatus(r.ctx, id, session.TurnQueued)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queued review: %v, %v", queued, err)
	}
	_, err = r.svc.Execute(r.ctx, session.Command{ID: "send-now", SessionID: id, Op: "message.send_now", Args: json.RawMessage(`{"messageId":"review"}`)})
	var refusal *session.Error
	if !errors.As(err, &refusal) || refusal.Code != "conflict" {
		t.Fatalf("send now while running: %v", err)
	}
	r.cmd(id, "turn.interrupt", map[string]any{})
	r.until(id, "the queued review to finish", func(s *session.Session) bool {
		return s.Status == session.StatusIdle && len(r.sent("review/start")) == 1
	})
	if len(r.sent("turn/steer")) != 0 {
		t.Fatal("review was delivered as a steer")
	}
}

func TestCommandMenuWhileWorkspaceSkillsAreUnavailable(t *testing.T) {
	r := newCLIRig(t, "FAKE_CODEX_SKILLS_BUSY=1")
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(r.cwd, alias); err != nil {
		t.Fatal(err)
	}
	opened, err := r.a.Open(r.ctx, session.Session{ID: "s", Cwd: alias, Mode: session.ModeAsk})
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	rt := opened.(*runtime)
	list, err := rt.ComposerCommands()
	if err != nil || !session.HasCommand(list, "/review") || session.HasCommand(list, "$check-worktree") {
		t.Fatalf("menu during failed lookup: %v, %v", list, err)
	}
	list, err = rt.ComposerCommands()
	if err != nil || !session.HasCommand(list, "$check-worktree") {
		t.Fatalf("menu after retry in symlinked workspace: %v, %v", list, err)
	}
}

func TestFollowUpDuringReviewIsDeliveredOnce(t *testing.T) {
	r := newCLIRig(t, "FAKE_CODEX_HOLD_REVIEW=1")
	const id = "ses_review_followup"
	r.cmd("", "session.start", map[string]any{"sessionId": id, "harness": "codex", "cwd": r.cwd, "prompt": "/review"})
	r.until(id, "review running", func(s *session.Session) bool { return s.Status == session.StatusRunning })
	r.cmd(id, "turn.send", map[string]any{"messageId": "followup", "text": "check the tests", "delivery": "steer"})
	r.until(id, "follow-up queued", func(s *session.Session) bool {
		queued, err := r.store.TurnsWithStatus(r.ctx, id, session.TurnQueued)
		return err == nil && len(queued) == 1
	})
	r.cmd(id, "turn.interrupt", map[string]any{})
	r.until(id, "follow-up running", func(s *session.Session) bool { return s.Status == session.StatusWaiting })
	steers, starts := r.sent("turn/steer"), r.sent("turn/start")
	if len(steers) != 1 || steers[0]["expectedTurnId"] != "review-1" || len(starts) != 1 || starts[0]["clientUserMessageId"] != "followup" {
		t.Fatalf("steers %v, starts %v", steers, starts)
	}
}
