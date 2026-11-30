package claudecode

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"context"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Adapter runs Claude Code for the session service.
type Adapter struct {
	// Binary is the CLI (default "claude", found on the environment's PATH).
	Binary string
	// Env is the environment sessions run in (the user's login environment).
	Env func() []string
	// ClaudeHome is where the CLI keeps transcripts (default ~/.claude).
	ClaudeHome string
	Logf       func(format string, args ...any)
	// Spawn, when set, is asked before each session process starts: it returns extra environment
	// for the child, a function to tell once the pid is known, and one to call when it is gone.
	// It is how a sign-in link the CLI opens is tied to its session.
	Spawn     func(sessionID string) (env []string, started func(pid int), done func())
	OnUnknown func(where string, raw json.RawMessage)
	// OnRateLimit is given each rate_limit_event line a session's CLI writes (Catalog.RateLimitEvent).
	OnRateLimit func(raw json.RawMessage)
	// InterruptGrace is how long to wait for the CLI to end a turn after an interrupt before
	// ending it ourselves (default 5 s).
	InterruptGrace time.Duration
}

func (a *Adapter) Harness() string { return session.HarnessClaude }

// Capabilities: a message during a turn waits for it to end. The CLI has a queue-jump form
// (priority "next") that Claude Desktop uses, but it is unverified here, so Steer stays off.
//
// Fork: `--resume <id> --fork-session` copies a conversation into a new one. It takes the whole
// conversation; the CLI's `--help` offers no way to stop at an earlier point.
func (a *Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{EffortAtStart: true, Fork: session.ForkLatest} // --effort is a launch flag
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
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		keep := name != "CLAUDE_CODE_ENTRYPOINT"
		for _, s := range stripped {
			keep = keep && name != s
		}
		if keep {
			out = append(out, kv)
		}
	}
	return append(out, "CLAUDE_CODE_ENTRYPOINT=sdk-py")
}

func lookup(env []string, name string) string {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

// hasTranscript reports whether the CLI has written this session down. It writes the
// transcript on the first prompt, and --resume fails without one.
func (a *Adapter) hasTranscript(env []string, id string) bool {
	home := a.ClaudeHome
	if home == "" {
		home = pick(lookup(env, "CLAUDE_CONFIG_DIR"), filepath.Join(lookup(env, "HOME"), ".claude"))
	}
	matches, _ := filepath.Glob(filepath.Join(home, "projects", "*", id+".jsonl"))
	return len(matches) > 0
}

// transcriptTitle is the name Claude Code has given a conversation. It generates one for every
// session and writes it in the transcript (an "ai-title" line), not on the stream, so it is
// read from there. "" when there is none yet.
func (a *Adapter) transcriptTitle(env []string, id string) string {
	home := a.ClaudeHome
	if home == "" {
		home = pick(lookup(env, "CLAUDE_CONFIG_DIR"), filepath.Join(lookup(env, "HOME"), ".claude"))
	}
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
		if t := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(pick(l.Custom, l.AI)), "⑂")); t != "" && (l.Type == "ai-title" || l.Type == "custom-title") {
			title = t
		}
	}
	return title
}

