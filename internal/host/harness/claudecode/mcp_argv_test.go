package claudecode

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func mcpConfig(t *testing.T, argv []string) map[string]map[string]any {
	t.Helper()
	if slices.Contains(argv, "--strict-mcp-config") {
		t.Fatal("--strict-mcp-config drops the user's own MCP servers")
	}
	i := slices.Index(argv, "--mcp-config")
	if i < 0 {
		return nil
	}
	var cfg struct{ MCPServers map[string]map[string]any }
	if err := json.Unmarshal([]byte(argv[i+1]), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MCPServers
}

// A named agent gets outpost-local added to the user's own servers (the CLI keeps those); with
// it off, the configuration is as before.
func TestClaudeGetsTheOnDeviceServerBesideTheUsers(t *testing.T) {
	s := session.Session{MCPURL: "https://mcp.test/mcp"}
	off := mcpConfig(t, Argv("claude", s, "", false, false))
	if len(off) != 1 || off["outpost"]["url"] != "https://mcp.test/mcp" {
		t.Fatalf("off: %+v", off)
	}
	s.LocalMCP = []string{"/opt/outpost-host", "mcp", "--socket", "/run/user/1/outpost/mcp-ab.sock"}
	on := mcpConfig(t, Argv("claude", s, "", false, false))
	local := on[LocalMCPName]
	if len(on) != 2 || on["outpost"] == nil || local["type"] != "stdio" || local["command"] != "/opt/outpost-host" {
		t.Fatalf("on: %+v", on)
	}
	if args, _ := json.Marshal(local["args"]); string(args) != `["mcp","--socket","/run/user/1/outpost/mcp-ab.sock"]` {
		t.Fatalf("args: %s", args)
	}
	if mcpConfig(t, Argv("claude", session.Session{}, "", false, false)) != nil {
		t.Fatal("a session with no Outpost servers got MCP arguments")
	}
}
