// Package pi drives the Pi coding agent (earendil-works/pi) through its RPC mode: JSON
// records, one a line, on the stdin and stdout of `pi --mode rpc`.
package pi

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"golang.org/x/mod/semver"
)

type Adapter struct {
	Env       func() []string
	OnWire    func(sessionID, direction string, line []byte)
	OnUnknown func(where string, raw json.RawMessage)
	Spawn     func(sessionID string) (env []string, started func(int), done func())
}

// SupportsRPC reports whether this adapter can drive the CLI at version: the 1.x series from
// 1.9.1, the release its protocol fixtures were recorded from.
func SupportsRPC(version string) bool {
	v := "v" + version
	return semver.IsValid(v) && semver.Major(v) == "v1" && semver.Compare(v, "v1.9.1") >= 0
}

func (*Adapter) Harness() string { return session.HarnessPi }

// Capabilities: Pi has no permission system of its own, so the mode is the host's policy,
// applied to each tool call as it is asked about, and needs no restart. The plan sentence is
// in the system prompt, so plan does.
func (*Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, Fork: session.ForkLatest, PlanAtStart: true}
}

//go:embed bridge.ts
var bridge []byte

// planNote is what the system prompt says in plan mode; the host's policy enforces it.
const planNote = "\nWork in plan mode. Present your proposed plan to the operator."

func (a *Adapter) command(ctx context.Context, extra []string, args ...string) (*exec.Cmd, error) {
	cli := acp.CLI{Binary: "pi", Missing: "Pi is not installed on this machine", Env: a.Env, ExtraEnv: extra}
	cmd, err := cli.Command(ctx, args...)
	if err != nil {
		return nil, err
	}
	// The host's own setting, never one inherited from the person's environment.
	empty := ""
	cmd.Env = hostenv.Merge(cmd.Env, map[string]*string{"OUTPOST_PI_MCP": &empty})
	return cmd, nil
}

// mcpServers is Outpost's own MCP servers for s as the bridge registers them, and as Inspect
// reports them. Their tools are declared to the model directly.
func mcpServers(s session.Session) (map[string]acp.Object, []session.MCPServer) {
	specs, configured := acp.MCPServers(s)
	servers := map[string]acp.Object{}
	for _, spec := range specs {
		name, _ := spec["name"].(string)
		entry := acp.Object{"exposure": "direct"}
		if url, ok := spec["url"].(string); ok {
			entry["url"] = url
		} else {
			entry["command"], entry["args"] = spec["command"], spec["args"]
		}
		servers[name] = entry
	}
	return servers, configured
}

// compatible refuses a CLI this adapter cannot drive. Pi's RPC mode never says its version, so
// the CLI is asked before a session is started on it.
func (a *Adapter) compatible(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd, err := a.command(ctx, []string{"PI_SKIP_VERSION_CHECK=1"}, "--version")
	if err != nil {
		return err
	}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("could not read Pi's version: %w", err)
	}
	version := ""
	if fields := strings.Fields(string(out)); len(fields) > 0 {
		version = fields[len(fields)-1]
	}
	if !SupportsRPC(version) {
		return fmt.Errorf("Outpost needs Pi 1.9.1 or a later 1.x release, and this machine has %s", cmp.Or(version, "a version it cannot read"))
	}
	return nil
}

func (a *Adapter) Open(ctx context.Context, s session.Session) (session.Runtime, error) {
	if err := a.compatible(ctx); err != nil {
		return nil, err
	}
	var selector []string
	switch {
	case s.NativeID != nil && *s.NativeID != "":
		// Pi writes a conversation down at its first prompt. One that was never prompted can
		// only be made again, under the same id; one with history must be found.
		if s.RequireResume {
			selector = []string{"--session", a.reopen(*s.NativeID, s.Cwd)}
		} else {
			selector = []string{"--session-id", *s.NativeID}
		}
	case s.ForkedFrom != nil:
		if s.ForkedFrom.NativeID == "" || s.ForkedFrom.NativeTurnID != "" {
			return nil, errors.New("Pi can only fork the whole conversation")
		}
		selector = []string{"--fork", s.ForkedFrom.NativeID}
	case s.RequireResume:
		return nil, errors.New("the Pi conversation ID is missing")
	}
	rt, err := a.launch(ctx, s, selector)
	// Pi writes a conversation down only once a prompt has run. One that Outpost counts as
	// begun (a command an extension handled, a prompt refused for want of a sign-in) is then
	// not there to resume. It is made again under its id, and the person is told.
	if err != nil && len(selector) == 2 && selector[0] == "--session" && strings.Contains(err.Error(), "No session found") {
		if rt, err = a.launch(ctx, s, []string{"--session-id", *s.NativeID}); err == nil {
			rt.mu.Lock()
			rt.fresh = true
			rt.mu.Unlock()
		}
	}
	if err != nil {
		return nil, err
	}
	return rt, nil
}

// reopen is how Pi is told which conversation to open again: its file when there is one for
// this folder, else its id. Given an id, Pi asks at the terminal before it opens a conversation
// kept outside the folder's own sessions, which nothing can answer here.
func (a *Adapter) reopen(id, cwd string) string {
	if path, _, _ := a.find(id, cwd); path != "" {
		return path
	}
	return id
}