// Argv is the command line for a session (docs/contract.md, section 6a). With fork, nativeID is
// the conversation to branch from: the CLI resumes it under a new id of its own choosing.
func Argv(binary string, s session.Session, nativeID string, resume, fork bool) []string {
	argv := []string{binary, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--replay-user-messages",
		"--permission-prompt-tool", "stdio", "--permission-mode", CLIMode(s.Mode, s.Plan), "--allow-dangerously-skip-permissions",
		"--setting-sources", "project", "--append-system-prompt", session.ClientNotes}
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
	} else if f := s.ForkedFrom; f != nil && f.NativeID != "" {
		// A fork not yet made. The CLI names the new conversation itself, on its first turn.
		if !a.hasTranscript(env, f.NativeID) {
			return nil, errors.New("the conversation this was forked from is no longer on this machine")
		}
		nativeID, fork = f.NativeID, true
	}
	binary := pick(a.Binary, "claude")
	if !strings.Contains(binary, "/") {
		// Found on the session environment's PATH, not the agent's own.
		for _, dir := range filepath.SplitList(lookup(env, "PATH")) {
			if st, err := os.Stat(filepath.Join(dir, binary)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
				binary = filepath.Join(dir, binary)
				break
			}
		}
	}
	argv := Argv(binary, s, nativeID, resume, fork)
	if fork {
		nativeID = "" // not the source's: the fork's own id arrives with its first turn
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = s.Cwd, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	rt := &runtime{a: a, cmd: cmd, stdin: stdin, nativeID: nativeID, env: env, tr: NewTranslator(),
		events: make(chan session.AdapterEvent, 256), waiters: map[string]chan *ControlResponse{}, held: map[string]session.AdapterEvent{}, done: make(chan struct{})}
	rt.tr.OnUnknown = a.OnUnknown
	rt.tr.OnRateLimit = a.OnRateLimit
	cmd.Stderr = &rt.stderr
	started := func(int) {}
	if a.Spawn != nil {
		var extra []string
		extra, started, rt.gone = a.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := cmd.Start(); err != nil {
		if rt.gone != nil {
			rt.gone()
		}
		return nil, fmt.Errorf("could not start Claude Code: %w", err)
	}
	started(cmd.Process.Pid)
	if nativeID != "" {
		rt.send(session.AdapterEvent{Kind: session.EventMeta, NativeSessionID: &nativeID})
	}
	go rt.read(stdout)
	go rt.flusher()
	// Until this is answered the CLI is not ready; if it dies first, say why.
	if _, err := rt.control(map[string]any{"subtype": "initialize", "hooks": nil}, 60*time.Second); err != nil {
		_ = rt.Close()
		return nil, fmt.Errorf("Claude Code did not start: %w", err)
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
	a        *Adapter
	cmd      *exec.Cmd
	nativeID string // guarded by mu: a fork learns its own from the CLI
	env      []string
	gone     func() // told when the process has exited
	title    string // the conversation's name as last passed on
	stderr   tailBuffer
	events   chan session.AdapterEvent
	done     chan struct{}

	wmu   sync.Mutex // one line at a time on stdin
	stdin io.WriteCloser

	mu      sync.Mutex // the translator, the waiters and the held stream updates
	tr      *Translator
	waiters map[string]chan *ControlResponse
	nextReq int
	held    map[string]session.AdapterEvent // the latest streaming update per item, not yet sent
	order   []string
	closed  bool
}

func (rt *runtime) Events() <-chan session.AdapterEvent { return rt.events }

// retitle passes on the name Claude Code has given the conversation, when it has changed. It
// runs on the reading goroutine, the only one that may still send when the process is ending.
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
		rt.send(session.AdapterEvent{Kind: session.EventMeta, Title: &title})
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
	_, err = rt.stdin.Write(append(line, '\n'))
	return err
}

// send delivers an event. Streaming text arrives as a flood of small updates to one item, so
// those are held and only the latest is sent, every 50 ms.
func (rt *runtime) send(e session.AdapterEvent) {
	rt.mu.Lock()
	if e.Kind == session.EventItem && e.Item.Status == session.ItemRunning && bytes.Contains(e.Item.Body, []byte(`"streaming":true`)) {
		if _, ok := rt.held[e.Item.Key]; !ok {
			rt.order = append(rt.order, e.Item.Key)
		}
		rt.held[e.Item.Key] = e
		rt.mu.Unlock()
		return
	}
	if e.Kind == session.EventItem {
		delete(rt.held, e.Item.Key) // this update replaces whatever was held for the item
	}
	out := append(rt.takeHeld(), e)
	rt.mu.Unlock()
	for _, ev := range out {
		rt.events <- ev
	}
}

// takeHeld returns the held updates in the order their items first appeared. Caller holds mu.
func (rt *runtime) takeHeld() []session.AdapterEvent {
	var out []session.AdapterEvent
	for _, key := range rt.order {
		if e, ok := rt.held[key]; ok {
			out = append(out, e)
			delete(rt.held, key)
		}
	}
	rt.order = rt.order[:0]
	return out
}

func (rt *runtime) flusher() {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-rt.done:
			return
		case <-tick.C:
			rt.mu.Lock()
			out := rt.takeHeld()
			rt.mu.Unlock()
			for _, e := range out {
				rt.events <- e
			}
		}
	}
}

