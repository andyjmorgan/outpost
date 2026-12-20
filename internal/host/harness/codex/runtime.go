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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpicon"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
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
// can be forked through any finished turn (`thread/fork` with `lastTurnId`). Which Outpost tools
// it calls without asking is a launch argument (mcpArgs).
func (a *Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, Fork: session.ForkTurn, ApprovalsAtStart: true}
}

// environment is what the CLI runs in (hostenv.Harness: on Windows, nothing named without a
// path is looked for in the session's folder first).
func (a *Adapter) environment() []string {
	if a.Env != nil {
		return hostenv.Harness(a.Env())
	}
	return hostenv.Harness(os.Environ())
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
	case session.ModeFullAccess:
		// Not "never": that would also refuse the prompts a person should still see (a tool
		// server asking them to sign in).
		return Policy{Approval: map[string]any{"granular": map[string]bool{
			"mcp_elicitations": true, "request_permissions": false, "rules": false, "sandbox_approval": false, "skill_approval": false}},
			Sandbox: "danger-full-access"}
	}
	// A mode this build does not know asks first, as the Claude adapter does: never full access
	// by falling through.
	return Policy{Approval: "untrusted", Sandbox: "read-only"}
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

// autoApproved are the Outpost tools a session that is not in full access may still call without
// being asked: the ones that only read, and the ones that reach nobody but the owner
// (notify_operator, and a named agent filing or withdrawing its own question: asking leave to
// ask would defeat it). Every other tool acts (starts, steers, answers or stops a session, or
// changes a named agent), and a tool this list does not know is asked about.
var autoApproved = []string{"whoami", "machines_list", "sessions_list", "session_read", "usage_read", "folders_list",
	"github_repos_list", "github_branches_list", "groups_list", "notify_operator",
	"questions_list", "question_read", "question_ask", "question_withdraw"}

// AutoApproved lists the Outpost tools a session outside full access calls without being asked.
func AutoApproved() []string { return slices.Clone(autoApproved) }

// approvalArgs says which of an Outpost server's tools Codex may call without asking, which
// follows the session's permission mode. In full access (a named agent working unattended)
// all of them: without approve, Codex asks before every tool call. In any other mode, and in a
// mode this build does not know, only the tools that read: one that acts goes to whoever
// approves for the session, as a command would, or a session started to ask first could start
// another in full access, or answer another session's request, with one unasked call. The
// default is prompt and the exceptions are per tool, so a Codex that does not read the per-tool
// setting asks about everything.
func approvalArgs(server, mode string) []string {
	key := "mcp_servers." + server
	if mode == session.ModeFullAccess {
		return []string{"-c", key + `.default_tools_approval_mode="approve"`}
	}
	args := []string{"-c", key + `.default_tools_approval_mode="prompt"`}
	for _, tool := range autoApproved {
		args = append(args, "-c", key+".tools."+tool+`.approval_mode="approve"`)
	}
	return args
}

// mcpArgs configures the Outpost MCP servers of a session, added to the user's own (from
// their config.toml): the public one, and the on-device one over stdio. They are launch
// arguments, so they hold for the life of the process (Capabilities.ApprovalsAtStart).
func mcpArgs(s session.Session) []string {
	var args []string
	if s.MCPURL != "" {
		args = append(args, "-c", "mcp_servers.outpost.url="+strconv.Quote(s.MCPURL), "-c", `mcp_servers.outpost.scopes=["mcp:outpost"]`)
		args = append(args, approvalArgs("outpost", s.Mode)...)
	}
	if len(s.LocalMCP) > 0 {
		quoted := make([]string, len(s.LocalMCP)-1)
		for i, a := range s.LocalMCP[1:] {
			quoted[i] = strconv.Quote(a)
		}
		args = append(args, "-c", "mcp_servers.outpost-local.command="+strconv.Quote(s.LocalMCP[0]),
			"-c", "mcp_servers.outpost-local.args=["+strings.Join(quoted, ",")+"]")
		args = append(args, approvalArgs("outpost-local", s.Mode)...)
	}
	return args
}

