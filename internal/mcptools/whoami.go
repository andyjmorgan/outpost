package mcptools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WhoAmI is whoami's answer.
type WhoAmI struct {
	Subject  string `json:"subject"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	Username string `json:"username,omitempty"`
	KeyID    string `json:"keyId" jsonschema:"the id machines list this service's key under"`
	// MCP and Steer are the account's Outpost MCP setting (Preferences).
	MCP        bool `json:"mcp" jsonschema:"the account allows Outpost MCP"`
	Steer      bool `json:"steer" jsonschema:"the account allows steering; otherwise sessions can only be read"`
	FullAccess bool `json:"fullAccess" jsonschema:"the account allows starting sessions in full-access mode"`
}

func (s *Tools) whoami(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, WhoAmI, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	key, err := s.b.KeyID(u)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	a, err := s.access(ctx, u)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	out := s.b.Identity(u)
	out.KeyID, out.MCP, out.Steer, out.FullAccess = key, a.Enabled, a.Steer, a.FullAccess
	return nil, out, nil
}
