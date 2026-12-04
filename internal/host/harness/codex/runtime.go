package codex

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpicon"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Adapter runs Codex for the session service: one `codex app-server` per session, spoken to on
// its stdio.
type Adapter struct {
	// Binary is the CLI (default "codex", found on the environment's PATH).
	Binary string
	// Env is the environment sessions run in (the user's login environment).
	Env     func() []string
	Version string // this agent's version, told to the app-server
	Logf    func(format string, args ...any)
	// Spawn, when set, is asked before each session process starts: it returns extra environment
	// for the child, a function to tell once the pid is known, and one to call when it is gone.
	// It is how a sign-in link the CLI opens is tied to its session.
	Spawn     func(sessionID string) (env []string, started func(pid int), done func())
	OnUnknown func(where string, raw json.RawMessage)
	OnWire    func(sessionID, direction string, line []byte)
	// OnRateLimits is given the account's limits whenever a session's app-server reports them.
	OnRateLimits func(key string, raw json.RawMessage)
}

func (a *Adapter) Harness() string { return session.HarnessCodex }

// Capabilities: a message sent while Codex is working is delivered into the turn, and a thread
// can be forked through any finished turn (`thread/fork` with `lastTurnId`).
func (a *Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, Fork: session.ForkTurn}
}

func (a *Adapter) environment() []string {
	if a.Env != nil {
		return a.Env()
	}
	return os.Environ()
}

