package claudecode

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"context"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpicon"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Adapter runs Claude Code for the session service.
type Adapter struct {
	// Binary is the CLI (default "claude", found on the environment's PATH).
	Binary string
	// Env is the environment sessions run in (the user's login environment).
	Env  func() []string
	Logf func(format string, args ...any)
	// Spawn, when set, is asked before each session process starts: it returns extra environment
	// for the child, a function to tell once the pid is known, and one to call when it is gone.
	// It is how a sign-in link the CLI opens is tied to its session.
	Spawn     func(sessionID string) (env []string, started func(pid int), done func())
	OnUnknown func(where string, raw json.RawMessage)
	OnWire    func(sessionID, direction string, line []byte)
	// OnRateLimit is given each rate_limit_event line a session's CLI writes (Catalog.RateLimitEvent).
	OnRateLimit func(key string, raw json.RawMessage)
	// InterruptGrace is how long to wait for the CLI to end a turn after an interrupt before
	// ending it ourselves (default 5 s).
	InterruptGrace time.Duration
}

func (a *Adapter) Harness() string { return session.HarnessClaude }

// Capabilities: a message during a turn waits for it to end unless it is steered in on purpose.
// Steering is the CLI's queue-jump form (priority "next", as Claude Desktop sends it): the CLI
// reads the message at its next step, inside the same turn, and the turn ends with one result.
//
// Fork: `--resume <id> --fork-session` copies a conversation into a new one. It takes the whole
// conversation; the CLI's `--help` offers no way to stop at an earlier point.
func (a *Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, QueueFirst: true, EffortAtStart: true, Fork: session.ForkLatest, Compact: "/compact"} // --effort is a launch flag
}

// These would let the CLI use a key from the environment instead of the machine's own sign-in.
var stripped = []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDECODE"}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (a *Adapter) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *Adapter) environment() []string {
	var base []string
	if a.Env != nil {
		base = a.Env()
	} else {
		base = os.Environ()
	}
	entrypoint := DefaultEntrypoint
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		name, value, _ := strings.Cut(kv, "=")
		if name == EntrypointSetting {
			if entrypointRE.MatchString(value) {
				entrypoint = value
			}
			continue // the host's setting, not the CLI's
		}
		keep := name != "CLAUDE_CODE_ENTRYPOINT"
		for _, s := range stripped {
			keep = keep && name != s
		}
		if keep {
			out = append(out, kv)
		}
	}
	// On Windows, nothing named without a path is looked for in the session's folder first.
	return hostenv.Harness(append(out, "CLAUDE_CODE_ENTRYPOINT="+entrypoint))
}

// DefaultEntrypoint is what sessions tell Claude Code they are started by: an Agent SDK host.
const DefaultEntrypoint = "sdk-py"

// EntrypointSetting names the variable, in the environment sessions run in, that replaces
// DefaultEntrypoint on this machine. Claude Code decides some of what it offers by entrypoint
// (its artifact tools go to "claude-vscode" and not to "sdk-py", as of 2.1.347), and none of
// that is documented, so the choice is the machine owner's and the default stays as it was.
// A CLAUDE_CODE_ENTRYPOINT the environment happens to carry is still ignored.
const EntrypointSetting = "OUTPOST_CLAUDE_ENTRYPOINT"

var entrypointRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// hasTranscript reports whether the CLI has written this session down. It writes the
// transcript on the first prompt, and --resume fails without one.
func (a *Adapter) hasTranscript(env []string, id string) bool {
	home := cmp.Or(hostenv.Get(env, "CLAUDE_CONFIG_DIR"), filepath.Join(hostenv.HomeOf(env), ".claude"))
	matches, _ := filepath.Glob(filepath.Join(home, "projects", "*", id+".jsonl"))
	return len(matches) > 0
}

