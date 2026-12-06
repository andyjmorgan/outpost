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
