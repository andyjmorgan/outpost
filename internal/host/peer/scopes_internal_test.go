package peer

import (
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Methods that run what the caller likes need the terminal scope, not steer.
func TestRawCLIMethodsNeedTerminal(t *testing.T) {
	for _, m := range []string{wire.MethodClaudeSpawn, wire.MethodCodexAttach, wire.MethodCodexDetach} {
		if got := ScopeFor(m); got != ScopeTerminal {
			t.Errorf("%s needs %q; want %q", m, got, ScopeTerminal)
		}
	}
}

// Reaching a process needs the scope that opening one needs. Each opener is listed here with
// the methods that reach what it opened: if an opener ever drops below terminal, this fails
// until the process methods are scoped per kind.
func TestProcessMethodsNeedWhatOpeningNeeded(t *testing.T) {
	reach := []string{wire.MethodProcessStdin, wire.MethodProcessStdinClose, wire.MethodProcessResize,
		wire.MethodProcessKill, wire.MethodProcessReattach}
	for _, opener := range []string{wire.MethodProcessSpawn, wire.MethodTerminalOpen, wire.MethodClaudeSpawn} {
		for _, m := range reach {
			if ScopeFor(m) != ScopeFor(opener) || ScopeFor(m) != ScopeTerminal {
				t.Errorf("%s needs %q, but %s needs %q", m, ScopeFor(m), opener, ScopeFor(opener))
			}
		}
	}
}

// Updating a CLI changes the machine's installed software; checking for one is a read.
func TestToolsUpdateNeedsAdmin(t *testing.T) {
	if got := ScopeFor(wire.MethodToolsUpdate); got != ScopeAdmin {
		t.Errorf("tools.update needs %q; want admin", got)
	}
	if got := ScopeFor(wire.MethodToolsCheck); got != ScopeView {
		t.Errorf("tools.check needs %q; want view", got)
	}
}

func TestHostUpdateIsOwnerOnly(t *testing.T) {
	if ScopeFor(wire.MethodHostUpdate) != ScopeAdmin || GrantMethods[wire.MethodHostUpdate] ||
		SiblingAllows("steer", wire.MethodHostUpdate, "") {
		t.Fatal("host.update must be restricted to the owner's admin key")
	}
}

// The table guards calls a client makes. A notification only the agent sends is never one.
func TestScopeTableHoldsNoAgentNotifications(t *testing.T) {
	for _, m := range wire.Methods {
		if m.Notification && m.Direction == "agent" && Listed(m.Name) {
			t.Errorf("%s is a notification the agent sends, not a method a client calls", m.Name)
		}
	}
}
