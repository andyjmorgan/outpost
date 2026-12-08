package antigravity

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

type object = acp.Object

func (a *Adapter) Open(ctx context.Context, s session.Session) (session.Runtime, error) {
	cfg := acp.Config{Name: "Gemini", CLI: "Antigravity", OnWire: a.OnWire, Spawn: a.Spawn}
	if a.OnUnknown != nil {
		// Named for the harness, as the other adapters' reports are.
		cfg.OnUnknown = func(where string, raw json.RawMessage) { a.OnUnknown("gemini "+where, raw) }
	}
	rt, err := acp.Open(ctx, cfg, &flavour{a: a}, s)
	if err != nil {
		return nil, err
	}
	return rt, nil
}

// flavour is what is Antigravity's own in an ACP session. It uses no extensions.
type flavour struct {
	acp.Standard
	a *Adapter
}

func (f *flavour) Command(ctx context.Context, s session.Session) (*exec.Cmd, error) {
	args := []string{"acp"}
	if s.Mode == session.ModeFullAccess && !s.Plan {
		args = append(args, "--dangerously-skip-permissions")
	}
	return f.a.command(ctx, args...)
}

func (f *flavour) Open(ctx context.Context, rt *acp.Runtime, s session.Session) (acp.Setup, error) {
	var result acp.Setup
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
	if err := rt.Initialize(ctx, &hello); err != nil {
		return result, err
	}
	if hello.ProtocolVersion != 1 || !SupportsACP(hello.AgentInfo.Version) {
		return result, errors.New("Gemini requires Antigravity CLI 1.5.1 or later with ACP v1")
	}
	if !hello.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append {
		return result, errors.New("Antigravity does not support Outpost session instructions")
	}
	if err := rt.Call(ctx, "authenticate", object{"methodId": "oauth-personal"}, nil); err != nil {
		return result, fmt.Errorf("personal Antigravity sign-in: %w", err)
	}
	servers, configured := acp.MCPServers(s)
	params := object{"cwd": s.Cwd, "mcpServers": servers, "_meta": object{"antigravity": object{"systemPrompt": object{"append": cmp.Or(s.Instructions, session.ClientNotes)}}}}
	method := "new"
	switch {
	case s.NativeID != nil && *s.NativeID != "":
		method = "resume"
		params["sessionId"] = *s.NativeID
	case s.ForkedFrom != nil:
		if s.ForkedFrom.NativeID == "" || s.ForkedFrom.NativeTurnID != "" {
			return result, errors.New("Gemini can only fork the latest native session")
		}
		method = "fork"
		params["sessionId"] = s.ForkedFrom.NativeID
	case s.RequireResume:
		return result, errors.New("Gemini conversation ID is missing")
	}
	if method != "new" && hello.AgentCapabilities.SessionCapabilities[method] == nil {
		return result, fmt.Errorf("Antigravity does not offer session/%s", method)
	}
	if err := rt.Call(ctx, "session/"+method, params, &result); err != nil {
		return result, err
	}
	if result.ID == "" || method == "resume" && result.ID != *s.NativeID || method == "fork" && result.ID == s.ForkedFrom.NativeID {
		return result, errors.New("Antigravity returned an invalid session identity")
	}
	result.Servers = configured
	return result, nil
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

func (f *flavour) Apply(ctx context.Context, rt *acp.Runtime, c session.Config) error {
	fullAccess := c.Mode == session.ModeFullAccess && !c.Plan
	wantMode := acpMode(c.Mode, c.Plan)
	curMode := rt.Option("mode")
	var modeOpt *string
	if !fullAccess || (curMode != "" && curMode != wantMode) {
		modeOpt = &wantMode
	}
	for _, option := range []struct {
		id    string
		value *string
	}{{"mode", modeOpt}, {"model", c.Model}, {"thought_level", c.Effort}} {
		if option.value == nil {
			continue
		}
		if err := rt.SetOption(ctx, option.id, *option.value); err != nil {
			return err
		}
	}
	return nil
}