// launch starts Pi on the conversation selector names and learns which one it opened.
func (a *Adapter) launch(ctx context.Context, s session.Session, selector []string) (*runtime, error) {
	// Private to this process, and gone with it: nothing a session edits can change the
	// gate the next one loads.
	dir, err := os.MkdirTemp("", "outpost-pi-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	gate := filepath.Join(dir, "outpost-bridge.ts")
	prompt := filepath.Join(dir, "outpost-prompt.md")
	notes := cmp.Or(s.Instructions, session.ClientNotes)
	if s.Plan {
		notes += planNote
	}
	if err := os.WriteFile(gate, bridge, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(prompt, []byte(notes), 0o600); err != nil {
		return nil, err
	}
	servers, configured := mcpServers(s)
	spec, err := json.Marshal(servers)
	if err != nil {
		return nil, err
	}
	args := []string{"--mode", "rpc", "-e", gate, "--append-system-prompt", prompt}
	if s.Model != nil && *s.Model != "" {
		args = append(args, "--model", *s.Model)
	}
	if s.Effort != nil && *s.Effort != "" {
		args = append(args, "--thinking", *s.Effort)
	}
	args = append(args, selector...)
	// A session owns its process beyond the call that opened it.
	cmd, err := a.command(context.Background(), []string{"PI_SKIP_VERSION_CHECK=1"}, args...)
	if err != nil {
		return nil, err
	}
	mcp := ""
	if len(servers) > 0 {
		mcp = string(spec)
	}
	cmd.Env = hostenv.Merge(cmd.Env, map[string]*string{"OUTPOST_PI_MCP": &mcp})
	cmd.Dir = s.Cwd
	procgroup.Own(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	rt := newRuntime(a, s, cmd, stdin, dir, configured)
	cmd.Stderr = &rt.stderr
	started, gone := func(int) {}, func() {}
	if a.Spawn != nil {
		var extra []string
		extra, started, gone = a.Spawn(s.ID)
		cmd.Env = append(cmd.Env, extra...)
	}
	if err := procgroup.Start(cmd); err != nil {
		stdin.Close()
		stdout.Close()
		gone()
		rt.out.Stop()
		return nil, fmt.Errorf("could not start Pi: %w", err)
	}
	started(cmd.Process.Pid)
	ownStarted(cmd.Process.Pid)
	keep = true
	release := rt.out.Hold()
	defer release()
	go rt.read(stdout, gone)
	ctx, cancel := context.WithTimeout(ctx, openWait)
	defer cancel()
	if err := rt.open(ctx, s); err != nil {
		printed := rt.stderr.String()
		rt.out.Stop()
		rt.Close()
		<-rt.done
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == context.DeadlineExceeded {
			// Started, and never answered: say so, with what it printed meanwhile.
			return nil, &session.StartTimeout{Harness: "Pi", Wait: openWait, Output: session.StartOutput(printed)}
		}
		return nil, fmt.Errorf("opening Pi: %w", err)
	}
	return rt, nil
}

// open learns which conversation Pi opened and reports it.
func (rt *runtime) open(ctx context.Context, s session.Session) error {
	var state struct {
		SessionID string `json:"sessionId"`
		Thinking  string `json:"thinkingLevel"`
		Model     *model `json:"model"`
	}
	if err := rt.call(ctx, acp.Object{"type": "get_state"}, &state); err != nil {
		return err
	}
	switch {
	case state.SessionID == "":
		return errors.New("Pi did not name its conversation")
	case s.NativeID != nil && *s.NativeID != "" && state.SessionID != *s.NativeID:
		return errors.New("Pi opened another conversation than the one asked for")
	case (s.NativeID == nil || *s.NativeID == "") && s.ForkedFrom != nil && state.SessionID == s.ForkedFrom.NativeID:
		return errors.New("Pi did not make a new conversation for the fork")
	}
	current := state.Model.id()
	rt.mu.Lock()
	rt.native, rt.model, rt.effort = state.SessionID, current, state.Thinking
	rt.mu.Unlock()
	meta := session.AdapterEvent{Kind: session.EventMeta, NativeSessionID: &state.SessionID}
	if current != "" && (s.Model == nil || *s.Model == "") {
		meta.Model = &current
	}
	rt.out.Send(meta)
	go rt.refresh(true)
	return nil
}

// model is a model as Pi describes it.
type model struct {
	ID        string                     `json:"id"`
	Name      string                     `json:"name"`
	Provider  string                     `json:"provider"`
	Reasoning bool                       `json:"reasoning"`
	Levels    map[string]json.RawMessage `json:"thinkingLevelMap"`
}

// id is the model as Outpost names it, provider/id, or "" for none. With nothing signed in, Pi
// reports a placeholder whose provider is "unknown".
func (m *model) id() string {
	if m == nil || m.ID == "" || m.Provider == "" || m.Provider == "unknown" {
		return ""
	}
	return m.Provider + "/" + m.ID
}

// openWait is how long a new Pi has to say which conversation it opened.
var openWait = 45 * time.Second
