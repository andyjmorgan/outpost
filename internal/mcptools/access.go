package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Access is the account's Outpost MCP setting, from Preferences.
type Access struct {
	Enabled bool `json:"enabled"`
	// Steer lets MCP start, message, answer and stop sessions, full access included: it is as
	// much as a shell on the machine.
	Steer bool `json:"steer"`
	// Optional harnesses the MCP tools may offer for new work.
	Grok     bool `json:"grok,omitempty"`
	OpenCode bool `json:"opencode,omitempty"`
	Pi       bool `json:"pi,omitempty"`
	// Inbox is the account's Inbox switch: the question tools answer only while it is on.
	Inbox bool `json:"inbox,omitempty"`
	// MCPUsage is ignored. An MCP service from before the switch was removed still reads it and
	// treats a missing field as off, so answers still send it.
	MCPUsage bool `json:"mcp_usage,omitempty"`
}

// ErrGrokOff is the answer to a request for Grok where it is not switched on.
var ErrGrokOff = errors.New("Grok is not turned on for this Outpost yet. Use claude, codex or antigravity.")

// harness checks the name of a coding agent a tool was given.
func (a Access) harness(name string) error {
	switch name {
	case "claude", "codex", "antigravity":
		return nil
	case "opencode":
		if !a.OpenCode {
			return errors.New("OpenCode is not turned on for this Outpost yet. Use claude, codex or antigravity.")
		}
		return nil
	case "pi":
		if !a.Pi {
			return errors.New("Pi is not turned on for this Outpost yet. Use claude, codex or antigravity.")
		}
		return nil
	case "grok":
		if a.Grok {
			return nil
		}
		return ErrGrokOff
	}
	return errors.New("the agent is claude, codex, antigravity, grok, opencode or pi")
}

// The plain answers a tool gives when the account's setting does not allow it.
var (
	ErrMCPOff   = errors.New("Outpost MCP is turned off for this account. Turn on Allow MCP in the Outpost web app, under Preferences → Outpost MCP.")
	ErrReadOnly = errors.New("Outpost MCP is read-only for this account, so it cannot start, message, answer or stop sessions, or create, wake or edit agents. Turn on Allow steering in the Outpost web app, under Preferences → Outpost MCP.")
)

// Gate refuses a tool the account's setting does not allow, in words a person can act on, and
// otherwise answers the setting.
func (s *Tools) Gate(ctx context.Context, u Caller, steer bool) (Access, error) {
	a, err := s.access(ctx, u)
	switch {
	case err != nil:
		return a, err
	case !a.Enabled:
		return a, ErrMCPOff
	case steer && !a.Steer:
		return a, ErrReadOnly
	}
	return a, nil
}

// needsSteer reports a machine refusing a call for want of the steer scope.
func needsSteer(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"steer" scope`)
}

// needsTerminal reports a machine refusing a full-access session for want of the terminal scope.
func needsTerminal(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == 403 && strings.Contains(rpcErr.Message, "terminal scope")
}

// agentsTooOld reports a machine whose Outpost is too old for a named-agent call: it does not
// know the method, or refuses it to this key by scope.
func agentsTooOld(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && (rpcErr.Code == wire.CodeMethodNotFound || (rpcErr.Code == peer.CodeForbidden &&
		(strings.Contains(rpcErr.Message, `"admin" scope`) || strings.Contains(rpcErr.Message, "may only reach sessions"))))
}

// noFullAccessOn is a machine that lets the key steer but not start full-access sessions: its
// Outpost is from when full access was a setting of its own, and it never took that one.
func noFullAccessOn(h relayHost) error {
	return Linked(AnchorMCP, fmt.Errorf("Outpost MCP cannot start full-access sessions on %s: its Outpost is out of date. "+
		"Update Outpost there, then open Preferences in the Outpost web app while it is online.", h.Name))
}

// readOnlyOn is a machine that still holds the key read-only: steering was allowed only after
// it last took the setting.
func readOnlyOn(h relayHost) error {
	return Linked(AnchorMCP, fmt.Errorf("Outpost MCP is read-only on %s: it has not taken the steering setting yet. Open Preferences in the Outpost web app while it is online.", h.Name))
}
