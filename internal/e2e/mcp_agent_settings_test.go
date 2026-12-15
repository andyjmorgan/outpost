//go:build unix

package e2e

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	"github.com/andyjmorgan/outpost/internal/server"
)

// Both transports reach the same host checks, including agents made earlier by the owner.
// All profiles, sockets and harnesses here belong to disposable test machines.
func TestMCPAgentFolderAndModel(t *testing.T) {
	goldenBin(t)
	for _, transport := range []string{"hosted", "local"} {
		t.Run(transport, func(t *testing.T) {
			var host *agent.Agent
			var migration atomic.Bool
			f := newMCPFixture(t, func(a *agent.Agent, _ *conn.Client, _ *server.Server) {
				host = a
				a.Sessions2.AgentMigration = migration.Load
			})
			f.prefs(t, `{"mcp":true,"mcpSteer":true}`)
			f.apply(t, true)
			cs := f.cs
			if transport == "local" {
				cs = agentSettingsLocalClient(t, host, f.hostID)
			}
			read := func(id string) mcptools.AgentProfileResult {
				return callTool[mcptools.AgentProfileResult](t, f.ctx, cs, "agent_profile", mcptools.AgentProfileInput{Machine: f.hostID, Session: id, Action: "get"})
			}
			set := func(id, revision string, folder, model, prompt *string) mcptools.AgentProfileInput {
				return mcptools.AgentProfileInput{Machine: f.hostID, Session: id, Action: "set", Revision: revision, Folder: folder, Model: model, Prompt: prompt}
			}
			create := mcptools.AgentCreateInput{Machine: f.hostID, Name: "New", Job: "Test", Harness: "claude", Prompt: "  Keep this prompt.\n", Permissions: "ask", Model: wire.Ptr("model-a")}
			// Models work with Agent migration off. Explicit folders, including a reset, do not.
			a := callTool[mcptools.AgentCreated](t, f.ctx, cs, "agent_create", create)
			p := read(a.SessionID)
			if p.Folder != "" || p.Model != "model-a" || p.Mode != "ask" {
				t.Fatalf("model without migration: %+v", p)
			}
			for _, folder := range []string{"", filepath.Join(f.home, "work")} {
				in := create
				in.RequestKey, in.Folder = "off", &folder
				if msg := toolError(t, f.ctx, cs, "agent_create", in); !strings.Contains(msg, "turn on Agent migration") {
					t.Fatalf("create with migration off: %s", msg)
				}
				if msg := toolError(t, f.ctx, cs, "agent_profile", set(a.SessionID, p.Revision, &folder, nil, nil)); !strings.Contains(msg, "turn on Agent migration") {
					t.Fatalf("set with migration off: %s", msg)
				}
			}
			migration.Store(true)
			work := filepath.Join(f.home, "work")
			create.RequestKey, create.Folder = "in-work", &work
			created := callTool[mcptools.AgentCreated](t, f.ctx, cs, "agent_create", create)
			p = read(created.SessionID)
			if p.Folder != work || p.Model != "model-a" {
				t.Fatalf("created settings: %+v", p)
			}
			// A retry cannot reconfigure an existing agent, even with other requested settings.
			create.Folder, create.Model = wire.Ptr(""), wire.Ptr("model-b")
			if retry := callTool[mcptools.AgentCreated](t, f.ctx, cs, "agent_create", create); retry != created || read(created.SessionID).AgentProfile != p.AgentProfile {
				t.Fatal("creation retry changed the agent")
			}
			// An existing owner-created profile is editable through either MCP transport.
			id := "agent_owner"
			must(t, f.browser.Call(f.ctx, wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &id, Name: wire.Ptr("Owner's agent"), Job: wire.Ptr("Review"),
				Harness: wire.Ptr(wire.HarnessClaude), Mode: wire.Ptr(wire.SessionModeAsk), Plan: wire.Ptr(true), Model: wire.Ptr("old-model"),
				IconURL: wire.Ptr("https://example.test/icon.svg"), IconColor: wire.Ptr("#80aaff"), Prompt: "  Exact standing prompt.\n"}, nil))
			before := f.stored(t, id)
			p = read(id)
			changed := callTool[mcptools.AgentProfileResult](t, f.ctx, cs, "agent_profile", set(id, p.Revision, &work, wire.Ptr("model-b"), nil))
			if changed.Folder != work || changed.Model != "model-b" || changed.Prompt != p.Prompt || changed.Revision == p.Revision || changed.Mode != p.Mode || changed.Plan != p.Plan {
				t.Fatalf("existing profile edit: %+v after %+v", changed, p)
			}
			after := f.stored(t, id)
			if wire.Val(after.IconColor, "") != wire.Val(before.IconColor, "") || changed.Job != p.Job || changed.IconURL != p.IconURL || changed.Harness != p.Harness || changed.Name != p.Name {
				t.Fatal("unrelated profile fields changed")
			}
			var actual wire.SessionRecent
			must(t, f.browser.Call(f.ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: id}, &actual))
			if actual.Session.Cwd != work || wire.Val(actual.Session.Model, "") != "model-b" {
				t.Fatalf("settings did not reach the permanent session: %+v", actual.Session)
			}
			if msg := toolError(t, f.ctx, cs, "agent_profile", set(id, p.Revision, wire.Ptr(""), wire.Ptr("stale"), nil)); !strings.Contains(msg, "changed since you read it") {
				t.Fatalf("stale settings: %s", msg)
			}
			// Omission preserves both settings; explicit clears reset only the named field.
			p = callTool[mcptools.AgentProfileResult](t, f.ctx, cs, "agent_profile", set(id, changed.Revision, nil, nil, wire.Ptr("New prompt.")))
			if p.Folder != work || p.Model != "model-b" {
				t.Fatalf("omitted settings: %+v", p)
			}
			p = callTool[mcptools.AgentProfileResult](t, f.ctx, cs, "agent_profile", set(id, p.Revision, nil, wire.Ptr(""), nil))
			if p.Model != "" || p.Folder != work || p.Prompt != "New prompt." {
				t.Fatalf("model reset: %+v", p)
			}
			p = callTool[mcptools.AgentProfileResult](t, f.ctx, cs, "agent_profile", set(id, p.Revision, wire.Ptr(""), nil, nil))
			if p.Folder != f.home || p.Model != "" {
				t.Fatalf("folder reset: %+v", p)
			}
			// Host path validation still applies to create and update. Rejected edits are atomic.
			file := filepath.Join(f.home, "file")
			must(t, os.WriteFile(file, []byte("test"), 0600))
			for _, bad := range []string{"relative", filepath.Join(f.home, "missing"), filepath.Join(f.home, ".config", "outpost-host"), file} {
				in := create
				in.RequestKey, in.Folder = "bad", &bad
				toolError(t, f.ctx, cs, "agent_create", in)
				toolError(t, f.ctx, cs, "agent_profile", set(id, p.Revision, &bad, wire.Ptr("must-not-save"), wire.Ptr("Must not save.")))
				if got := read(id); got.AgentProfile != p.AgentProfile {
					t.Fatalf("refused edit changed profile: %+v", got)
				}
			}
			// A running/waiting turn prevents moving folders; report that, not a stale revision.
			must(t, f.browser.Call(f.ctx, wire.MethodCommand, map[string]any{"id": "start-agent", "op": "turn.send", "sessionId": created.SessionID, "args": map[string]string{"text": "hello"}}, nil))
			waitFor(t, "agent to wait for approval", func() bool {
				var state wire.SessionRecent
				must(t, f.browser.Call(f.ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: created.SessionID}, &state))
				return state.Session.PendingRequest != nil
			})
			busy := read(created.SessionID)
			if msg := toolError(t, f.ctx, cs, "agent_profile", set(created.SessionID, busy.Revision, wire.Ptr(""), nil, nil)); !strings.Contains(msg, "wait for the agent") {
				t.Fatalf("moving a busy agent: %s", msg)
			}
			if got := read(created.SessionID); got.AgentProfile != busy.AgentProfile {
				t.Fatal("busy edit changed profile")
			}
			// The hosted account gate still requires steering, even for model-only changes.
			if transport == "hosted" {
				f.prefs(t, `{"mcpSteer":false}`)
				f.apply(t, false)
				if msg := toolError(t, f.ctx, cs, "agent_profile", set(id, p.Revision, nil, wire.Ptr("denied"), nil)); !strings.Contains(msg, "read-only") {
					t.Fatalf("view-only edit: %s", msg)
				}
			}
		})
	}
}

func agentSettingsLocalClient(t *testing.T, host *agent.Agent, device string) *mcp.ClientSession {
	t.Helper()
	// Keep the Unix socket path below the platform limit.
	dir, err := os.MkdirTemp("", "agent-mcp-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "mcp.sock")
	local := &localmcp.Server{Router: host.Router, Hello: host.Hello, DeviceID: device, Spawns: host.OpenURL}
	host.OpenURL.Bind(host.OpenURL.Mint(localmcp.SessionHint+"test-caller"), os.Getpid())
	must(t, local.Listen(path))
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go local.Serve(ctx)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		_ = localmcp.Bridge(path, inR, outW)
		outW.Close()
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-harness"}, nil).Connect(ctx, &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	must(t, err)
	t.Cleanup(func() { cs.Close() })
	return cs
}