func lookup(env []string, name string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

// Policy is how a permission mode is asked of Codex (docs/contract.md, section 7): who approves
// what, and the sandbox it runs in.
type Policy struct {
	Approval any
	Reviewer string // "" leaves it to the user
	Sandbox  string // read-only | workspace-write | danger-full-access
}

func PolicyFor(mode string) Policy {
	switch mode {
	case session.ModeAsk:
		return Policy{Approval: "untrusted", Sandbox: "read-only"}
	case session.ModeAcceptEdits:
		return Policy{Approval: "on-request", Sandbox: "workspace-write"}
	case session.ModeAuto:
		return Policy{Approval: "on-request", Reviewer: "auto_review", Sandbox: "workspace-write"}
	}
	// Full access. Not "never": that would also refuse the prompts a person should still see
	// (a tool server asking them to sign in). T3 Code's choice, kept.
	return Policy{Approval: map[string]any{"granular": map[string]bool{
		"mcp_elicitations": true, "request_permissions": false, "rules": false, "sandbox_approval": false, "skill_approval": false}},
		Sandbox: "danger-full-access"}
}

// sandboxPolicy is the same sandbox in the form turn/start takes.
func (p Policy) sandboxPolicy(cwd string) map[string]any {
	switch p.Sandbox {
	case "read-only":
		return map[string]any{"type": "readOnly", "networkAccess": false}
	case "workspace-write":
		return map[string]any{"type": "workspaceWrite", "writableRoots": []string{cwd}, "networkAccess": false, "excludeTmpdirEnvVar": false, "excludeSlashTmp": false}
	}
	return map[string]any{"type": "dangerFullAccess"}
}

// mcpArgs configures the Outpost MCP servers of a named agent, added to the user's own (from
// their config.toml): the public one, and the on-device one over stdio.
func mcpArgs(s session.Session) []string {
	var args []string
	if s.MCPURL != "" {
		args = append(args, "-c", "mcp_servers.outpost.url="+strconv.Quote(s.MCPURL), "-c", `mcp_servers.outpost.scopes=["mcp:outpost"]`)
	}
	if len(s.LocalMCP) > 0 {
		quoted := make([]string, len(s.LocalMCP)-1)
		for i, a := range s.LocalMCP[1:] {
			quoted[i] = strconv.Quote(a)
		}
		args = append(args, "-c", "mcp_servers.outpost-local.command="+strconv.Quote(s.LocalMCP[0]),
			"-c", "mcp_servers.outpost-local.args=["+strings.Join(quoted, ",")+"]")
	}
	return args
}

// start runs an app-server in dir and initialises it. Nothing is opened in it yet.
func (a *Adapter) start(dir string, s session.Session) (*runtime, error) {
	env := a.environment()
	binary := cmp.Or(a.Binary, "codex")
	if !strings.Contains(binary, "/") {
		for _, d := range filepath.SplitList(lookup(env, "PATH")) {
			if st, err := os.Stat(filepath.Join(d, binary)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				binary = filepath.Join(d, binary)
				break
			}
		}
	}
	args := append([]string{"app-server"}, mcpArgs(s)...)
	cmd := exec.Command(binary, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	rt := &runtime{a: a, cmd: cmd, stdin: stdin, tr: NewTranslator(), conf: s,
		out: feed.New(), checkTerminals: make(chan struct{}, 1), waiters: map[string]chan *Response{}, done: make(chan struct{})}
	rt.tr.OnUnknown = a.OnUnknown
	rt.tr.Icons.Fetch = mcpicon.Fetch
	rt.tr.ImageDir = imageDir(env)
	cmd.Stderr = &rt.stderr
	started := func(int) {}
	if a.Spawn != nil && s.ID != "" {
		var extra []string
		extra, started, rt.gone = a.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := cmd.Start(); err != nil {
		rt.out.Stop()
		if rt.gone != nil {
			rt.gone()
		}
		return nil, fmt.Errorf("could not start Codex: %w", err)
	}
	started(cmd.Process.Pid)
	go rt.read(stdout)
	if _, err := rt.call("initialize", map[string]any{
		"clientInfo": map[string]any{"name": "outpost", "title": "Outpost", "version": cmp.Or(a.Version, "dev")},
		// The granular approval policy that full access uses is behind this flag.
		"capabilities": map[string]any{"experimentalApi": true, "requestAttestation": false}}, 60*time.Second); err != nil {
		rt.abandon()
		return nil, fmt.Errorf("Codex did not start: %w", err)
	}
	if err := rt.write(map[string]any{"method": "initialized"}); err != nil {
		rt.abandon()
		return nil, fmt.Errorf("Codex did not start: %w", err)
	}
	return rt, nil
}

// abandon ends a runtime whose events nobody will read: a catalog probe's, or one whose Open
// failed.
func (rt *runtime) abandon() {
	rt.out.Stop()
	_ = rt.Close()
}

// Open starts an app-server for a session and starts or resumes its thread.
func (a *Adapter) Open(_ context.Context, s session.Session) (session.Runtime, error) {
	rt, err := a.start(s.Cwd, s)
	if err != nil {
		return nil, err
	}
	// Until the service has been told which conversation this is, the process ending is not
	// the last word: that comes after.
	release := rt.out.Hold()
	defer release()
	fail := func(what string, err error) (session.Runtime, error) {
		rt.abandon()
		return nil, fmt.Errorf("Codex %s: %w", what, err)
	}
	policy := PolicyFor(s.Mode)
	params := map[string]any{"cwd": s.Cwd, "approvalPolicy": policy.Approval, "sandbox": policy.Sandbox, "developerInstructions": session.ClientNotes}
	if s.Instructions != "" {
		params["developerInstructions"] = s.Instructions
	}
	if policy.Reviewer != "" {
		params["approvalsReviewer"] = policy.Reviewer
	}
	if s.Model != nil && *s.Model != "" {
		params["model"] = *s.Model
	}
	method := "thread/start"
	if s.NativeID != nil && *s.NativeID != "" {
		method, params["threadId"], params["excludeTurns"] = "thread/resume", *s.NativeID, true
	} else if f := s.ForkedFrom; f != nil && f.NativeID != "" {
		// A fork not yet made: a new thread that holds the source's turns through the one named
		// (all of them when none is).
		method, params["threadId"], params["excludeTurns"] = "thread/fork", f.NativeID, true
		if f.NativeTurnID != "" {
			params["lastTurnId"] = f.NativeTurnID
		}
	} else if s.RequireResume {
		return fail("could not resume the conversation", errors.New("the Codex thread ID is missing"))
	}
	res, err := rt.call(method, params, 90*time.Second)
	if err != nil && method == "thread/resume" && strings.Contains(err.Error(), "no rollout found") {
		if s.RequireResume {
			return fail("could not resume the conversation", errors.New("the Codex rollout for this conversation is missing"))
		}
		// Codex names a thread when it is started but writes nothing down until its first
		// turn, so a thread opened and never prompted is gone after a restart. Nothing was said
		// in it; a new one takes its place, and the service is told the new id below.
		delete(params, "threadId")
		delete(params, "excludeTurns")
		method = "thread/start"
		res, err = rt.call(method, params, 90*time.Second)
	}
	if err != nil {
		return fail("could not open the conversation", err)
	}
	var opened struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model string `json:"model"`
	}
	if json.Unmarshal(res.Result, &opened) != nil || opened.Thread.ID == "" {
		return fail("could not open the conversation", errors.New("it did not say which conversation it opened"))
	}
	if method == "thread/resume" && opened.Thread.ID != *s.NativeID {
		return fail("could not resume the conversation", errors.New("the app-server returned a different thread ID"))
	}
	rt.mu.Lock()
	rt.tr.SetThread(opened.Thread.ID)
	rt.mu.Unlock()
	if a.OnRateLimits != nil {
		// Both callbacks run under rt.mu. A changed sign-in invalidates the binding,
		// including a change while the initial account read is in flight.
		changed := false
		rt.mu.Lock()
		rt.tr.onAccountChange = func() { changed = true; rt.tr.OnRateLimits = nil }
		rt.mu.Unlock()
		account := rt.readAccount()
		key := catalog.AccountKey(session.HarnessCodex, account.UserID, account.WorkspaceRouting.AccountID)
		rt.mu.Lock()
		if !changed && key != "" {
			rt.tr.OnRateLimits = func(raw json.RawMessage) { a.OnRateLimits(key, raw) }
		}
		rt.mu.Unlock()
	}
	meta := session.AdapterEvent{Kind: session.EventMeta, NativeSessionID: &opened.Thread.ID}
	if opened.Model != "" {
		meta.Model = &opened.Model
	}
	rt.out.Send(meta)
	go rt.watchTerminals(opened.Thread.ID)
	return rt, nil
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4096 {
		t.buf = t.buf[len(t.buf)-4096:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

type runtime struct {
	a      *Adapter
	cmd    *exec.Cmd
	stderr tailBuffer
	gone   func()     // told when the process has exited
	out    *feed.Feed // the only way events leave, and the only closer of the channel
	done   chan struct{}

	wmu   sync.Mutex // one line at a time on stdin
	stdin io.WriteCloser

	mu      sync.Mutex // the translator, the waiters and the configuration
	tr      *Translator
	conf    session.Session // mode, model and effort as last configured
	waiters map[string]chan *Response
	nextID  int
	closed  bool
	exited  bool // the reader has seen the process end; no answer will come to a new call
	// stopAsked: a stop came while turn/start was still unanswered, so there was no turn id to
	// stop yet. StartTurn sends it as soon as the id is known.
	stopAsked      bool
	terminals      []session.BackgroundTask
	checkTerminals chan struct{}
}

func (rt *runtime) Done() <-chan struct{} { return rt.done }

func (rt *runtime) Events() <-chan session.AdapterEvent { return rt.out.Events() }

func (rt *runtime) write(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	rt.wmu.Lock()
	defer rt.wmu.Unlock()
	if rt.a.OnWire != nil {
		rt.a.OnWire(rt.conf.ID, "out", line)
	}
	_, err = rt.stdin.Write(append(line, '\n'))
	return err
}

func (rt *runtime) read(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && rt.a.OnWire != nil {
			rt.a.OnWire(rt.conf.ID, "in", bytes.TrimSuffix(line, []byte{'\n'}))
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			rt.mu.Lock()
			res := rt.tr.Frame(line)
			var waiter chan *Response
			if res.Response != nil {
				waiter = rt.waiters[res.Response.ID]
				delete(rt.waiters, res.Response.ID)
			}
			rt.mu.Unlock()
			if waiter != nil {
				waiter <- res.Response
			}
			for _, reply := range res.Replies {
				_ = rt.write(reply)
			}
			for _, e := range res.Events {
				rt.out.Send(e)
				if (e.Item != nil && e.Item.ParentKey == "" && e.Item.Type == "command") || e.Kind == session.EventTurnEnded {
					rt.refreshTerminals()
				}
			}
		}
		if err != nil {
			break
		}
	}
	waitErr := rt.cmd.Wait()
	if rt.gone != nil {
		rt.gone()
	}
	rt.mu.Lock()
	inTurn, closed := rt.tr.InTurn(), rt.closed
	rt.exited = true
	for id, w := range rt.waiters {
		close(w)
		delete(rt.waiters, id)
	}
	// Sub-agents still at work went with the process.
	last := rt.tr.Gone()
	rt.mu.Unlock()
	exit := session.AdapterEvent{Kind: session.EventExit, Status: session.TurnInterrupted}
	if inTurn && !closed && waitErr != nil {
		// The process died here, on this machine, in the middle of a turn: a transport
		// failure, not something the model's provider said.
		exit.Status = session.TurnFailed
		exit.Failure = &session.Failure{Class: "transport", Message: cmp.Or(rt.stderr.String(), "Codex stopped unexpectedly.")}
	}
	// Never waits: the feed queues, and delivers the exit after everything before it.
	rt.out.Finish(append(last, exit)...)
	close(rt.done)
}

// call sends a request and waits for the app-server's answer.
func (rt *runtime) call(method string, params any, timeout time.Duration) (*Response, error) {
	rt.mu.Lock()
	if rt.exited {
		rt.mu.Unlock()
		return nil, errors.New(cmp.Or(rt.stderr.String(), "the process exited"))
	}
	rt.nextID++
	id := fmt.Sprintf("op-%d", rt.nextID)
	ch := make(chan *Response, 1)
	rt.waiters[id] = ch
	rt.mu.Unlock()
	if err := rt.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case res, ok := <-ch:
		if !ok || res == nil {
			return nil, errors.New(cmp.Or(rt.stderr.String(), "the process exited"))
		}
		if res.Error != "" {
			return res, errors.New(res.Error)
		}
		return res, nil
	case <-time.After(timeout):
		rt.mu.Lock()
		delete(rt.waiters, id)
		rt.mu.Unlock()
		return nil, errors.New("no answer from Codex")
	}
}

func input(in session.TurnInput) []map[string]any {
	out := []map[string]any{{"type": "text", "text": in.Text, "text_elements": []any{}}}
	for _, path := range in.Images {
		out = append(out, map[string]any{"type": "localImage", "path": path})
	}
	return out
}

// StartTurn hands Codex a prompt. The permission mode, model and effort ride along, so a change
// made between turns takes effect without restarting anything.
func (rt *runtime) StartTurn(in session.TurnInput) error {
	rt.mu.Lock()
	thread, conf := rt.tr.ThreadID(), rt.conf
	rt.tr.BeginStart()
	rt.mu.Unlock()
	policy := PolicyFor(conf.Mode)
	params := map[string]any{"threadId": thread, "input": input(in), "approvalPolicy": policy.Approval, "sandboxPolicy": policy.sandboxPolicy(conf.Cwd)}
	if policy.Reviewer != "" {
		params["approvalsReviewer"] = policy.Reviewer
	} else {
		params["approvalsReviewer"] = "user"
	}
	if in.MessageID != "" {
		params["clientUserMessageId"] = in.MessageID
	}
	if conf.Model != nil && *conf.Model != "" {
		params["model"] = *conf.Model
	}
	if conf.Effort != nil && *conf.Effort != "" {
		params["effort"] = *conf.Effort
	}
	method := "turn/start"
	compacting := strings.TrimSpace(in.Text) == "/compact" && len(in.Images) == 0
	if compacting {
		// The app-server takes no slash commands. It compacts as a turn of its own, with the
		// same turn/started and turn/completed as any other, but answers with no turn id.
		method, params = "thread/compact/start", map[string]any{"threadId": thread}
	}
	rt.mu.Lock()
	ended := rt.tr.LastEnded()
	rt.mu.Unlock()
	res, err := rt.call(method, params, 60*time.Second)
	// turn/start answers with the turn's id before turn/started arrives. From here a stop or a
	// steer can name the turn, and a stop that came while this was unanswered is sent now.
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err == nil {
		_ = json.Unmarshal(res.Result, &started)
	}
	if err == nil && compacting {
		// No id in the answer: the turn is still being started until turn/started names it, so
		// a stop in the meantime is held and sent then, as for any other turn.
		if started.Turn.ID = rt.awaitTurn(ended, 30*time.Second); started.Turn.ID == "" {
			err = errors.New("Codex did not start compacting")
		}
	}
	rt.mu.Lock()
	rt.tr.Started(started.Turn.ID)
	stop := rt.stopAsked && !rt.tr.Starting()
	if stop {
		rt.stopAsked = false
	}
	turn := rt.tr.TurnID()
	rt.mu.Unlock()
	if err != nil {
		return err
	}
	if stop && turn != "" {
		if _, err := rt.call("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, 30*time.Second); err != nil && rt.a.Logf != nil {
			rt.a.Logf("codex: stopping a turn as it started: %v", err)
		}
	}
	return nil
}

// awaitTurn waits for turn/started to name the running turn, and gives its id: the one that
// ended, if it was over before this looked, or "" if none came.
func (rt *runtime) awaitTurn(endedBefore string, limit time.Duration) string {
	deadline := time.Now().Add(limit)
	for {
		rt.mu.Lock()
		id, ended := rt.tr.TurnID(), rt.tr.LastEnded()
		rt.mu.Unlock()
		if id == "" && ended != endedBefore {
			id = ended // Started takes an ended turn's id as already over
		}
		if id != "" || time.Now().After(deadline) {
			return id
		}
		select {
		case <-rt.done:
			return ""
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Steer adds a message to the turn in progress.
func (rt *runtime) Steer(in session.TurnInput) error {
	rt.mu.Lock()
	thread, turn := rt.tr.ThreadID(), rt.tr.TurnID()
	rt.mu.Unlock()
	if turn == "" {
		return &session.TurnEndedError{Reason: "no turn is running"}
	}
	params := map[string]any{"threadId": thread, "expectedTurnId": turn, "input": input(in)}
	if in.MessageID != "" {
		params["clientUserMessageId"] = in.MessageID
	}
	_, err := rt.call("turn/steer", params, 60*time.Second)
	// A compaction cannot be steered either: the message waits for it to end, like one that
	// missed its turn.
	if err != nil && (strings.Contains(err.Error(), "no active turn") || strings.Contains(strings.ToLower(err.Error()), "expected turn") ||
		strings.Contains(err.Error(), "cannot steer a compact turn")) {
		// Codex refused because the turn it was meant for is over (seen as "no active turn to
		// steer"), or a newer one has taken its place.
		return &session.TurnEndedError{Reason: err.Error()}
	}
	return err
}

// Interrupt stops the turn in progress. A stop that comes after turn/start was sent but before
// it answered has no turn id to name yet; it is kept and sent the moment the id is known.
func (rt *runtime) Interrupt() error {
	rt.mu.Lock()
	thread, turn := rt.tr.ThreadID(), rt.tr.TurnID()
	if turn == "" && rt.tr.Starting() {
		rt.stopAsked = true
	}
	rt.mu.Unlock()
	if turn == "" {
		return nil
	}
	_, err := rt.call("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, 30*time.Second)
	return err
}

func (rt *runtime) Answer(key string, a session.Answer) error {
	rt.mu.Lock()
	reply, ok := rt.tr.Answer(key, a)
	rt.mu.Unlock()
	if !ok {
		return errors.New("that request is no longer open")
	}
	return rt.write(reply)
}

// Configure records the new mode, model and effort. They are sent with the next turn.
func (rt *runtime) Configure(c session.Config) error {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if c.Mode != "" {
		rt.conf.Mode = c.Mode
	}
	rt.conf.Plan = c.Plan
	if c.Model != nil {
		rt.conf.Model = c.Model
	}
	if c.Effort != nil {
		rt.conf.Effort = c.Effort
	}
	return nil
}

// ChildCommand only accepts the native child identity from a session-owned, stored card.
func (rt *runtime) ChildCommand(item *session.Item, op string, in session.TurnInput) error {
	var card struct {
		ChildSessionID, Title, Prompt, Result, Model, Role string
		ToolCount, TurnCount                               *int
		CanAcceptDirectInput                               *bool
	}
	if err := json.Unmarshal(item.Body, &card); err != nil {
		return err
	}
	child := card.ChildSessionID
	rt.mu.Lock()
	if child == "" || child == rt.tr.ThreadID() || item.NativeID == nil || *item.NativeID != "agent:"+child {
		rt.mu.Unlock()
		return errors.New("invalid child thread")
	}
	ag := rt.tr.agents[child]
	restore := ag == nil
	if restore {
		if op == "subagent.stop" {
			rt.mu.Unlock()
			return errors.New("this child has no active turn")
		}
		ag = &agent{key: *item.NativeID, title: card.Title, prompt: card.Prompt, result: card.Result, model: card.Model, role: card.Role, status: item.Status, direct: card.CanAcceptDirectInput}
		if card.ToolCount != nil && card.TurnCount != nil {
			ag.previousTools, ag.previousTurns = *card.ToolCount, *card.TurnCount
		} else {
			ag.unknownTotals = true
		}
		rt.tr.agents[child] = ag
	}
	rt.mu.Unlock()
	if restore {
		reply, err := rt.call("thread/resume", map[string]any{"threadId": child, "excludeTurns": true}, 60*time.Second)
		if err != nil {
			rt.mu.Lock()
			delete(rt.tr.agents, child)
			rt.mu.Unlock()
			return err
		}
		var resumed struct {
			Thread struct{ CanAcceptDirectInput *bool }
		}
		if json.Unmarshal(reply.Result, &resumed) == nil && resumed.Thread.CanAcceptDirectInput != nil {
			rt.mu.Lock()
			ag.direct = resumed.Thread.CanAcceptDirectInput
			rt.mu.Unlock()
		}
	}
	rt.mu.Lock()
	turn, status, idle, direct := ag.activeTurn, ag.status, ag.idle, ag.direct
	rt.mu.Unlock()
	params := map[string]any{"threadId": child}
	method := "turn/start"
	if op == "subagent.stop" {
		if turn == "" {
			return errors.New("this child has no active turn")
		}
		params["turnId"] = turn
		method = "turn/interrupt"
	} else {
		if direct != nil && !*direct {
			return errors.New("Codex does not accept direct input for this child")
		}
		params["input"] = input(in)
		params["clientUserMessageId"] = in.MessageID
		if turn != "" {
			method = "turn/steer"
			params["expectedTurnId"] = turn
		} else if status == session.ItemRunning && !idle {
			return errors.New("the child's active turn is not available yet")
		}
	}
	res, err := rt.call(method, params, 60*time.Second)
	if err == nil && method == "turn/start" {
		var start struct{ Turn struct{ ID string } }
		if json.Unmarshal(res.Result, &start) == nil && start.Turn.ID != "" {
			rt.mu.Lock()
			if !ag.turns[start.Turn.ID] {
				ag.activeTurn = start.Turn.ID
			}
			rt.mu.Unlock()
		}
	}
	return err
}

// Close ends the app-server and everything it started.
func (rt *runtime) Close() error {
	rt.mu.Lock()
	already := rt.closed
	rt.closed = true
	rt.mu.Unlock()
	if already {
		return nil
	}
	_ = rt.stdin.Close()
	select {
	case <-rt.done:
		return nil
	case <-time.After(2 * time.Second):
	}
	if rt.cmd.Process != nil {
		_ = syscall.Kill(-rt.cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-rt.done:
			return nil
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-rt.cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	// Bounded even now: something outside the process group holding its output open must not
	// keep the caller here. The reader still finishes the feed whenever the output ends.
	select {
	case <-rt.done:
	case <-time.After(5 * time.Second):
	}
	return nil
}

// imageDir is where Codex keeps the images it generates: generated images it did not save
// are written beside them.
func imageDir(env []string) string {
	home := lookup(env, "CODEX_HOME")
	if home == "" {
		if h := lookup(env, "HOME"); h != "" {
			home = filepath.Join(h, ".codex")
		} else if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "generated_images")
}
