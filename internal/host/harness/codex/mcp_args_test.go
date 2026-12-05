package codex

import (
	"slices"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A named agent gets outpost-local beside the user's own servers (only -c overrides, nothing
// that replaces their config.toml); with it off, the arguments are as before.
func TestCodexGetsTheOnDeviceServerBesideTheUsers(t *testing.T) {
	before := mcpArgs(session.Session{MCPURL: "https://mcp.test/mcp"})
	if !slices.Equal(before, []string{"-c", `mcp_servers.outpost.url="https://mcp.test/mcp"`, "-c", `mcp_servers.outpost.scopes=["mcp:outpost"]`,
		"-c", `mcp_servers.outpost.default_tools_approval_mode="approve"`}) {
		t.Fatalf("off: %q", before)
	}
	args := mcpArgs(session.Session{MCPURL: "https://mcp.test/mcp", LocalMCP: []string{"/opt/outpost host", "mcp", "--socket", "/run/user/1/outpost/mcp-ab.sock"}})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		`mcp_servers.outpost.url="https://mcp.test/mcp"`,
		`mcp_servers.outpost-local.command="/opt/outpost host"`,
		`mcp_servers.outpost-local.args=["mcp","--socket","/run/user/1/outpost/mcp-ab.sock"]`,
		`mcp_servers.outpost-local.default_tools_approval_mode="approve"`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %q", want, args)
		}
	}
	for i, a := range args {
		if i%2 == 0 && a != "-c" {
			t.Fatalf("not only overrides: %q", args)
		}
	}
	if len(mcpArgs(session.Session{})) != 0 {
		t.Fatal("a session with no Outpost servers got MCP arguments")
	}
}