func (rt *runtime) read(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			rt.mu.Lock()
			res := rt.tr.Line(line)
			for _, e := range res.Events {
				if e.Kind == session.EventMeta && e.NativeSessionID != nil {
					rt.nativeID = *e.NativeSessionID // the CLI's own word for it (a fork's first)
				}
			}
			var waiter chan *ControlResponse
			if res.Control != nil {
				waiter = rt.waiters[res.Control.RequestID]
				delete(rt.waiters, res.Control.RequestID)
			}
			rt.mu.Unlock()
			if waiter != nil {
				waiter <- res.Control
			}
			for _, reply := range res.Replies {
				_ = rt.write(reply)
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
				rt.send(e)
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
	out := rt.takeHeld()
	inTurn, closed := rt.tr.InTurn(), rt.closed
	for id, w := range rt.waiters {
		close(w)
		delete(rt.waiters, id)
	}
	rt.mu.Unlock()
	exit := session.AdapterEvent{Kind: session.EventExit, Status: session.TurnInterrupted}
	if inTurn && !closed && waitErr != nil {
		exit.Status = session.TurnFailed
		exit.Failure = &session.Failure{Class: "provider", Message: pick(rt.stderr.String(), "Claude Code stopped unexpectedly.")}
	}
	for _, e := range append(out, exit) {
		rt.events <- e
	}
	close(rt.done)
	close(rt.events)
}

// control sends a control request and waits for the CLI's answer.
func (rt *runtime) control(request map[string]any, timeout time.Duration) (*ControlResponse, error) {
	rt.mu.Lock()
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
			return nil, errors.New(pick(rt.stderr.String(), "the process exited"))
		}
		if !res.OK {
			return res, errors.New(pick(res.Error, "the request was refused"))
		}
		return res, nil
	case <-time.After(timeout):
		rt.mu.Lock()
		delete(rt.waiters, id)
		rt.mu.Unlock()
		return nil, errors.New("no answer from Claude Code")
	}
}

func (rt *runtime) prompt(in session.TurnInput, priority string) error {
	var images []map[string]any
	for _, path := range in.Images {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading an attached image: %w", err)
		}
		images = append(images,
			map[string]any{"type": "text", "text": "Attached image saved at: " + path},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": http.DetectContentType(data), "data": base64.StdEncoding.EncodeToString(data)}})
	}
	id := in.MessageID
	if !uuidRE.MatchString(id) {
		id = newUUID()
	}
	return rt.write(UserLine(rt.native(), id, in.Text, images, priority))
}

func (rt *runtime) StartTurn(in session.TurnInput) error { return rt.prompt(in, "") }
func (rt *runtime) Steer(in session.TurnInput) error     { return rt.prompt(in, "next") }

// Interrupt asks the CLI to stop. It usually ends the turn with a result; when it says nothing
// more, the turn is ended here so the session is never left running.
func (rt *runtime) Interrupt() error {
	rt.mu.Lock()
	rt.tr.Interrupting()
	rt.mu.Unlock()
	go func() { _, _ = rt.control(map[string]any{"subtype": "interrupt"}, 30*time.Second) }()
	grace := rt.a.InterruptGrace
	if grace <= 0 {
		grace = 5 * time.Second
	}
	time.AfterFunc(grace, func() {
		rt.mu.Lock()
		still := rt.tr.InTurn()
		var end session.AdapterEvent
		if still {
			end = rt.tr.EndTurn(session.TurnInterrupted)
		}
		rt.mu.Unlock()
		select {
		case <-rt.done:
		default:
			if still {
				rt.send(end)
			}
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
		_ = syscall.Kill(-rt.cmd.Process.Pid, syscall.SIGTERM)
		go func() {
			select {
			case <-rt.done:
			case <-time.After(5 * time.Second):
				_ = syscall.Kill(-rt.cmd.Process.Pid, syscall.SIGKILL)
			}
		}()
	}
	return nil
}
