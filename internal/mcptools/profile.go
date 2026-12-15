package mcptools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AgentProfileInput reads or edits a named agent's profile.
type AgentProfileInput struct {
	Machine  string  `json:"machine" jsonschema:"home machine ID or name"`
	Session  string  `json:"session" jsonschema:"permanent named-agent session ID"`
	Action   string  `json:"action" jsonschema:"get to read the profile; set to change prompt, folder or model; rename to change the display name"`
	Prompt   *string `json:"prompt,omitempty" jsonschema:"with set: the complete new standing prompt, preserved verbatim; omitted keeps the current prompt"`
	Folder   *string `json:"folder,omitempty" jsonschema:"with set: actual working folder, an absolute path on the home machine; empty resets to its user's home, omitted keeps the current folder. Requires Agent migration and an idle agent"`
	Model    *string `json:"model,omitempty" jsonschema:"with set: model for this harness; empty resets to the harness default, omitted keeps the current model"`
	Name     string  `json:"name,omitempty" jsonschema:"with rename: the new display name"`
	Revision string  `json:"revision,omitempty" jsonschema:"with set or rename: the revision get returned; a stale one is refused, so get again and reapply your edit"`
}

// AgentProfile is a named agent's profile as Outpost MCP shows it.
type AgentProfile struct {
	Name     string `json:"name,omitempty"`
	Job      string `json:"job,omitempty"`
	Harness  string `json:"harness,omitempty"`
	IconURL  string `json:"iconUrl,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Plan     bool   `json:"plan,omitempty"`
	Model    string `json:"model,omitempty"`
	Folder   string `json:"folder,omitempty" jsonschema:"actual working folder; absent when the host does not expose it (Agent migration is off or the host is old)"`
	Prompt   string `json:"prompt"`
	Revision string `json:"revision"`
}

type AgentProfileResult struct {
	AgentProfile
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
}

func agentFolder(folder *string) error {
	if folder != nil && *folder != "" && !fullPath(*folder) {
		return errors.New("folder must be an absolute path on the home machine, or empty for its user's home")
	}
	return nil
}

// Older hosts can reject or silently ignore settings. Check before any mutation, including
// explicit clears, without disturbing prompt-only edits and creates on those hosts.
func agentSettingsSupported(ctx context.Context, c Conn, h Host) error {
	var info wire.HostInfoResult
	if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
		return err
	}
	if info.Host == nil || !slices.Contains(info.Host.Capabilities, "agents.profileSettings") {
		return fmt.Errorf("update Outpost on %s to set a named agent's folder or model through MCP", h.Name)
	}
	return nil
}

func (s *Tools) agentProfile(ctx context.Context, req *mcp.CallToolRequest, in AgentProfileInput) (*mcp.CallToolResult, AgentProfileResult, error) {
	var result AgentProfileResult
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, result, err
	}
	if in.Machine == "" || in.Session == "" {
		return nil, result, errors.New("pass a home machine and permanent session")
	}
	in.Name = strings.TrimSpace(in.Name)
	settings := in.Folder != nil || in.Model != nil
	switch {
	case in.Action == "get" && in.Prompt == nil && !settings && in.Name == "" && in.Revision == "":
	case in.Action == "set" && (in.Prompt != nil || settings) && (in.Prompt == nil || strings.TrimSpace(*in.Prompt) != "") && in.Name == "" && in.Revision != "":
	case in.Action == "rename" && in.Prompt == nil && !settings && in.Name != "" && in.Revision != "":
	default:
		return nil, result, errors.New("choose get; set with prompt, folder or model and the revision get returned; or rename with the new name and the revision get returned")
	}
	if err := agentFolder(in.Folder); err != nil {
		return nil, result, err
	}
	// Saving also fetches the shared Outpost prompt, with its own 15-second deadline.
	ctx, cancel := context.WithTimeout(ctx, perHost+20*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		result.Access, result.Error = early.Access, early.Error
		return nil, result, err
	}
	defer c.Close()
	if settings {
		if err := agentSettingsSupported(ctx, c, h); err != nil {
			return nil, result, err
		}
	}
	switch in.Action {
	case "set":
		prompt := in.Prompt
		if prompt == nil {
			var cur wire.AgentProfile
			err = c.Call(ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: in.Session}, &cur)
			if err == nil && cur.Revision == nil {
				return nil, result, errors.New("this agent no longer exists")
			}
			prompt = &cur.Prompt
		}
		if err == nil {
			// The caller's revision guards the prompt fetched above too. Omitted settings stay
			// omitted; explicit empty strings reset the folder/model on the host.
			err = c.Call(ctx, wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &in.Session, Prompt: *prompt, Cwd: in.Folder, Model: in.Model, Revision: &in.Revision}, nil)
		}
	case "rename":
		// The save carries the whole prompt, so it is the one stored now. The revision guards
		// it: a prompt edited since makes the machine refuse the rename rather than undo the edit.
		var cur wire.AgentProfile
		if err = c.Call(ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: in.Session}, &cur); err == nil {
			if cur.Revision == nil {
				return nil, result, errors.New("this agent no longer exists")
			}
			// The id stays: the permanent chat, its schedule and wakes keep going under the new name.
			err = c.Call(ctx, wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &in.Session, Name: &in.Name, Prompt: cur.Prompt, Revision: &in.Revision}, nil)
		}
	}
	var p wire.AgentProfile
	if err == nil {
		err = c.Call(ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: in.Session}, &p)
	}
	if err == nil {
		if p.Revision == nil {
			// A standalone definition, not a named agent.
			return nil, result, errors.New("this agent no longer exists")
		}
		result.AgentProfile = AgentProfile{Name: wire.Val(p.Name, ""), Job: wire.Val(p.Job, ""), Harness: string(wire.Val(p.Harness, "")), IconURL: wire.Val(p.IconURL, ""),
			Mode: string(wire.Val(p.Mode, "")), Plan: wire.Val(p.Plan, false), Model: wire.Val(p.Model, ""), Folder: wire.Val(p.Cwd, ""), Prompt: p.Prompt, Revision: *p.Revision}
		return nil, result, nil
	}
	if needsSteer(err) {
		return nil, result, readOnlyOn(h)
	}
	var rpcErr *wire.Error
	if errors.As(err, &rpcErr) {
		switch {
		case agentsTooOld(err):
			return nil, result, fmt.Errorf("update Outpost on %s to manage agent profiles", h.Name)
		case rpcErr.Code == wire.CodeConflict && in.Action != "get" && strings.Contains(rpcErr.Message, "profile changed"):
			return nil, result, errors.New("the profile changed since you read it: call agent_profile get, reapply your edit to the latest profile, and try again with its revision")
		}
	}
	return nil, result, err
}