// start runs an app-server in dir and initialises it. Nothing is opened in it yet.
func (a *Adapter) start(dir string, s session.Session) (*runtime, error) {
	env := a.environment()
	binary := cmp.Or(a.Binary, "codex")
	if !hostenv.IsPath(binary) {
		if found := hostenv.LookPath(env, binary); found != "" {
			binary = found
		}
	}
	args := append([]string{"app-server"}, mcpArgs(s)...)
	cmd := exec.Command(binary, args...)
	cmd.Dir, cmd.Env = dir, env
	procgroup.Own(cmd)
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
	if err := procgroup.Start(cmd); err != nil {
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
		"capabilities": map[string]any{"experimentalApi": true, "requestAttestation": false}}, initializeWait); err != nil {
		if errors.Is(err, errNoAnswer) {
			err = rt.startTimeout(initializeWait)
			rt.abandon()
			return nil, err
		}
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
		if errors.Is(err, errNoAnswer) {
			// Opening a conversation starts its MCP servers: a slow one hangs it here.
			err = rt.startTimeout(openWait)
			rt.abandon()
			return nil, err
		}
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
	res, err := rt.call(method, params, openWait)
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
		res, err = rt.call(method, params, openWait)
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
	skillsMu       sync.Mutex
	skills         []skill
	skillsRevision uint64
	a              *Adapter
	cmd            *exec.Cmd
	stderr         tailBuffer
	gone           func()     // told when the process has exited
	out            *feed.Feed // the only way events leave, and the only closer of the channel
	done           chan struct{}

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
	stopAsked bool
	terminals []session.BackgroundTask
	// What is known of each background terminal beyond the list: its process by item id, those
	// asked to stop, those whose end was passed on, and how far into each one's output (by
	// process and item) has been.
	terminalOf     map[string]string
	stopping       map[string]bool // asked to stop, no answer yet
	stopped        map[string]bool // stopped, as Codex said
	held           map[string]session.AdapterEvent
	unlisted       map[string]session.AdapterEvent
	unlistedOrder  []string
	ended          map[string]endedTerminal
	outputAt       map[string]int
	outputDone     map[string]bool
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
				rt.terminalEnded(e)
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
	// From here on Codex may have the call: no answer is not a refusal, and says so.
	if err := rt.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, &session.UncertainError{Err: err}
	}
	select {
	case res, ok := <-ch:
		if !ok || res == nil {
			return nil, &session.UncertainError{Err: errors.New(cmp.Or(rt.stderr.String(), "the process exited"))}
		}
		if res.Error != "" {
			return res, errors.New(res.Error)
		}
		return res, nil
	case <-time.After(timeout):
		rt.mu.Lock()
		delete(rt.waiters, id)
		rt.mu.Unlock()
		return nil, &session.UncertainError{Err: errNoAnswer}
	}
}

// errNoAnswer is call's error, inside an UncertainError, when the app-server said nothing in
// time.
var errNoAnswer = errors.New("no answer from Codex")

// Codex has this long to answer initialize, and then this long to open a conversation, which
// starts its MCP servers.
var (
	initializeWait = 60 * time.Second
	openWait       = 90 * time.Second
)

