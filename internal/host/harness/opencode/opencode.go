// Package opencode drives OpenCode's ACP v1 stdio server.
package opencode

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"golang.org/x/mod/semver"
)

type Adapter struct {
	Env       func() []string
	OnWire    func(sessionID, direction string, line []byte)
	OnUnknown func(where string, raw json.RawMessage)
	Spawn     func(sessionID string) (env []string, started func(int), done func())
}

// SupportsACP reports whether this OpenCode version is one the adapter drives: 1.19.6 or later,
// in any major series. Whether a later series still speaks the protocol is checked when a session
// opens (ACP protocol version 1).
func SupportsACP(version string) bool {
	v := "v" + version
	return semver.IsValid(v) && semver.Compare(v, "v1.19.6") >= 0
}

func (*Adapter) Harness() string { return session.HarnessOpenCode }
func (*Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Fork: session.ForkLatest, PlanAtStart: true, ModesAtStart: []string{session.ModeAsk, session.ModeAcceptEdits, session.ModeAuto, session.ModeFullAccess}}
}

// legacy reports whether the installed OpenCode is the 1.x series. 1.x runs its own server per
// process and takes server flags on acp; 2.x shares a background server and refuses them.
func legacy(env []string) bool {
	return semver.Major("v"+hostenv.Version(env, "opencode")) == "v1"
}

func (a *Adapter) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	cli := acp.CLI{Binary: "opencode", Missing: "OpenCode is not installed on this machine", Env: a.Env, ExtraEnv: []string{"OPENCODE_DISABLE_AUTOUPDATE=true", "OPENCODE_EXPERIMENTAL_BACKGROUND_SUBAGENTS=false"}}
	return cli.Command(ctx, args...)
}

func (a *Adapter) Open(ctx context.Context, s session.Session) (session.Runtime, error) {
	f := &flavour{adapter: a, agent: "outpost-" + wire.NewUUID(), mode: s.Mode, plan: s.Plan}
	cfg := acp.Config{Name: "OpenCode", CLI: "OpenCode", Report: "opencode", OnWire: a.OnWire, OnUnknown: a.OnUnknown, Spawn: a.Spawn}
	// Native slash commands can select a different agent with its own permissions.
	if s.Plan || s.Mode != session.ModeFullAccess {
		cfg.DisableCommands = "OpenCode custom commands require full access. Send a plain message in this mode."
	}
	rt, err := acp.Open(ctx, cfg, f, s)
	if err != nil {
		return nil, err
	}
	return rt, nil
}

type flavour struct {
	acp.Standard
	adapter     *Adapter
	agent, mode string
	plan        bool
}

// OpenCode evaluates permission entries in insertion order. The wildcard must precede
// specific rules. Plan is a read-only agent even when the previous turn had full access.
func permissions(mode string, plan bool) (map[string]string, error) {
	rules := map[string]string{"*": "ask", "read": "allow", "glob": "allow", "grep": "allow", "list": "allow", "todowrite": "allow", "task": "deny", "question": "deny", "plan_enter": "deny", "plan_exit": "deny"}
	switch mode {
	case session.ModeAsk:
	case session.ModeAuto, session.ModeAcceptEdits:
		rules["edit"] = "allow"
		if mode == session.ModeAuto {
			rules["webfetch"] = "allow"
		}
	case session.ModeFullAccess:
		rules = map[string]string{"*": "allow", "question": "deny", "plan_enter": "deny", "plan_exit": "deny"}
	default:
		return nil, fmt.Errorf("unknown OpenCode permission mode %q", mode)
	}
	if plan {
		rules = map[string]string{"*": "deny", "read": "allow", "glob": "allow", "grep": "allow", "list": "allow", "todowrite": "allow"}
	}
	return rules, nil
}

func (f *flavour) Command(ctx context.Context, s session.Session) (*exec.Cmd, error) {
	cmd, err := f.adapter.command(ctx, "acp")
	if err != nil {
		return nil, err
	}
	if legacy(cmd.Env) {
		cmd.Args = append(cmd.Args, "--hostname", "127.0.0.1", "--port", "0", "--mdns=false")
	}
	rules, err := permissions(s.Mode, s.Plan)
	if err != nil {
		return nil, err
	}
	// A unique primary agent avoids inheriting a project's build-agent permission overrides.
	config := map[string]json.RawMessage{}
	if raw := hostenv.Get(cmd.Env, "OPENCODE_CONFIG_CONTENT"); raw != "" {
		if json.Unmarshal([]byte(raw), &config) != nil || config == nil {
			return nil, errors.New("OPENCODE_CONFIG_CONTENT must be a JSON object")
		}
	}
	agents := map[string]json.RawMessage{}
	if raw := config["agent"]; len(raw) > 0 && (json.Unmarshal(raw, &agents) != nil || agents == nil) {
		return nil, errors.New("invalid OpenCode agent configuration")
	}
	prompt := cmp.Or(s.Instructions, session.ClientNotes)
	if s.Plan {
		prompt += "\nWork in plan mode. Present your proposed plan to the operator."
	}
	// Escape only the injected prompt. The user's own config may use OpenCode's
	// text expansions, and permission objects rely on their original key order.
	agent, err := json.Marshal(acp.Object{"mode": "primary", "prompt": prompt, "permission": rules})
	if err != nil {
		return nil, err
	}
	literal := strings.NewReplacer("{file:", `\u007bfile:`, "{env:", `\u007benv:`).Replace(string(agent))
	agents[f.agent] = json.RawMessage(literal)
	config["agent"], err = json.Marshal(agents)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	content := string(b)
	password := wire.NewUUID()
	cmd.Env = hostenv.Merge(cmd.Env, map[string]*string{"OPENCODE_CONFIG_CONTENT": &content, "OPENCODE_SERVER_PASSWORD": &password})
	return cmd, nil
}