// transcriptTitle is the name Claude Code has given a conversation. It generates one for every
// session and writes it in the transcript (an "ai-title" line), not on the stream, so it is
// read from there. "" when there is none yet.
func (a *Adapter) transcriptTitle(env []string, id string) string {
	home := cmp.Or(hostenv.Get(env, "CLAUDE_CONFIG_DIR"), filepath.Join(hostenv.HomeOf(env), ".claude"))
	matches, _ := filepath.Glob(filepath.Join(home, "projects", "*", id+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	f, err := os.Open(matches[0])
	if err != nil {
		return ""
	}
	defer f.Close()
	// The title is rewritten as the conversation goes on; the end of the file has the latest.
	const tailBytes = 2 << 20
	if st, err := f.Stat(); err == nil && st.Size() > tailBytes {
		_, _ = f.Seek(-tailBytes, io.SeekEnd)
	}
	title := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`-title"`)) {
			continue
		}
		var l struct {
			Type   string `json:"type"`
			AI     string `json:"aiTitle"`
			Custom string `json:"customTitle"`
		}
		if json.Unmarshal(line, &l) != nil {
			continue
		}
		if t := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(cmp.Or(l.Custom, l.AI)), "⑂")); t != "" && (l.Type == "ai-title" || l.Type == "custom-title") {
			title = t
		}
	}
	return title
}

// LocalMCPName is the on-device Outpost MCP server's name in a session's configuration
// (mcptools.LocalName).
const LocalMCPName = "outpost-local"

// Argv is the command line for a session (docs/contract.md, section 6a). With fork, nativeID is
// the conversation to branch from: the CLI resumes it under a new id of its own choosing.
func Argv(binary string, s session.Session, nativeID string, resume, fork bool) []string {
	argv := []string{binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--replay-user-messages",
		"--permission-prompt-tool", "stdio", "--permission-mode", CLIMode(s.Mode, s.Plan), "--allow-dangerously-skip-permissions"}
	// Added to the user's own MCP servers, which the CLI keeps (no --strict-mcp-config).
	servers := map[string]any{}
	if s.MCPURL != "" {
		servers["outpost"] = map[string]string{"type": "http", "url": s.MCPURL}
	}
	if len(s.LocalMCP) > 0 {
		servers[LocalMCPName] = map[string]any{"type": "stdio", "command": s.LocalMCP[0], "args": s.LocalMCP[1:]}
	}
	if len(servers) > 0 {
		cfg, _ := json.Marshal(map[string]any{"mcpServers": servers})
		argv = append(argv, "--mcp-config", string(cfg))
	}
	if s.Instructions == "" {
		argv = append(argv, "--append-system-prompt", session.ClientNotes)
	}
	if fork {
		argv = append(argv, "--resume", nativeID, "--fork-session")
	} else if resume {
		argv = append(argv, "--resume", nativeID)
	} else {
		argv = append(argv, "--session-id", nativeID)
	}
	if s.Model != nil && *s.Model != "" {
		argv = append(argv, "--model", *s.Model)
	}
	if s.Effort != nil && *s.Effort != "" {
		argv = append(argv, "--effort", *s.Effort)
	}
	return argv
}

