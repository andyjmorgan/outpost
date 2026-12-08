package mcptools

import "testing"

// A new named agent starts in the saved default when it is a mode this knows, otherwise Ask.
func TestAgentModeFollowsTheSavedDefault(t *testing.T) {
	for _, c := range []struct {
		a    Access
		want string
	}{
		{Access{}, "ask"},
		{Access{DefaultMode: "ask"}, "ask"},
		{Access{DefaultMode: "accept-edits"}, "accept-edits"},
		{Access{DefaultMode: "auto"}, "auto"},
		{Access{DefaultMode: "full-access"}, "full-access"},
		{Access{DefaultMode: "everything"}, "ask"},
		{Access{DefaultMode: "Full-Access"}, "ask"},
	} {
		if got := c.a.AgentMode(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.a, got, c.want)
		}
	}
}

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