func (f *flavour) Open(ctx context.Context, rt *acp.Runtime, s session.Session) (acp.Setup, error) {
	var opened acp.Setup
	var hello struct {
		ProtocolVersion   int
		AgentInfo         struct{ Name, Version string }
		AgentCapabilities struct{ SessionCapabilities map[string]json.RawMessage }
	}
	if err := rt.Initialize(ctx, &hello); err != nil {
		return opened, err
	}
	if hello.ProtocolVersion != 1 || !strings.EqualFold(hello.AgentInfo.Name, "opencode") || !SupportsACP(hello.AgentInfo.Version) {
		return opened, errors.New("OpenCode requires ACP v1 and OpenCode 1.19.6 or later")
	}
	servers, configured := acp.MCPServers(s)
	params := acp.Object{"cwd": s.Cwd, "mcpServers": servers}
	method := "new"
	switch {
	case s.NativeID != nil && *s.NativeID != "":
		method = "resume"
		params["sessionId"] = *s.NativeID
	case s.ForkedFrom != nil:
		if s.ForkedFrom.NativeID == "" || s.ForkedFrom.NativeTurnID != "" {
			return opened, errors.New("OpenCode can only fork the whole conversation")
		}
		method = "fork"
		params["sessionId"] = s.ForkedFrom.NativeID
	case s.RequireResume:
		return opened, errors.New("OpenCode conversation ID is missing")
	}
	if method != "new" && hello.AgentCapabilities.SessionCapabilities[method] == nil {
		return opened, fmt.Errorf("OpenCode does not offer session/%s", method)
	}
	if err := rt.Call(ctx, "session/"+method, params, &opened); err != nil {
		return opened, err
	}
	if method == "resume" && opened.ID == "" {
		opened.ID = *s.NativeID
	}
	if opened.ID == "" || method == "resume" && opened.ID != *s.NativeID || method == "fork" && opened.ID == s.ForkedFrom.NativeID {
		return opened, errors.New("OpenCode returned an invalid session identity")
	}
	opened.Servers = configured
	return opened, nil
}

func (f *flavour) Apply(ctx context.Context, rt *acp.Runtime, c session.Config) error {
	if c.Mode != f.mode || c.Plan != f.plan {
		return errors.New("OpenCode must resume in the selected permission mode before starting a turn")
	}
	if err := rt.SetOption(ctx, "mode", f.agent); err != nil {
		return err
	}
	if c.Model != nil {
		if err := rt.SetOption(ctx, "model", *c.Model); err != nil {
			return err
		}
	}
	if c.Effort != nil {
		return rt.SetOption(ctx, "effort", *c.Effort)
	}
	return nil
}

// OpenCode sends shell commands as rawInput.command and exit codes in rawOutput.metadata.exit.
func (f *flavour) ToolCall(s *acp.State, id string, t *acp.Tool, raw json.RawMessage) bool {
	if t.Kind == "think" {
		var input struct {
			Description, Prompt string
			AgentType           string `json:"subagent_type"`
		}
		_ = json.Unmarshal(t.Input, &input)
		result, _ := acp.Tail(t.Output)
		s.Item(id, "", "subagent", t.Status, acp.Object{"title": cmp.Or(input.Description, t.Title), "agentType": input.AgentType, "prompt": input.Prompt, "result": result, "background": false, "childSessionId": nil})
		return true
	}
	if t.Kind != "execute" {
		return false
	}
	var input struct{ Command, Cwd, Description string }
	_ = json.Unmarshal(t.Input, &input)
	var update struct {
		RawOutput struct{ Metadata struct{ Exit *int } }
	}
	if json.Unmarshal(raw, &update) == nil && update.RawOutput.Metadata.Exit != nil {
		t.ExitCode = update.RawOutput.Metadata.Exit
	}
	if t.ExitCode != nil && *t.ExitCode != 0 {
		t.Status = session.ItemFailed
	}
	out, cut := acp.Tail(t.Output)
	s.Item(id, "", "command", t.Status, acp.Object{"command": cmp.Or(input.Command, t.Title), "cwd": input.Cwd, "description": input.Description, "exitCode": t.ExitCode, "output": out, "outputTruncated": cut, "background": false})
	return true
}