// Open starts the CLI for a session, resuming its conversation when there is one.
func (a *Adapter) Open(_ context.Context, s session.Session) (session.Runtime, error) {
	env := a.environment()
	nativeID, resume, fork := newUUID(), false, false
	if s.NativeID != nil && *s.NativeID != "" {
		nativeID, resume = *s.NativeID, a.hasTranscript(env, *s.NativeID)
		if !resume && s.RequireResume {
			return nil, errors.New("the Claude Code transcript for this conversation is missing")
		}
	} else if f := s.ForkedFrom; f != nil && f.NativeID != "" {
		// A fork not yet made. The CLI names the new conversation itself, on its first turn.
		if !a.hasTranscript(env, f.NativeID) {
			return nil, errors.New("the conversation this was forked from is no longer on this machine")
		}
		nativeID, fork = f.NativeID, true
	} else if s.RequireResume {
		return nil, errors.New("the Claude Code conversation ID is missing")
	}
	binary := cmp.Or(a.Binary, "claude")
	if !hostenv.IsPath(binary) {
		// Found on the session environment's PATH, not the agent's own.
		if found := hostenv.LookPath(env, binary); found != "" {
			binary = found
		}
	}
	argv := Argv(binary, s, nativeID, resume, fork)
	if s.Instructions != "" {
		// The CLI reads this during startup. Prompts can exceed the OS limit for
		// one argv element; a mode-0600 file also keeps them out of process lists.
		f, err := os.CreateTemp("", "outpost-agent-prompt-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(s.Instructions)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		argv = append(argv, "--append-system-prompt-file", f.Name())
	}
	if fork {
		nativeID = "" // not the source's: the fork's own id arrives with its first turn
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = s.Cwd, env
	procgroup.Own(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	rt := &runtime{a: a, cmd: cmd, stdin: stdin, sessionID: s.ID, nativeID: nativeID, env: env, tr: NewTranslator(),
		out: feed.New(), waiters: map[string]chan *ControlResponse{}, done: make(chan struct{})}
	rt.tr.OnUnknown = a.OnUnknown
	rt.tr.Icons.Fetch = mcpicon.Fetch
	cmd.Stderr = &rt.stderr
	started := func(int) {}
	if a.Spawn != nil {
		var extra []string
		extra, started, rt.gone = a.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := procgroup.Start(cmd); err != nil {
		rt.out.Stop()
		if rt.gone != nil {
			rt.gone()
		}
		return nil, fmt.Errorf("could not start Claude Code: %w", err)
	}
	started(cmd.Process.Pid)
	if nativeID != "" {
		rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, NativeSessionID: &nativeID})
	}
	go rt.read(stdout)
	go rt.followOutput()
	// Until this is answered the CLI is not ready; if it dies first, say why.
	init, err := rt.control(map[string]any{"subtype": "initialize", "hooks": nil}, initializeWait)
	if err != nil {
		// What it printed while starting is read before it is stopped: it is all there is to
		// say why it hung (signing in again, starting MCP servers, updating itself).
		printed := rt.stderr.String()
		rt.out.Stop() // nobody will read this runtime's events
		_ = rt.Close()
		if errors.Is(err, errNoAnswer) {
			return nil, &session.StartTimeout{Harness: "Claude Code", Wait: initializeWait, Output: session.StartOutput(printed)}
		}
		return nil, fmt.Errorf("Claude Code did not start: %w", err)
	}
	rt.initCommands(init.Body)
	rt.initCapabilities(init.Body)
	go rt.readViews()
	if a.OnRateLimit != nil {
		var info initBody
		_ = json.Unmarshal(init.Body, &info)
		key, _ := info.Account.identity(env)
		rt.mu.Lock()
		rt.tr.OnRateLimit = func(raw json.RawMessage) { a.OnRateLimit(key, raw) }
		rt.mu.Unlock()
	}
	return rt, nil
}

// tailBuffer keeps the end of the CLI's stderr, to explain an exit.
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
	sessionID string // Outpost session, independent of the native conversation ID.
	a         *Adapter
	cmd       *exec.Cmd
	nativeID  string // guarded by mu: a fork learns its own from the CLI
	env       []string
	gone      func() // told when the process has exited
	title     string // the conversation's name as last passed on
	stderr    tailBuffer
	out       *feed.Feed // the only way events leave, and the only closer of the channel
	done      chan struct{}

	wmu sync.Mutex // one line at a time on stdin
	// outMu is held while a command's output file is read, and guards outputAt: how far into each
	// file (by task id) its output has been passed on.
	outMu      sync.Mutex
	outputAt   map[string]int64
	outputDone map[string]bool // ended, and read to the end
	stdin      io.WriteCloser

	mu      sync.Mutex // the translator and the waiters
	tr      *Translator
	waiters map[string]chan *ControlResponse
	nextReq int
	closed  bool
	exited  bool // the reader has seen the process end; no answer will come to a new request
	// capabilities are what the CLI said it can do when it started (initialize), and
	// viewsReading says the tool servers are being read (readViews), so nobody starts another.
	capabilities map[string]bool
	viewsReading bool
}

func (rt *runtime) Done() <-chan struct{} { return rt.done }

func (rt *runtime) Events() <-chan session.AdapterEvent { return rt.out.Events() }

// retitle passes on the name Claude Code has given the conversation, when it has changed. It
// runs on the reading goroutine, so the name goes out in order with the turn it belongs to.
func (rt *runtime) retitle() {
	id := rt.native()
	if id == "" {
		return
	}
	title := rt.a.transcriptTitle(rt.env, id)
	rt.mu.Lock()
	changed := title != "" && title != rt.title
	if changed {
		rt.title = title
	}
	rt.mu.Unlock()
	if changed {
		rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, Title: &title})
	}
}

func (rt *runtime) native() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.nativeID
}

func (rt *runtime) write(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	rt.wmu.Lock()
	defer rt.wmu.Unlock()
	if rt.a.OnWire != nil {
		rt.a.OnWire(rt.sessionID, "out", line)
	}
	_, err = rt.stdin.Write(append(line, '\n'))
	return err
}

