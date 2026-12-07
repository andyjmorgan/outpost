package antigravity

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

type object = map[string]any

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string
		Code    int
	} `json:"error"`
}
type selection struct {
	ID      string
	Current string `json:"currentValue"`
}
type setup struct {
	ID      string      `json:"sessionId"`
	Options []selection `json:"configOptions"`
}

type runtime struct {
	onWire func(direction string, line []byte)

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
	requests                map[string]pending
	ended                   int
	turnStatus              string
	failure                 *session.Failure
	textKind, textKey, text string
	tools                   map[string]*tool
	usage                   *session.Usage
	config                  session.Config
	current                 map[string]string
	defaults                map[string]string
	configuredServers       []session.MCPServer
	commands                []session.ComposerCommand
	pendingCommands         map[string][]session.ComposerCommand
}

func (a *Adapter) Open(ctx context.Context, s session.Session) (session.Runtime, error) {
	// A session owns its process beyond the command which opened it.
	args := []string{"acp"}
	if s.Mode == session.ModeFullAccess && !s.Plan {
		args = append(args, "--dangerously-skip-permissions")
	}
	cmd, err := a.command(context.Background(), args...)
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
	if a.Spawn != nil {
		var extra []string
		extra, started, gone = a.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := procgroup.Start(cmd); err != nil {
		input.Close()
		output.Close()
		gone()
		return nil, err
	}
	started(cmd.Process.Pid)
	rt := &runtime{
		cmd: cmd, input: input, done: make(chan struct{}), out: feed.New(),
		calls: make(map[int64]chan frame), prompts: make(map[int64]bool), requests: make(map[string]pending),
		config: session.Config{Mode: s.Mode, Plan: s.Plan, Model: s.Model, Effort: s.Effort},
	}
	if a.OnWire != nil {
		rt.onWire = func(direction string, line []byte) { a.OnWire(s.ID, direction, line) }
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
		return nil, fmt.Errorf("opening Gemini: %w", err)
	}
	return rt, nil
}

func (rt *runtime) open(ctx context.Context, s session.Session) error {
	var hello struct {
		ProtocolVersion   int
		AgentInfo         struct{ Version string }
		AgentCapabilities struct {
			SessionCapabilities map[string]json.RawMessage
			Meta                struct {
				Antigravity struct{ SystemPrompt struct{ Append bool } }
			} `json:"_meta"`
		}
	}
	if err := rt.call(ctx, "initialize", object{"protocolVersion": 1, "clientInfo": object{"name": "outpost", "version": "1"}, "clientCapabilities": object{"elicitation": object{"form": object{}}}}, &hello); err != nil {
		return err
	}
	if hello.ProtocolVersion != 1 || !SupportsACP(hello.AgentInfo.Version) {
		return errors.New("Gemini requires Antigravity CLI 1.5.1 or later with ACP v1")
	}
	if !hello.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append {
		return errors.New("Antigravity does not support Outpost session instructions")
	}
	if err := rt.call(ctx, "authenticate", object{"methodId": "oauth-personal"}, nil); err != nil {
		return fmt.Errorf("personal Antigravity sign-in: %w", err)
	}
	servers := []object{}
	addServer := func(name string, spec object) {
		spec["name"] = name
		servers = append(servers, spec)
		rt.configuredServers = append(rt.configuredServers, session.MCPServer{Name: name, Status: "configured"})
	}
	if len(s.LocalMCP) > 0 {
		addServer("outpost-local", object{"command": s.LocalMCP[0], "args": append([]string{}, s.LocalMCP[1:]...), "env": []any{}})
	}
	if s.MCPURL != "" {
		addServer("outpost", object{"type": "http", "url": s.MCPURL, "headers": []any{}})
	}
	params := object{"cwd": s.Cwd, "mcpServers": servers, "_meta": object{"antigravity": object{"systemPrompt": object{"append": cmp.Or(s.Instructions, session.ClientNotes)}}}}
	method := "new"
	switch {
	case s.NativeID != nil && *s.NativeID != "":
		method = "resume"
		params["sessionId"] = *s.NativeID
	case s.ForkedFrom != nil:
		if s.ForkedFrom.NativeID == "" || s.ForkedFrom.NativeTurnID != "" {
			return errors.New("Gemini can only fork the latest native session")
		}
		method = "fork"
		params["sessionId"] = s.ForkedFrom.NativeID
	case s.RequireResume:
		return errors.New("Gemini conversation ID is missing")
	}
	if method != "new" && hello.AgentCapabilities.SessionCapabilities[method] == nil {
		return fmt.Errorf("Antigravity does not offer session/%s", method)
	}
	var result setup
	if err := rt.call(ctx, "session/"+method, params, &result); err != nil {
		return err
	}
	if result.ID == "" || method == "resume" && result.ID != *s.NativeID || method == "fork" && result.ID == s.ForkedFrom.NativeID {
		return errors.New("Antigravity returned an invalid session identity")
	}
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

// ACP accepts these entries at session setup. It does not report live MCP status or tool counts.
func (rt *runtime) Inspect(context.Context) (*session.Details, error) {
	return &session.Details{MCPServers: slices.Clone(rt.configuredServers)}, nil
}

func values(opts []selection) map[string]string {
	m := map[string]string{}
	for _, o := range opts {
		m[o.ID] = o.Current
	}
	return m
}

func (rt *runtime) write(v object) error {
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
func (rt *runtime) call(ctx context.Context, method string, params object, result any) error {
	id := rt.seq.Add(1)
	ch := make(chan frame, 1)
	rt.mu.Lock()
	rt.calls[id] = ch
	rt.mu.Unlock()
	defer func() { rt.mu.Lock(); delete(rt.calls, id); rt.mu.Unlock() }()
	if err := rt.write(object{"id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-rt.done:
		return errors.New("Antigravity exited")
	case f := <-ch:
		if f.Error != nil {
			return fmt.Errorf("%s: %s (%d)", method, f.Error.Message, f.Error.Code)
		}
		if result != nil {
			return json.Unmarshal(f.Result, result)
		}
		return nil
	}
}
func (rt *runtime) read(output io.Reader, gone func()) {
	scan := bufio.NewScanner(output)
	scan.Buffer(make([]byte, 64*1024), 32<<20)
	for scan.Scan() {
		if rt.onWire != nil {
			rt.onWire("in", scan.Bytes())
		}
		var f frame
		if json.Unmarshal(scan.Bytes(), &f) != nil {
			break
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
	if len(rt.prompts) > 0 {
		clear(rt.prompts)
		rt.finishText()
		exit.Status = session.TurnFailed
		exit.Failure = &session.Failure{Class: "transport", Message: "Antigravity disconnected during the turn"}
	}
	rt.mu.Unlock()
	rt.out.Finish(exit)
	close(rt.done)
}
func (rt *runtime) kill() {
	rt.killOnce.Do(func() { _ = procgroup.Kill(rt.cmd.Process.Pid); _ = rt.input.Close() })
}
func (rt *runtime) Close() error                        { rt.kill(); return nil }
func (rt *runtime) Done() <-chan struct{}               { return rt.done }
func (rt *runtime) Events() <-chan session.AdapterEvent { return rt.out.Events() }
func (rt *runtime) StopTask(string) error {
	return errors.New("Gemini cannot stop an individual background task")
}
func (rt *runtime) Configure(c session.Config) error {
	rt.control.Lock()
	defer rt.control.Unlock()
	rt.config = c
	return nil
}

// acpMode maps Outpost's permission mode and Plan flag to the ACP "mode" config value.
func acpMode(mode string, plan bool) string {
	if plan {
		return "plan"
	}
	switch mode {
	case session.ModeAcceptEdits:
		return "accept-edits"
	case session.ModeAuto:
		return "auto"
	default:
		return "default"
	}
}

// Apply choices before dispatch, once the preceding turn is finished. A failed
// mode, model or effort change must never send a prompt with the wrong configuration.
func (rt *runtime) selectOptions() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fullAccess := rt.config.Mode == session.ModeFullAccess && !rt.config.Plan
	wantMode := acpMode(rt.config.Mode, rt.config.Plan)
	rt.mu.Lock()
	curMode := rt.current["mode"]
	rt.mu.Unlock()
	var modeOpt *string
	if !fullAccess || (curMode != "" && curMode != wantMode) {
		modeOpt = &wantMode
	}
	for _, option := range []struct {
		id    string
		value *string
	}{{"mode", modeOpt}, {"model", rt.config.Model}, {"thought_level", rt.config.Effort}} {
		if option.value == nil {
			continue
		}
		rt.mu.Lock()
		want := cmp.Or(*option.value, rt.defaults[option.id])
		cur := rt.current[option.id]
		rt.mu.Unlock()
		if want == cur {
			continue
		}
		var result setup
		if err := rt.call(ctx, "session/set_config_option", object{"sessionId": rt.sid, "configId": option.id, "value": want}, &result); err != nil {
			return err
		}
		next := values(result.Options)
		rt.mu.Lock()
		rt.current = next
		got := rt.current[option.id]
		rt.mu.Unlock()
		if got != want {
			return fmt.Errorf("Gemini did not select %s %q", option.id, want)
		}
	}
	return nil
}
