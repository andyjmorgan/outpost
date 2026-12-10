package mcptools

import "testing"

// Grok is an agent only where it is switched on; the other three always are.
func TestGrokNeedsItsSwitch(t *testing.T) {
	for _, name := range []string{"claude", "codex", "antigravity"} {
		if err := (Access{}).harness(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (Access{}).harness("grok"); err != ErrGrokOff {
		t.Errorf("grok with the switch off: %v", err)
	}
	if err := (Access{Grok: true}).harness("grok"); err != nil {
		t.Errorf("grok with the switch on: %v", err)
	}
	if err := (Access{Grok: true}).harness("gemini"); err == nil || err == ErrGrokOff {
		t.Errorf("an agent that does not exist: %v", err)
	}
}