func (rt *runtime) read(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && rt.a.OnWire != nil {
			rt.a.OnWire(rt.sessionID, "in", bytes.TrimSuffix(line, []byte{'\n'}))
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			rt.mu.Lock()
			res := rt.tr.Line(line)
			for _, e := range res.Events {
				if e.Kind == session.EventMeta && e.NativeSessionID != nil {
					rt.nativeID = *e.NativeSessionID // the CLI's own word for it (a fork's first)
				}
			}
			wantViews := rt.tr.ViewsWanted() && !rt.viewsReading
			var waiter chan *ControlResponse
			if res.Control != nil {
				waiter = rt.waiters[res.Control.RequestID]
				delete(rt.waiters, res.Control.RequestID)
			}
			rt.mu.Unlock()
			if waiter != nil {
				waiter <- res.Control
			}
			if wantViews {
				go rt.readViews() // not from here: the answer is read by this goroutine
			}
			for _, reply := range res.Replies {
				_ = rt.write(reply)
			}
			if res.Interrupt {
				// Written now, before another line is read, so it reaches the CLI while it is still
				// on the turn it is for and not on a prompt queued behind it. Its answer is not
				// waited for (that would stall this reader, which reads it).
				rt.mu.Lock()
				rt.nextReq++
				id := fmt.Sprintf("req_%d_%s", rt.nextReq, newUUID()[:8])
				rt.mu.Unlock()
				_ = rt.write(ControlRequest(id, map[string]any{"subtype": "interrupt"}))
			}
			// The CLI names the conversation around the edges of a turn. The name is passed on
			// before the turn's end, so a client never sees a finished turn with a stale title.
			for _, e := range res.Events {
				if e.Kind == session.EventTurnEnded || e.Kind == session.EventTurnStarted {
					rt.retitle()
					break
				}
			}
			for _, e := range res.Events {
				if e.Kind == session.EventTaskEnded {
					// The last of what it printed goes before the word that it ended.
					rt.mu.Lock()
					file, command := rt.tr.EndedFile(e.TaskEnd.ID)
					rt.mu.Unlock()
					if command {
						rt.sendOutput(e.TaskEnd.ID, file, true)
					}
				}
				rt.out.Send(e)
			}
			// Claude Code does not say how full its context is as it goes, so it is asked once
			// each turn is over. Not from here: the answer is read by this goroutine.
			for _, e := range res.Events {
				if e.Kind == session.EventTurnEnded {
					go rt.measure()
					break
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
	// Tasks still running in the background went with the process.
	last := rt.tr.Gone()
	rt.mu.Unlock()
	exit := session.AdapterEvent{Kind: session.EventExit, Status: session.TurnInterrupted}
	if inTurn && !closed && waitErr != nil {
		// The process died here, on this machine, in the middle of a turn: a transport
		// failure, not something the model's provider said.
		exit.Status = session.TurnFailed
		exit.Failure = &session.Failure{Class: "transport", Message: cmp.Or(rt.stderr.String(), "Claude Code stopped unexpectedly.")}
	}
	// Never waits: the feed queues, and delivers the exit after everything before it.
	rt.out.Finish(append(last, exit)...)
	close(rt.done)
}

// control sends a control request and waits for the CLI's answer.
func (rt *runtime) control(request map[string]any, timeout time.Duration) (*ControlResponse, error) {
	rt.mu.Lock()
	if rt.exited {
		rt.mu.Unlock()
		return nil, errors.New(cmp.Or(rt.stderr.String(), "the process exited"))
	}
	rt.nextReq++
	id := fmt.Sprintf("req_%d_%s", rt.nextReq, newUUID()[:8])
	ch := make(chan *ControlResponse, 1)
	rt.waiters[id] = ch
	rt.mu.Unlock()
	if err := rt.write(ControlRequest(id, request)); err != nil {
		return nil, err
	}
	select {
	case res, ok := <-ch:
		if !ok || res == nil {
			return nil, errors.New(cmp.Or(rt.stderr.String(), "the process exited"))
		}
		if !res.OK {
			return res, errors.New(cmp.Or(res.Error, "the request was refused"))
		}
		return res, nil
	case <-time.After(timeout):
		rt.mu.Lock()
		delete(rt.waiters, id)
		rt.mu.Unlock()
		return nil, errNoAnswer
	}
}

// errNoAnswer is control's error when the CLI said nothing in time, as opposed to exiting or
// refusing.
var errNoAnswer = errors.New("no answer from Claude Code")

// initializeWait is how long a new process has to answer initialize. A first start after an
// update, or one that signs in again or starts slow MCP servers, can take most of it.
var initializeWait = 60 * time.Second

func (rt *runtime) prompt(in session.TurnInput, priority string) error {
	images, err := readImages(in.Images)
	if err != nil {
		return err
	}
	id := in.MessageID
	if !uuidRE.MatchString(id) {
		id = newUUID()
	}
	rt.mu.Lock()
	if priority == "" {
		if words := strings.Fields(in.Text); len(words) > 0 && strings.HasPrefix(words[0], "/") && len(in.Images) == 0 {
			rt.tr.commandPrompt = id
		}
		rt.tr.Prompted(id) // a prompt of its own: the CLI will answer it with a result
	} else if rt.tr.Current() == "" {
		// Nothing to steer into: the CLI would make the message a turn of its own, which the
		// service would not know was coming. The service queues it instead.
		rt.mu.Unlock()
		return &session.TurnEndedError{Reason: "no turn is running"}
	} else if rt.tr.Ended() != in.TurnsEnded {
		// The turn the service meant has ended here, and it has not heard yet: the message
		// would land in a turn it does not know of.
		rt.mu.Unlock()
		return &session.TurnEndedError{Reason: "the turn it was meant for has ended"}
	} else {
		rt.tr.Steered(id, in.MessageID) // the turn's result says if it was never taken in
	}
	native := rt.nativeID
	rt.mu.Unlock()
	return rt.write(UserLine(native, id, in.Text, images, priority))
}

func (rt *runtime) StartTurn(in session.TurnInput) error { return rt.prompt(in, "") }

// Steer adds a message to the turn in progress. A turn the CLI has just finished, whose result
// is not read yet, still counts as in progress; the CLI then answers the message in a turn of
// its own, which the turn's end reports (AdapterEvent.Steered) so the service makes a turn for it.
func (rt *runtime) Steer(in session.TurnInput) error { return rt.prompt(in, "next") }

// Interrupt asks the CLI to stop. It usually ends the turn with a result; when it says nothing
// more, the turn is ended here so the session is never left running. That fallback is for the
// turn that was stopped and no other: if it has ended by then and another is running, the timer
// does nothing, and if the stopped turn's result comes late it does not end the next one.
func (rt *runtime) Interrupt() error {
	rt.mu.Lock()
	turn := rt.tr.Current()
	if turn != "" {
		rt.tr.Interrupting()
	}
	rt.mu.Unlock()
	if turn == "" {
		return nil // nothing is running
	}
	go func() { _, _ = rt.control(map[string]any{"subtype": "interrupt"}, 30*time.Second) }()
	grace := rt.a.InterruptGrace
	if grace <= 0 {
		grace = 5 * time.Second
	}
	time.AfterFunc(grace, func() {
		rt.mu.Lock()
		end, ok := rt.tr.Abandon(turn)
		rt.mu.Unlock()
		if ok {
			rt.out.Send(end)
			rt.measure() // already off the reading goroutine
		}
	})
	return nil
}

func (rt *runtime) Answer(requestID string, a session.Answer) error {
	rt.mu.Lock()
	reply, ok := rt.tr.Answer(requestID, a)
	rt.mu.Unlock()
	if !ok {
		return errors.New("that request is no longer open")
	}
	return rt.write(reply)
}

func (rt *runtime) Configure(c session.Config) error {
	if _, err := rt.control(map[string]any{"subtype": "set_permission_mode", "mode": CLIMode(c.Mode, c.Plan)}, 30*time.Second); err != nil {
		return fmt.Errorf("changing the permission mode: %w", err)
	}
	if c.Model != nil && *c.Model != "" {
		if _, err := rt.control(map[string]any{"subtype": "set_model", "model": *c.Model}, 30*time.Second); err != nil {
			return fmt.Errorf("changing the model: %w", err)
		}
	}
	return nil
}

func (rt *runtime) StopTask(taskID string) error {
	_, err := rt.control(map[string]any{"subtype": "stop_task", "task_id": taskID}, 30*time.Second)
	return err
}

// Close ends the process: politely, then not.
func (rt *runtime) Close() error {
	rt.mu.Lock()
	rt.closed = true
	rt.mu.Unlock()
	_ = rt.stdin.Close()
	if rt.cmd.Process != nil {
		_ = procgroup.Stop(rt.cmd.Process.Pid)
		go func() {
			select {
			case <-rt.done:
			case <-time.After(5 * time.Second):
				_ = procgroup.Kill(rt.cmd.Process.Pid)
			}
		}()
	}
	return nil
}

// followOutput keeps each background command's latest line of output current, from the file
// the CLI writes it to, while the process runs.
func (rt *runtime) followOutput() {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-rt.done:
			return
		case <-tick.C:
		}
		rt.mu.Lock()
		files := rt.tr.OutputFiles()
		rt.mu.Unlock()
		if len(files) == 0 {
			continue
		}
		lines := map[string]string{}
		for id, path := range files {
			lines[id] = lastLine(path)
			rt.sendOutput(id, path, false)
		}
		rt.mu.Lock()
		changed := false
		for id, line := range lines {
			if rt.tr.SetOutput(id, line) {
				changed = true
			}
		}
		if changed && !rt.exited { // nothing goes out after the exit
			rt.out.Send(rt.tr.TasksEvent())
		}
		rt.mu.Unlock()
	}
}

// sendOutput passes on what a command has printed to its file since the last time, at most
// TaskOutputKeep of it. Reading and sending are one step under outMu, so two reads (a tick and
// the read after the command ended) never send out of order, and nothing a tick read is still
// to be sent when the end goes out. final is that last read, after which the file is not read
// again. A read that fails is tried again next tick; a last read that fails, or a command with
// no file to read, says its output is not all there rather than leaving it looking complete.
func (rt *runtime) sendOutput(id, path string, final bool) {
	rt.outMu.Lock()
	defer rt.outMu.Unlock()
	if rt.outputAt == nil {
		rt.outputAt, rt.outputDone = map[string]int64{}, map[string]bool{}
	}
	if rt.outputDone[id] {
		return
	}
	var out *session.TaskOutput
	if path != "" {
		if text, next, skipped, err := readFrom(path, rt.outputAt[id], session.TaskOutputKeep); err == nil {
			rt.outputAt[id] = next
			if text != "" || skipped {
				out = &session.TaskOutput{ID: id, Text: text, Skipped: skipped}
			}
		} else if final {
			out = &session.TaskOutput{ID: id, Skipped: true}
		}
	} else if final {
		out = &session.TaskOutput{ID: id, Skipped: true}
	}
	if final {
		delete(rt.outputAt, id)
		rt.outputDone[id] = true
	}
	if out == nil {
		return
	}
	rt.mu.Lock()
	exited := rt.exited
	rt.mu.Unlock()
	if !exited { // nothing goes out after the exit
		rt.out.Send(session.AdapterEvent{Kind: session.EventTaskOutput, TaskOutput: out})
	}
}

// readFrom reads a file from offset to its end, keeping at most limit bytes of the end, and
// says where it ended and whether anything was left out (or the file started again).
func readFrom(path string, offset, limit int64) (string, int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", offset, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", offset, false, err
	}
	size, skipped := st.Size(), false
	if size < offset {
		offset, skipped = 0, true // replaced or cut short: what was passed on no longer leads here
	}
	if size-offset > limit {
		offset, skipped = size-limit, true
	}
	if size == offset {
		return "", offset, skipped, nil
	}
	buf := make([]byte, size-offset)
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", offset, false, err
	}
	return string(buf[:n]), offset + int64(n), skipped, nil
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07`)

// lastLine is the last line of text in a file, as a terminal would leave it showing: colours
// dropped, and a line redrawn with carriage returns shown as it ended.
func lastLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const span = 8 << 10
	buf := make([]byte, span)
	if st, err := f.Stat(); err == nil && st.Size() > span {
		_, _ = f.Seek(st.Size()-span, io.SeekStart)
	}
	n, _ := io.ReadFull(f, buf)
	lines := strings.Split(string(buf[:n]), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if j := strings.LastIndex(strings.TrimRight(l, "\r"), "\r"); j >= 0 {
			l = l[j+1:]
		}
		l = strings.TrimSpace(ansiRE.ReplaceAllString(l, ""))
		l = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, l)
		if l != "" {
			if r := []rune(l); len(r) > 200 {
				l = string(r[:200])
			}
			return l
		}
	}
	return ""
}
