package mcptools

import "testing"

// A saved default is a preference, never a grant: full access needs the account's grant, and
// anything else unknown is Ask.
func TestAgentModeFollowsTheSavedDefaultWithinTheGrant(t *testing.T) {
	for _, c := range []struct {
		a    Access
		want string
	}{
		{Access{}, "ask"},
		{Access{DefaultMode: "ask"}, "ask"},
		{Access{DefaultMode: "accept-edits"}, "accept-edits"},
		{Access{DefaultMode: "auto"}, "auto"},
		{Access{DefaultMode: "full-access"}, "ask"},
		{Access{DefaultMode: "full-access", FullAccess: true}, "full-access"},
		{Access{DefaultMode: "everything", FullAccess: true}, "ask"},
		{Access{DefaultMode: "Full-Access", FullAccess: true}, "ask"},
		{Access{FullAccess: true}, "ask"},
	} {
		if got := c.a.AgentMode(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.a, got, c.want)
		}
	}
}