// startTimeout is a start that got no answer in wait, with what Codex printed meanwhile.
func (rt *runtime) startTimeout(wait time.Duration) error {
	return &session.StartTimeout{Harness: "Codex", Wait: wait, Output: session.StartOutput(rt.stderr.String())}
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
	id, err := rt.startInput(thread, conf, in)
	rt.mu.Lock()
	rt.tr.Started(id)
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
	// Codex checks steers against the enclosing review, even when its worker has another ID.
	thread, turn := rt.tr.ThreadID(), cmp.Or(rt.tr.reviewTurnID, rt.tr.TurnID())
	rt.mu.Unlock()
	if turn == "" {
		return &session.TurnEndedError{Reason: "no turn is running"}
	}
	params := map[string]any{"threadId": thread, "expectedTurnId": turn, "input": rt.skillInput(in)}
	if in.MessageID != "" {
		params["clientUserMessageId"] = in.MessageID
	}
	_, err := rt.call("turn/steer", params, 60*time.Second)
	if err == nil {
		return nil
	}
	// Review and compaction refuse follow-ups. Requeue the message just as we do when its
	// target turn has already ended.
	reason := strings.ToLower(err.Error())
	if strings.Contains(reason, "no active turn") || strings.Contains(reason, "expected turn") || strings.Contains(reason, "expected active turn id") ||
		strings.Contains(reason, "cannot steer a compact turn") || strings.Contains(reason, "cannot steer a review turn") {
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

// childCard is what a stored sub-agent card says about the native agent it stands for. Only a
// card whose own native id names its thread is taken: a body cannot point at another thread.
type childCard struct {
	ChildSessionID, Title, Prompt, Result, Model, Role, AgentPath string
	ToolCount, TurnCount                                          *int
	CanAcceptDirectInput                                          *bool
}

func readChild(item *session.Item) (*childCard, error) {
	var card childCard
	if err := json.Unmarshal(item.Body, &card); err != nil {
		return nil, err
	}
	if card.ChildSessionID == "" || item.NativeID == nil || *item.NativeID != "agent:"+card.ChildSessionID {
		return nil, errors.New("invalid child thread")
	}
	return &card, nil
}

// childRoute: an agent that takes direct input gets it, as Codex's own clients send it. One
// that does not (a native multi-agent child) is left mail while it works, which it reads at its
// next step; mail does not wake an idle or finished one, so that one is reached by its parent
// with followup_task, which does. Mail and the parent both need the agent's path.
func childRoute(direct *bool, path string, working bool) (string, error) {
	switch {
	case direct == nil || *direct:
		return session.ChildDirect, nil
	case path == "":
		return "", errors.New("this agent has no address to send to")
	case working:
		return session.ChildMail, nil
	default:
		return session.ChildParent, nil
	}
}

// ChildRoute reads the agent's state from the open app-server when it knows the agent, and
// from the card otherwise: with no app-server running, no agent is working.
func (a *Adapter) ChildRoute(item *session.Item, open session.Runtime) (string, error) {
	card, err := readChild(item)
	if err != nil {
		return "", err
	}
	if rt, ok := open.(*runtime); ok {
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if card.ChildSessionID == rt.tr.ThreadID() {
			return "", errors.New("invalid child thread")
		}
		if ag := rt.tr.agents[card.ChildSessionID]; ag != nil {
			return childRoute(cmp.Or(ag.direct, card.CanAcceptDirectInput), cmp.Or(ag.path, card.AgentPath), ag.working())
		}
	}
	return childRoute(card.CanAcceptDirectInput, card.AgentPath, false)
}

// ChildRelay asks the parent to follow up with the agent at its path.
func (a *Adapter) ChildRelay(item *session.Item, text string) (string, error) {
	card, err := readChild(item)
	if err != nil {
		return "", err
	}
	if card.AgentPath == "" {
		return "", errors.New("this agent has no address to send to")
	}
	return session.RelayRequest(card.Title, card.AgentPath, "followup_task", text), nil
}

// working: the agent has a turn under way, so mail left for it is read.
func (ag *agent) working() bool {
	return ag.activeTurn != "" || ag.status == session.ItemRunning && !ag.idle
}

// mailFrom is the sender an agent's mail is addressed from: its parent's path.
func mailFrom(path string) (string, bool) {
	i := strings.LastIndex(path, "/")
	if i <= 0 || i == len(path)-1 {
		return "", false
	}
	return path[:i], true
}

// ChildCommand delivers to or stops a sub-agent from its session-owned, stored card.
func (rt *runtime) ChildCommand(item *session.Item, op, route string, in session.TurnInput) error {
	card, err := readChild(item)
	if err != nil {
		return err
	}
	child := card.ChildSessionID
	rt.mu.Lock()
	if child == rt.tr.ThreadID() {
		rt.mu.Unlock()
		return errors.New("invalid child thread")
	}
	ag := rt.tr.agents[child]
	if op == "subagent.send" && route == session.ChildMail {
		// Native mail is only for an agent this app-server knows to be a native child.
		path := card.AgentPath
		if ag != nil {
			path = cmp.Or(ag.path, path)
		}
		live := ag != nil && ag.direct != nil && !*ag.direct
		rt.mu.Unlock()
		if !live {
			return errors.New("this agent is not running here")
		}
		return rt.mail(child, path, in)
	}
	restore := ag == nil
	if restore {
		if op == "subagent.stop" {
			rt.mu.Unlock()
			return errors.New("this child has no active turn")
		}
		ag = &agent{key: *item.NativeID, title: card.Title, prompt: card.Prompt, result: card.Result, model: card.Model, role: card.Role,
			status: item.Status, direct: card.CanAcceptDirectInput, path: card.AgentPath}
		if card.ToolCount != nil && card.TurnCount != nil {
			ag.previousTools, ag.previousTurns = *card.ToolCount, *card.TurnCount
		} else {
			ag.unknownTotals = true
		}
		rt.tr.agents[child] = ag
	}
	rt.mu.Unlock()
	if restore {
		// The child is resumed under the session's permission mode, as its parent was: left out,
		// it would run under whatever the person's own Codex configuration defaults to.
		rt.mu.Lock()
		policy := PolicyFor(rt.conf.Mode)
		rt.mu.Unlock()
		resume := map[string]any{"threadId": child, "excludeTurns": true, "approvalPolicy": policy.Approval, "sandbox": policy.Sandbox}
		if policy.Reviewer != "" {
			resume["approvalsReviewer"] = policy.Reviewer
		}
		reply, err := rt.call("thread/resume", resume, 60*time.Second)
		if err != nil {
			rt.mu.Lock()
			delete(rt.tr.agents, child)
			rt.mu.Unlock()
			// Resuming sends nothing to the agent: whatever came of it, the message is unsent.
			var unsure *session.UncertainError
			if errors.As(err, &unsure) {
				return unsure.Err
			}
			return err
		}
		var resumed struct {
			Thread struct{ CanAcceptDirectInput *bool }
		}
		if json.Unmarshal(reply.Result, &resumed) == nil && resumed.Thread.CanAcceptDirectInput != nil {
			rt.mu.Lock()
			now := resumed.Thread.CanAcceptDirectInput
			changed := ag.direct == nil || *ag.direct != *now
			ag.direct = now
			card := ag.event()
			rt.mu.Unlock()
			// The stored card did not say (an older one) or said otherwise: it is reported
			// again, so a client stops offering a route the agent does not take.
			if changed && rt.out != nil {
				rt.out.Send(card)
			}
			if op == "subagent.send" && route == session.ChildDirect && !*now {
				return fmt.Errorf("Codex does not accept direct input for this child: %w", session.ErrRouteChanged)
			}
		}
	}
	rt.mu.Lock()
	turn, status, idle, direct, conf := ag.activeTurn, ag.status, ag.idle, ag.direct, rt.conf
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
			return fmt.Errorf("Codex does not accept direct input for this child: %w", session.ErrRouteChanged)
		}
		params["input"] = input(in)
		params["clientUserMessageId"] = in.MessageID
		if turn != "" {
			method = "turn/steer"
			params["expectedTurnId"] = turn
		} else if status == session.ItemRunning && !idle {
			return errors.New("the child's active turn is not available yet")
		} else {
			// A new turn in the child carries the session's permission mode, as StartTurn's does.
			policy := PolicyFor(conf.Mode)
			params["approvalPolicy"], params["sandboxPolicy"] = policy.Approval, policy.sandboxPolicy(conf.Cwd)
			params["approvalsReviewer"] = cmp.Or(policy.Reviewer, "user")
		}
	}
	res, err := rt.call(method, params, 60*time.Second)
	if err != nil && method != "turn/interrupt" && res != nil && strings.Contains(res.Error, directRefused) {
		// Codex answered with that refusal, so it took nothing: the agent is a native child
		// after all, and its card is reported again so a client offers mail or the parent
		// instead. Only an answer counts. A call that got none (its error may quote the dying
		// process's stderr, refusal and all) may have been taken, and stays uncertain.
		rt.mu.Lock()
		ag.direct = childPtr(false)
		card := ag.event()
		rt.mu.Unlock()
		if rt.out != nil {
			rt.out.Send(card)
		}
		return fmt.Errorf("%v: %w", err, session.ErrRouteChanged)
	}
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

// directRefused is how Codex refuses a client's input to a native multi-agent child.
const directRefused = "direct app-server input is not allowed for multi-agent v2 sub-agents"

// mail leaves the person's text in a native child's mailbox: the one way Codex takes a message
// for such a child from a client (thread/inject_items with a single plaintext agent message).
// It is addressed from the agent's parent, the only sender a native child takes work from, and
// says in its own words that the person wrote it. Codex accepting it means it is queued, not
// read.
func (rt *runtime) mail(thread, path string, in session.TurnInput) error {
	from, ok := mailFrom(path)
	if !ok {
		return errors.New("this agent has no address to send to")
	}
	if len(in.Images) > 0 {
		return errors.New("only text can be left for this agent")
	}
	text := "Message from the user, sent from Outpost (not written by your parent agent):\n\n" + in.Text
	item := map[string]any{"type": "agent_message", "author": from, "recipient": path,
		"content": []map[string]any{{"type": "input_text", "text": text}}}
	_, err := rt.call("thread/inject_items", map[string]any{"threadId": thread, "items": []any{item}}, 60*time.Second)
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
		_ = procgroup.Stop(rt.cmd.Process.Pid)
		select {
		case <-rt.done:
			return nil
		case <-time.After(3 * time.Second):
			_ = procgroup.Kill(rt.cmd.Process.Pid)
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
	home := hostenv.Get(env, "CODEX_HOME")
	if home == "" {
		if h := hostHome(env); h != "" {
			home = filepath.Join(h, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "generated_images")
}

var (
	_ session.ChildMessenger = (*Adapter)(nil)
	_ session.ChildCommander = (*runtime)(nil)
)

func childPtr[T any](v T) *T { return &v }
