package acp

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/feed"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *RPCError       `json:"error"`
}

// Runtime is one open session on one agent process.
type Runtime struct {
	cfg     Config
	flavour Flavour
	onWire  func(direction string, line []byte)

	cmd                     *exec.Cmd
	input                   io.WriteCloser
	done                    chan struct{}
	out                     *feed.Feed
	killOnce                sync.Once
	writeMu                 sync.Mutex
	seq                     atomic.Int64
	control                 sync.Mutex // dispatch, cancel and configuration changes
	mu                      sync.Mutex // reader and caller share correlation and turn state
	sid                     string
	calls                   map[int64]chan frame
	prompts                 map[int64]bool
	driven                  bool // a turn the flavour opened or holds open, with no prompt of its own
	gone                    bool // the agent has exited
	result                  json.RawMessage
	rpcError                *RPCError
	requests                map[string]pending
	ended                   int
	turnStatus              string
	interrupted             bool // the person stopped this turn
	failure                 *session.Failure
	textKind, textKey, text string
	planKey                 string // this turn's plan item, once the agent has sent a plan
	tools                   map[string]*Tool
	toolOrder               []string // this turn's tool calls, in the order they were first seen
	usage                   *session.Usage
	config                  session.Config
	current                 map[string]string
	defaults                map[string]string
	configuredServers       []session.MCPServer
	commands                []session.ComposerCommand
	pendingCommands         map[string][]session.ComposerCommand
}

