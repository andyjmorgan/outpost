package mcptools

import (
	"context"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type profileBackend struct {
	Backend
	c *profileConn
}

func (b profileBackend) Caller(*mcp.CallToolRequest) (Caller, error) { return "caller", nil }
func (b profileBackend) Access(context.Context, Caller) (Access, error) {
	return Access{Enabled: true, Steer: true}, nil
}
func (b profileBackend) Hosts(context.Context, Caller) ([]Host, error) {
	return []Host{{ID: "machine", Name: "box", Online: true}}, nil
}
func (b profileBackend) Dial(context.Context, Caller, Host) (Conn, string, error) {
	return b.c, AccessGranted, nil
}

type profileConn struct {
	capabilities []string
	writes       int
	saved        wire.AgentProfile
	legacyMode   bool
}

func (c *profileConn) Close() {}
func (c *profileConn) Call(_ context.Context, method string, params, out any) error {
	switch method {
	case wire.MethodHostInfo:
		*out.(*wire.HostInfoResult) = wire.HostInfoResult{Host: &wire.HostHelloParams{Capabilities: c.capabilities}}
	case wire.MethodAgentsReadDefinition:
		*out.(*wire.AgentProfile) = wire.AgentProfile{Prompt: "Exact prompt.", Revision: wire.Ptr("rev")}
	case wire.MethodAgentsSaveProfile:
		c.writes++
		c.saved = params.(wire.AgentProfile)
	case wire.MethodAgentsCreate:
		if c.legacyMode && params.(map[string]string)["mode"] != "" {
			return wire.Errorf(wire.CodeBadParams, "agent run settings belong to the profile editor")
		}
		c.writes++
		*out.(*wire.Session) = wire.Session{ID: "agent", Mode: wire.SessionModeAsk}
	default:
		panic(method)
	}
	return nil
}

// Checking support before a write prevents both old rejections and silent ignored fields,
// including explicit clears. Prompt-only calls retain their compatibility path.
func TestAgentSettingsOnOldHosts(t *testing.T) {
	ctx, req := t.Context(), &mcp.CallToolRequest{}
	for _, caps := range [][]string{nil, {"agents.cwd"}} {
		c := &profileConn{capabilities: caps, legacyMode: true}
		s := New(profileBackend{c: c}, "", "", "")
		for _, field := range []string{"folder", "model"} {
			for _, value := range []string{"", "/work"} {
				create := AgentCreateInput{Machine: "machine", Name: "Navi", Job: "Test", Harness: "codex", Prompt: "Test."}
				edit := AgentProfileInput{Machine: "machine", Session: "agent", Action: "set", Revision: "rev", Prompt: wire.Ptr("New prompt.")}
				if field == "folder" {
					create.Folder, edit.Folder = &value, &value
				} else {
					create.Model, edit.Model = &value, &value
				}
				if _, _, err := s.agentCreate(ctx, req, create); err == nil || !strings.Contains(err.Error(), "update Outpost on box") {
					t.Fatalf("old create %s=%q: %v", field, value, err)
				}
				if _, _, err := s.agentProfile(ctx, req, edit); err == nil || !strings.Contains(err.Error(), "update Outpost on box") {
					t.Fatalf("old set %s=%q: %v", field, value, err)
				}
			}
		}
		if c.writes != 0 {
			t.Fatal("an old host received a settings write")
		}
		_, _, err := s.agentProfile(ctx, req, AgentProfileInput{Machine: "machine", Session: "agent", Action: "set", Revision: "rev", Prompt: wire.Ptr("New prompt.")})
		if err != nil || c.writes != 1 || c.saved.Cwd != nil || c.saved.Model != nil {
			t.Fatalf("old prompt-only set: %+v %v", c.saved, err)
		}
		_, got, err := s.agentCreate(ctx, req, AgentCreateInput{Machine: "machine", Name: "Navi", Job: "Test", Harness: "codex", Prompt: "Test."})
		if err != nil || c.writes != 2 || got.Permissions != "ask" || got.Note == "" {
			t.Fatalf("old create fallback: %+v %v", got, err)
		}
	}
}

func TestAgentSettingsSaveKeepsTheCallersRevision(t *testing.T) {
	c := &profileConn{capabilities: []string{"agents.profileSettings"}}
	s := New(profileBackend{c: c}, "", "", "")
	_, _, err := s.agentProfile(t.Context(), &mcp.CallToolRequest{}, AgentProfileInput{Machine: "machine", Session: "agent", Action: "set", Revision: "older-revision", Model: wire.Ptr("")})
	if err != nil || wire.Val(c.saved.Revision, "") != "older-revision" || c.saved.Prompt != "Exact prompt." || c.saved.Cwd != nil || c.saved.Model == nil || *c.saved.Model != "" {
		t.Fatalf("settings-only save: %+v %v", c.saved, err)
	}
}
