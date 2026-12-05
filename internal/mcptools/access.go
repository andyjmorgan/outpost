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
	Steer   bool `json:"steer"`
	// FullAccess: the account lets MCP start sessions in full-access mode (Danger zone).
	FullAccess bool `json:"fullAccess"`
	// DefaultMode is the Default permissions the person saved in Preferences, or empty when
	// they saved none. It is a preference, not a grant: FullAccess still decides full access.
	DefaultMode string `json:"defaultMode,omitempty"`
}

// AgentMode is the permission mode agent_create gives a new named agent: the saved default when
// it is a known mode this access allows, otherwise Ask.
func (a Access) AgentMode() string {
	switch a.DefaultMode {
	case "accept-edits", "auto":
		return a.DefaultMode
	case "full-access":
		if a.FullAccess {
			return a.DefaultMode
		}
	}
	return "ask"
}

// The plain answers a tool gives when the account's setting does not allow it.
var (
	ErrMCPOff       = errors.New("Outpost MCP is turned off for this account. Turn on Allow MCP in the Outpost web app, under Preferences → Outpost MCP.")
	ErrNoFullAccess = errors.New("Outpost MCP cannot start full-access sessions for this account. Start it with ask, accept-edits or auto instead, " +
		"or ask the user to turn on Allow full access under Danger zone in Outpost Preferences.")
	ErrReadOnly = errors.New("Outpost MCP is read-only for this account, so it cannot start, message, answer or stop sessions, or create, wake or edit agents. Turn on Allow steering in the Outpost web app, under Preferences → Outpost MCP.")
)

// gate refuses a tool the account's setting does not allow, in words a person can act on, and
// otherwise answers the setting.
func (s *Tools) gate(ctx context.Context, u Caller, steer bool) (Access, error) {
	return s.Gate(ctx, u, steer)
}

// Gate is gate, for a backend's own checks and tests.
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

// noFullAccessOn is a machine that holds the key without full access: it was allowed only after
// the machine last took the setting, or the machine's Outpost predates it.
func noFullAccessOn(h relayHost) error {
	return Linked(AnchorFullAccess, fmt.Errorf("Outpost MCP cannot start full-access sessions on %s yet: it has not taken the Allow full access setting. "+
		"Open Preferences in the Outpost web app while it is online, and update Outpost there if it says so.", h.Name))
}

// readOnlyOn is a machine that still holds the key read-only: steering was allowed only after
// it last took the setting.
func readOnlyOn(h relayHost) error {
	return Linked(AnchorMCP, fmt.Errorf("Outpost MCP is read-only on %s: it has not taken the steering setting yet. Open Preferences in the Outpost web app while it is online.", h.Name))
}