// Open starts the flavour's process for s and opens its native session.
func Open(ctx context.Context, cfg Config, f Flavour, s session.Session) (*Runtime, error) {
	// A session owns its process beyond the command which opened it.
	cmd, err := f.Command(context.Background(), s)
	if err != nil {
		return nil, err
	}
	cmd.Dir = s.Cwd
	procgroup.Own(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	started := func(int) {}
	gone := func() {}
	if cfg.Spawn != nil {
		var extra []string
		extra, started, gone = cfg.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := procgroup.Start(cmd); err != nil {
		input.Close()
		output.Close()
		gone()
		return nil, err
	}
	started(cmd.Process.Pid)
	rt := &Runtime{
		cfg: cfg, flavour: f,
		cmd: cmd, input: input, done: make(chan struct{}), out: feed.New(),
		calls: make(map[int64]chan frame), prompts: make(map[int64]bool), requests: make(map[string]pending),
		config: session.Config{Mode: s.Mode, Plan: s.Plan, Model: s.Model, Effort: s.Effort},
	}
	if cfg.OnWire != nil {
		rt.onWire = func(direction string, line []byte) { cfg.OnWire(s.ID, direction, line) }
	}
	release := rt.out.Hold()
	defer release()
	go rt.read(output, gone)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := rt.open(ctx, s); err != nil {
		rt.out.Stop()
		rt.Close()
		<-rt.done
		return nil, fmt.Errorf("opening %s: %w", cfg.Name, err)
	}
	return rt, nil
}

func (rt *Runtime) open(ctx context.Context, s session.Session) error {
	result, err := rt.flavour.Open(ctx, rt, s)
	if err != nil {
		return err
	}
	rt.configuredServers = result.Servers
	rt.mu.Lock()
	rt.sid = result.ID
	rt.commands = rt.pendingCommands[result.ID]
	rt.pendingCommands = nil
	rt.current = values(result.Options)
	rt.defaults = values(result.Options)
	model := rt.current["model"]
	rt.mu.Unlock()
	meta := session.AdapterEvent{Kind: session.EventMeta, NativeSessionID: &result.ID}
	if model != "" && (s.Model == nil || *s.Model == "") {
		meta.Model = &model
	}
	rt.out.Send(meta)
	return nil
}

// Initialize sends the initialize request every flavour starts with, as an ACP v1 client that
// can show form elicitations, and decodes the agent's answer into result.
func (rt *Runtime) Initialize(ctx context.Context, result any) error {
	return rt.Call(ctx, "initialize", Object{"protocolVersion": 1, "clientInfo": Object{"name": "outpost", "version": "1"}, "clientCapabilities": Object{"elicitation": Object{"form": Object{}}}}, result)
}

// MCPServers is Outpost's own MCP servers for s, as session/new takes them and as Inspect
// reports them, under the names every harness knows them by.
func MCPServers(s session.Session) ([]Object, []session.MCPServer) {
	return MCPServersNamed(s, "outpost-local", "outpost")
}

// MCPServersNamed is MCPServers under other names, for an agent that also loads servers from
// the person's own configuration, where one of the usual names may already be taken.
func MCPServersNamed(s session.Session, local, hosted string) ([]Object, []session.MCPServer) {
	servers := []Object{}
	var configured []session.MCPServer
	addServer := func(name string, spec Object) {
		spec["name"] = name
		servers = append(servers, spec)
		configured = append(configured, session.MCPServer{Name: name, Status: "configured"})
	}
	if len(s.LocalMCP) > 0 {
		addServer(local, Object{"command": s.LocalMCP[0], "args": append([]string{}, s.LocalMCP[1:]...), "env": []any{}})
	}
	if s.MCPURL != "" {
		addServer(hosted, Object{"type": "http", "url": s.MCPURL, "headers": []any{}})
	}
	return servers, configured
}

// ACP accepts these entries at session setup. It does not report live MCP status or tool counts.
func (rt *Runtime) Inspect(context.Context) (*session.Details, error) {
	return &session.Details{MCPServers: slices.Clone(rt.configuredServers)}, nil
}

func values(opts []Selection) map[string]string {
	m := map[string]string{}
	for _, o := range opts {
		m[o.ID] = o.Current
	}
	return m
}

func (rt *Runtime) write(v Object) error {
	v["jsonrpc"] = "2.0"
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	rt.writeMu.Lock()
	defer rt.writeMu.Unlock()
	if f, ok := rt.input.(*os.File); ok {
		_ = f.SetWriteDeadline(time.Now().Add(10 * time.Second))
	}
	if rt.onWire != nil {
		rt.onWire("out", b)
	}
	_, err = rt.input.Write(append(b, '\n'))
	if err != nil {
		rt.kill()
	}
	return err
}

// CallError is the agent's refusal of a Call.
type CallError struct {
	Method string
	RPCError
}

func (e *CallError) Error() string { return fmt.Sprintf("%s: %s (%d)", e.Method, e.Message, e.Code) }

// Call sends a request and waits for its answer, decoded into result unless that is nil.
func (rt *Runtime) Call(ctx context.Context, method string, params Object, result any) error {
	id := rt.seq.Add(1)
	ch := make(chan frame, 1)
	rt.mu.Lock()
	rt.calls[id] = ch
	rt.mu.Unlock()
	defer func() { rt.mu.Lock(); delete(rt.calls, id); rt.mu.Unlock() }()
	if err := rt.write(Object{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-rt.done:
		return errors.New(rt.cfg.CLI + " exited")
	case f := <-ch:
		if f.Error != nil {
			return &CallError{Method: method, RPCError: *f.Error}
		}
		if result != nil {
			return json.Unmarshal(f.Result, result)
		}
		return nil
	}
}
func (rt *Runtime) read(output io.Reader, gone func()) {
	scan := bufio.NewScanner(output)
	scan.Buffer(make([]byte, 64*1024), 32<<20)
	for scan.Scan() {
		if rt.onWire != nil {
			rt.onWire("in", scan.Bytes())
		}
		var f frame
		if json.Unmarshal(scan.Bytes(), &f) != nil {
			// Something else written to stdout: a warning, a progress line. It is not the
			// protocol failing, so the session goes on. It is reported as a JSON string.
			line, _ := json.Marshal(string(scan.Bytes()))
			rt.unknown("stdout line", line)
			continue
		}
		if f.Method != "" {
			rt.receive(f)
			continue
		}
		var id int64
		if json.Unmarshal(f.ID, &id) != nil {
			continue
		}
		rt.mu.Lock()
		if ch := rt.calls[id]; ch != nil {
			ch <- f
			delete(rt.calls, id)
		} else if rt.prompts[id] {
			rt.promptResult(id, f)
		}
		rt.mu.Unlock()
	}
	rt.kill()
	_ = rt.cmd.Wait()
	gone()
	// Exit itself settles the active turn. Publishing an ordinary end first
	// would let the service dispatch queued work to a process that has died.
	exit := session.AdapterEvent{Kind: session.EventExit}
	rt.mu.Lock()
	// Nothing the agent asked can be answered now. The exit closes each request for the person.
	clear(rt.requests)
	rt.gone = true
	if rt.active() {
		clear(rt.prompts)
		rt.driven = false
		rt.finishText()
		exit.Status = session.TurnFailed
		exit.Failure = &session.Failure{Class: "transport", Message: rt.cfg.CLI + " disconnected during the turn"}
	}
	rt.mu.Unlock()
	rt.out.Finish(exit)
	close(rt.done)
}
func (rt *Runtime) kill() {
	rt.killOnce.Do(func() { _ = procgroup.Kill(rt.cmd.Process.Pid); _ = rt.input.Close() })
}
func (rt *Runtime) Close() error                        { rt.kill(); return nil }
func (rt *Runtime) Done() <-chan struct{}               { return rt.done }
func (rt *Runtime) Events() <-chan session.AdapterEvent { return rt.out.Events() }
func (rt *Runtime) StopTask(taskID string) error        { return rt.flavour.StopTask(rt, taskID) }
func (rt *Runtime) Configure(c session.Config) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	rt.config = c
	return nil
}

// SessionID is the native session's id, once Open has made it.
func (rt *Runtime) SessionID() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.sid
}

// Do runs fn with the runtime locked, so that what it reads and what it then does are one step.
func (rt *Runtime) Do(fn func(*State)) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	fn(&State{rt})
}

// Option is the current value of a session config option, or "" when the agent has none by
// that id.
func (rt *Runtime) Option(id string) string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.current[id]
}

// SetOption selects value for a session config option with session/set_config_option, unless
// it is already current. An empty value selects what the session started with.
func (rt *Runtime) SetOption(ctx context.Context, id, value string) error {
	rt.mu.Lock()
	want := cmp.Or(value, rt.defaults[id])
	cur := rt.current[id]
	rt.mu.Unlock()
	if want == cur {
		return nil
	}
	var result Setup
	if err := rt.Call(ctx, "session/set_config_option", Object{"sessionId": rt.sid, "configId": id, "value": want}, &result); err != nil {
		return err
	}
	next := values(result.Options)
	rt.mu.Lock()
	rt.current = next
	got := rt.current[id]
	rt.mu.Unlock()
	if got != want {
		return fmt.Errorf("%s did not select %s %q", rt.cfg.Name, id, want)
	}
	return nil
}
