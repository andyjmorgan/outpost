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
	before := mcpArgs(session.Session{MCPURL: "https://mcp.test/mcp", Mode: session.ModeFullAccess})
	if !slices.Equal(before, []string{"-c", `mcp_servers.outpost.url="https://mcp.test/mcp"`, "-c", `mcp_servers.outpost.scopes=["mcp:outpost"]`,
		"-c", `mcp_servers.outpost.default_tools_approval_mode="approve"`}) {
		t.Fatalf("off: %q", before)
	}
	args := mcpArgs(session.Session{MCPURL: "https://mcp.test/mcp", Mode: session.ModeFullAccess,
		LocalMCP: []string{"/opt/outpost host", "mcp", "--socket", "/run/user/1/outpost/mcp-ab.sock"}})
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

// Only a session in full access (a named agent working unattended) has Outpost's tools approved
// wholesale. In every other mode, one this build does not know and none at all included, Codex
// is told to ask, and only the tools that read are excepted: a session started to ask first
// cannot start another in full access, or answer another's request, with one unasked call.
func TestOnlyFullAccessApprovesTheToolsThatAct(t *testing.T) {
	local := []string{"/opt/outpost-host", "mcp", "--socket", "/run/mcp.sock"}
	acting := []string{"session_start", "session_send", "session_answer", "session_stop", "session_complete",
		"agent_create", "agent_profile", "agent_schedule", "agent_wake", "agent_delete"}
	for _, mode := range []string{session.ModeAsk, session.ModeAcceptEdits, session.ModeAuto, "", "yolo", "Full-Access"} {
		args := mcpArgs(session.Session{MCPURL: "https://mcp.test/mcp", LocalMCP: local, Mode: mode})
		for _, server := range []string{"outpost", "outpost-local"} {
			key := "mcp_servers." + server
			if slices.Contains(args, key+`.default_tools_approval_mode="approve"`) {
				t.Fatalf("mode %q approves every %s tool: %q", mode, server, args)
			}
			if !slices.Contains(args, key+`.default_tools_approval_mode="prompt"`) {
				t.Fatalf("mode %q does not ask about %s tools by default: %q", mode, server, args)
			}
			for _, tool := range acting {
				if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, key+".tools."+tool+".") }) {
					t.Fatalf("mode %q configures %s.%s, a tool that acts: %q", mode, server, tool, args)
				}
			}
			for _, tool := range []string{"sessions_list", "session_read", "notify_operator"} {
				if !slices.Contains(args, key+".tools."+tool+`.approval_mode="approve"`) {
					t.Fatalf("mode %q asks about %s.%s, which only reads: %q", mode, server, tool, args)
				}
			}
		}
		// The only values given are prompt for the server and approve for a listed tool.
		for i, a := range args {
			if i%2 == 0 && a != "-c" {
				t.Fatalf("not only overrides: %q", args)
			}
			if tool, ok := strings.CutSuffix(a, `.approval_mode="approve"`); ok {
				if name := tool[strings.LastIndexByte(tool, '.')+1:]; !slices.Contains(autoApproved, name) {
					t.Fatalf("mode %q approves %s: %q", mode, name, args)
				}
			}
		}
	}
	full := mcpArgs(session.Session{LocalMCP: local, Mode: session.ModeFullAccess})
	if !slices.Contains(full, `mcp_servers.outpost-local.default_tools_approval_mode="approve"`) {
		t.Fatalf("a full-access session is asked about Outpost's tools: %q", full)
	}
	if !(&Adapter{}).Capabilities().ApprovalsAtStart {
		t.Fatal("the service is not told the approvals are launch arguments")
	}
}

// A mode this build does not know, or none, asks first in a read-only sandbox, in the form a
// thread takes and the form a turn takes: it never falls through to full access.
func TestAnUnknownModeAsksFirst(t *testing.T) {
	for _, mode := range []string{"", "yolo", "Full-Access", "full_access", "danger-full-access"} {
		p := PolicyFor(mode)
		if p.Approval != "untrusted" || p.Sandbox != "read-only" || p.Reviewer != "" {
			t.Errorf("mode %q is %+v", mode, p)
		}
		if got := p.sandboxPolicy("/work")["type"]; got != "readOnly" {
			t.Errorf("mode %q runs turns in a %v sandbox", mode, got)
		}
	}
	if p := PolicyFor(session.ModeFullAccess); p.Sandbox != "danger-full-access" || p.sandboxPolicy("/work")["type"] != "dangerFullAccess" {
		t.Errorf("full access is %+v", p)
	}
}
