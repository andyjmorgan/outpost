package mcptools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type AgentCreateInput struct {
	Machine    string `json:"machine" jsonschema:"home machine ID or name from machines_list"`
	Name       string `json:"name" jsonschema:"display name for the agent"`
	Job        string `json:"job" jsonschema:"short description of the agent's job"`
	Harness    string `json:"harness" jsonschema:"claude or codex"`
	Prompt     string `json:"prompt" jsonschema:"standing instructions for the agent, preserved verbatim"`
	IconURL    string `json:"iconUrl,omitempty" jsonschema:"optional icon URL (HTTPS or a URL on the Outpost site)"`
	RequestKey string `json:"requestKey,omitempty" jsonschema:"stable creation key for this connection on this machine; defaults to the name. Reuse it for retries, or choose another to create a second agent with the same name"`
}

type AgentCreated struct {
	MachineID string `json:"machineId,omitempty"`
	SessionID string `json:"sessionId,omitempty" jsonschema:"permanent chat and agent ID; pass it as session to session_send or session_read"`
	Name      string `json:"name,omitempty"`
	ChatURL   string `json:"chatUrl,omitempty"`
	Access    string `json:"access,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (s *Tools) agentCreate(ctx context.Context, req *mcp.CallToolRequest, in AgentCreateInput) (*mcp.CallToolResult, AgentCreated, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, AgentCreated{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if strings.TrimSpace(in.Machine) == "" || in.Name == "" || strings.TrimSpace(in.Job) == "" || strings.TrimSpace(in.Prompt) == "" {
		return nil, AgentCreated{}, errors.New("pass a home machine, name, job and standing prompt")
	}
	if in.Harness == string(wire.HarnessAntigravity) || in.Harness == "gemini" {
		return nil, AgentCreated{}, errors.New("agent_create starts agents in Ask mode. Create the Gemini agent under Agents in the Outpost web app and choose Full access")
	}
	if in.Harness != "claude" && in.Harness != "codex" {
		return nil, AgentCreated{}, errors.New("harness must be claude or codex")
	}
	if in.RequestKey == "" {
		in.RequestKey = in.Name
	}
	// Creating also fetches the shared Outpost prompt, with its own 15-second deadline.
	ctx, cancel := context.WithTimeout(ctx, perHost+20*time.Second)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if c == nil {
		return nil, AgentCreated{MachineID: h.ID, Access: early.Access, Error: early.Error}, err
	}
	defer c.Close()
	// The MCP service handles the private prompt, then sends it over the encrypted channel.
	// Machine selection is already complete and the host derives the permanent ID.
	var created wire.Session
	// A map rather than wire.AgentProfile: that writes its fields in the schema's order, and this
	// request has always gone with its keys sorted. The host reads either.
	args := map[string]string{"name": in.Name, "job": in.Job, "harness": in.Harness, "prompt": in.Prompt, "iconUrl": in.IconURL, "requestKey": in.RequestKey}
	if err := c.Call(ctx, wire.MethodAgentsCreate, args, &created); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) {
			switch {
			case needsSteer(err):
				return nil, AgentCreated{}, readOnlyOn(h)
			case rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"admin" scope`)):
				return nil, AgentCreated{}, fmt.Errorf("update Outpost on %s to a version that supports agent_create", h.Name)
			}
		}
		return nil, AgentCreated{}, err
	}
	return nil, AgentCreated{MachineID: h.ID, SessionID: created.ID, Name: in.Name, ChatURL: strings.TrimRight(s.WebURL, "/") + "/agents/" + url.PathEscape(h.ID) + "/" + url.PathEscape(created.ID)}, nil
}
