package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AgentProfileInput reads or edits a named agent's standing prompt.
type AgentProfileInput struct {
	Machine  string  `json:"machine" jsonschema:"home machine ID or name"`
	Session  string  `json:"session" jsonschema:"permanent named-agent session ID"`
	Action   string  `json:"action" jsonschema:"get to read the profile and its exact standing prompt; set to replace the standing prompt; rename to change the display name"`
	Prompt   *string `json:"prompt,omitempty" jsonschema:"with set: the complete new standing prompt, preserved verbatim"`
	Name     string  `json:"name,omitempty" jsonschema:"with rename: the new display name"`
	Revision string  `json:"revision,omitempty" jsonschema:"with set or rename: the revision get returned; a stale one is refused, so get again and reapply your edit"`
}

// AgentProfile is a named agent's profile as Outpost MCP shows it. Only the prompt and name can
// be changed here; the rest is the owner's to edit in the Outpost web app.
type AgentProfile struct {
	Name     string `json:"name,omitempty"`
	Job      string `json:"job,omitempty"`
	Harness  string `json:"harness,omitempty"`
	IconURL  string `json:"iconUrl,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Plan     bool   `json:"plan,omitempty"`
	Model    string `json:"model,omitempty"`
	Prompt   string `json:"prompt"`
	Revision string `json:"revision"`
}

type AgentProfileResult struct {
	AgentProfile
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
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
	switch {
	case in.Action == "get" && in.Prompt == nil && in.Name == "" && in.Revision == "":
	case in.Action == "set" && in.Prompt != nil && strings.TrimSpace(*in.Prompt) != "" && in.Name == "" && in.Revision != "":
	case in.Action == "rename" && in.Prompt == nil && in.Name != "" && in.Revision != "":
	default:
		return nil, result, errors.New("choose get; set with the new standing prompt and the revision get returned; or rename with the new name and the revision get returned")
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
	switch in.Action {
	case "set":
		// Only the id, prompt and revision: the machine keeps the rest of the profile as stored.
		err = c.Call(ctx, wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &in.Session, Prompt: *in.Prompt, Revision: &in.Revision}, nil)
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
			Mode: string(wire.Val(p.Mode, "")), Plan: wire.Val(p.Plan, false), Model: wire.Val(p.Model, ""), Prompt: p.Prompt, Revision: *p.Revision}
		return nil, result, nil
	}
	if needsSteer(err) {
		return nil, result, readOnlyOn(h)
	}
	var rpcErr *wire.Error
	if errors.As(err, &rpcErr) {
		switch {
		case rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && (strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions"))):
			return nil, result, fmt.Errorf("update Outpost on %s to manage agent profiles", h.Name)
		case rpcErr.Code == wire.CodeConflict && in.Action != "get":
			return nil, result, errors.New("the profile changed since you read it: call agent_profile get, reapply your edit to the latest prompt, and set again with its revision")
		}
	}
	return nil, result, err
}
