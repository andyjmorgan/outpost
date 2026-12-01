package mcpserver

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

// AgentWakeInput changes one pending wake for a permanent conversation.
type AgentWakeInput struct {
	Machine string `json:"machine" jsonschema:"home machine ID or name"`
	Session string `json:"session" jsonschema:"permanent named-agent session ID"`
	At      string `json:"at,omitempty" jsonschema:"when to resume in RFC3339 with time zone; replaces the previous wake"`
	Cancel  bool   `json:"cancel,omitempty" jsonschema:"clear the next wake instead of setting a time"`
}

type AgentWakeResult struct {
	At         *time.Time `json:"at,omitempty"`
	Cancelled  bool       `json:"cancelled,omitempty"`
	Access     string     `json:"access,omitempty"`
	ApproveURL string     `json:"approveUrl,omitempty"`
	Error      string     `json:"error,omitempty"`
}

func (s *Server) agentWake(ctx context.Context, req *mcp.CallToolRequest, in AgentWakeInput) (*mcp.CallToolResult, AgentWakeResult, error) {
	var result AgentWakeResult
	u, err := userOf(req)
	if err != nil {
		return nil, result, err
	}
	if in.Machine == "" || in.Session == "" || (in.At == "") != in.Cancel {
		return nil, result, errors.New("pass the machine, permanent session and either at or cancel")
	}
	var at *time.Time
	if !in.Cancel {
		due, err := time.Parse(time.RFC3339Nano, in.At)
		if err != nil {
			return nil, result, errors.New("at must be RFC3339 with a time zone")
		}
		at = &due
	}
	ctx, cancel := context.WithTimeout(ctx, perHost+15*time.Second)
	defer cancel()
	c, h, ask, early, err := s.reach(ctx, req, u, in.Machine)
	if c == nil {
		if early != nil {
			result.Access, result.ApproveURL, result.Error = early.Access, early.ApproveURL, early.Error
		}
		return ask, result, err
	}
	defer c.Close()
	err = c.Call(ctx, "agents.setWake", map[string]any{"sessionId": in.Session, "at": at, "cancel": in.Cancel}, &result)
	if err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"steer" scope`) {
			if ask, err := s.approval(u, req); ask != nil || err != nil {
				return ask, result, err
			}
			key, err := s.key(u)
			if err != nil {
				return nil, result, err
			}
			result.Access, result.ApproveURL = AccessNeedsApproval, s.approveURL(u, key)
			result.Error = "Choose View and steer sessions for this machine to schedule a wake."
			return nil, result, nil
		}
		if errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden && (strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions")))) {
			return nil, result, fmt.Errorf("update Outpost on %s to schedule named-agent wakes", h.Name)
		}
		return nil, result, err
	}
	result.Cancelled = in.Cancel
	return nil, result, nil
}
