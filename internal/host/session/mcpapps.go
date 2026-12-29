package session

import (
	"context"
	"encoding/json"
	"strings"
)

// MCPAppView is an MCP App's view as read from its tool server: the HTML a client draws in its
// sandboxed frame, and what the server declared it needs to reach. Nothing here trusts it.
type MCPAppView struct {
	URI           string          `json:"uri"`
	HTML          string          `json:"html"`
	CSP           json.RawMessage `json:"csp,omitempty"`
	Permissions   json.RawMessage `json:"permissions,omitempty"`
	PrefersBorder *bool           `json:"prefersBorder,omitempty"`
}

// MCPAppResult is a tools/call result, for the view that asked for the call.
type MCPAppResult struct {
	Content    json.RawMessage `json:"content"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	IsError    bool            `json:"isError"`
}

// MCPAppHost is a runtime that can read a tool server's views and call its tools for them.
type MCPAppHost interface {
	MCPAppView(ctx context.Context, server, uri string) (*MCPAppView, error)
	MCPAppCall(ctx context.Context, server, tool string, arguments json.RawMessage) (*MCPAppResult, error)
}

func (s *Service) mcpAppHost(ctx context.Context, sessionID, server string) (MCPAppHost, error) {
	if strings.TrimSpace(server) == "" {
		return nil, errf("invalid", "which server?")
	}
	rt, err := s.liveRuntime(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	host, ok := rt.(MCPAppHost)
	if !ok {
		return nil, errf("unavailable", "this agent cannot show a tool's view from here")
	}
	return host, nil
}

// MCPAppView reads the view one of a session's tools names. Like Inspect, it starts the
// session's process if it is not running, and never replaces a running one.
func (s *Service) MCPAppView(ctx context.Context, sessionID, server, uri string) (*MCPAppView, error) {
	if !strings.HasPrefix(uri, "ui://") {
		return nil, errf("invalid", "not a view's address")
	}
	host, err := s.mcpAppHost(ctx, sessionID, server)
	if err != nil {
		return nil, err
	}
	v, err := host.MCPAppView(ctx, server, uri)
	if err != nil {
		return nil, errf("agent_error", "%v", err)
	}
	return v, nil
}

// CallMCPAppTool runs a tool of a view's own server for the view. The harness decides whether
// the view may: see claudecode's MCPAppCall.
func (s *Service) CallMCPAppTool(ctx context.Context, sessionID, server, tool string, arguments json.RawMessage) (*MCPAppResult, error) {
	if strings.TrimSpace(tool) == "" {
		return nil, errf("invalid", "which tool?")
	}
	host, err := s.mcpAppHost(ctx, sessionID, server)
	if err != nil {
		return nil, err
	}
	r, err := host.MCPAppCall(ctx, server, tool, arguments)
	if err != nil {
		return nil, errf("agent_error", "%v", err)
	}
	return r, nil
}
