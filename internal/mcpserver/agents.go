package mcpserver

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
	IconURL    string `json:"iconUrl,omitempty" jsonschema:"optional HTTP or HTTPS icon URL; the web UI displays same-origin icons"`
	RequestKey string `json:"requestKey,omitempty" jsonschema:"stable creation key for this connection on this machine; defaults to the name. Reuse it for retries, or choose another to create a second agent with the same name"`
}

type AgentCreated struct {
	MachineID  string `json:"machineId,omitempty"`
	SessionID  string `json:"sessionId,omitempty" jsonschema:"permanent chat and agent ID; pass it as session to session_send or session_read"`
	Name       string `json:"name,omitempty"`
	ChatURL    string `json:"chatUrl,omitempty"`
	Access     string `json:"access,omitempty"`
	ApproveURL string `json:"approveUrl,omitempty"`
	Error      string `json:"error,omitempty"`
}

func (s *Server) agentCreate(ctx context.Context, req *mcp.CallToolRequest, in AgentCreateInput) (*mcp.CallToolResult, AgentCreated, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, AgentCreated{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if strings.TrimSpace(in.Machine) == "" || in.Name == "" || strings.TrimSpace(in.Job) == "" || strings.TrimSpace(in.Prompt) == "" {
		return nil, AgentCreated{}, errors.New("pass a home machine, name, job and standing prompt")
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
	c, h, ask, early, err := s.reach(ctx, req, u, in.Machine)
	if c == nil {
		var out AgentCreated
		if early != nil {
			out = AgentCreated{MachineID: h.ID, Access: early.Access, ApproveURL: early.ApproveURL, Error: early.Error}
		}
		return ask, out, err
	}
	defer c.Close()
	// The MCP service handles the private prompt, then sends it over the encrypted channel.
	// Machine selection is already complete and the host derives the permanent ID.
	var created hostSession
	args := map[string]string{"name": in.Name, "job": in.Job, "harness": in.Harness, "prompt": in.Prompt, "iconUrl": in.IconURL, "requestKey": in.RequestKey}
	if err := c.Call(ctx, "agents.create", args, &created); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) {
			switch {
			case rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"steer" scope`):
				if ask, err := s.approval(u, req); ask != nil || err != nil {
					return ask, AgentCreated{}, err
				}
				key, err := s.key(u)
				if err != nil {
					return nil, AgentCreated{}, err
				}
				return nil, AgentCreated{MachineID: h.ID, Access: AccessNeedsApproval, ApproveURL: s.approveURL(u, key), Error: "Choose View and steer sessions for this machine to create an agent."}, nil
			case rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"admin" scope`)):
				return nil, AgentCreated{}, fmt.Errorf("update Outpost on %s to a version that supports agent_create", h.Name)
			}
		}
		return nil, AgentCreated{}, err
	}
	return nil, AgentCreated{MachineID: h.ID, SessionID: created.ID, Name: in.Name, ChatURL: strings.TrimRight(s.cfg.WebURL, "/") + "/agents/" + url.PathEscape(h.ID) + "/" + url.PathEscape(created.ID)}, nil
}
