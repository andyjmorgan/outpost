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
