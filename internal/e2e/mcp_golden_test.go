package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcpserver"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	"github.com/andyjmorgan/outpost/internal/server"
)

// goldenDuration is a run-dependent "in N minutes" phrase some answers carry.
var goldenDuration = regexp.MustCompile(`\b\d+(\.\d+)?(ms|s|m|h)\b`)

// goldenMCPSession is the id session_start gives a session.
var goldenMCPSession = regexp.MustCompile(`ses_mcp-[0-9a-f]+`)

// tool calls an MCP tool and records its arguments and everything it answered.
func (g *golden) tool(cs *mcp.ClientSession, label, name string, args any) *mcp.CallToolResult {
	g.t.Helper()
	res, err := cs.CallTool(g.r.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	req, _ := json.Marshal(args)
	norm := func(raw []byte) string {
		return goldenDuration.ReplaceAllString(goldenMCPSession.ReplaceAllString(g.normalize(raw), "<ses_mcp>"), "<d>")
	}
	// The server's icons ride along in _meta on every answer; the tool list has them once. A
	// text answer is JSON in a string: it is normalized before it is quoted.
	var fields map[string]json.RawMessage
	out, _ := json.Marshal(res)
	if json.Unmarshal(out, &fields) == nil {
		delete(fields, "_meta")
		var content []map[string]any
		if json.Unmarshal(fields["content"], &content) == nil {
			for _, c := range content {
				if text, ok := c["text"].(string); ok {
					c["text"] = norm([]byte(text))
				}
			}
			fields["content"], _ = json.Marshal(content)
		}
		out, _ = json.Marshal(fields)
	}
	if err != nil {
		out = []byte("error " + err.Error())
	}
	fmt.Fprintf(&g.out, "== %s (%s)\n-> %s\n<- %s\n", name, label, norm(req), norm(out))
	return res
}

// TestMCPGolden drives every tool of the Outpost MCP service against a real host and compares the
// tool list and what each tool answered with testdata/mcp.golden.
func TestMCPGolden(t *testing.T) {
	needsUnixCLIs(t)
	goldenBin(t)
	for _, name := range []string{"opencode", "pi"} {
		cli, err := filepath.Abs("../host/harness/" + name + "/testdata/fakecli/" + name)
		must(t, err)
		must(t, os.Symlink(cli, filepath.Join(fakeBin, name)))
	}
	var relay *conn.Client
	r := start(t, func(_ *agent.Agent, c *conn.Client, srv *server.Server) {
		srv.Features = server.Features{server.FeatureOpenCode: true, server.FeaturePi: true}
		sealer, err := server.NewSealer(base64.StdEncoding.EncodeToString(make([]byte, 32)))
		must(t, err)
		srv.Devices.(*server.MemoryStore).Sealer = sealer
		relay = c
	})
	g := newGolden(t, r)
	browser := r.signIn()
	keys, err := mcpserver.NewKeys(make([]byte, 32))
	must(t, err)
	svc, err := mcpserver.New(r.ctx, mcpserver.Config{Audience: "outpost", PublicURL: "http://mcp.test", RequiredScope: "mcp:outpost", Outpost: r.url,
		WebURL: "https://outpost.test", Keys: keys, Version: "test", Verify: func(context.Context, string) (mcpserver.Identity, error) {
			return mcpserver.Identity{Subject: "alice", Client: "claude-dcr", Session: "sid", Name: "Alice", Scopes: []string{"openid", "mcp:outpost"},
				Expiry: time.Now().Add(time.Hour)}, nil
		}})
	must(t, err)
	hs := httptest.NewServer(svc.Handler())
	defer hs.Close()
	r.table.MCPURL = hs.URL + mcpserver.Path
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: hs.URL + mcpserver.Path, HTTPClient: &http.Client{Transport: bearer{"token"}}}, nil)
	must(t, err)
	defer cs.Close()

	tools, err := cs.ListTools(r.ctx, nil)
	must(t, err)
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool)
		fmt.Fprintf(&g.out, "== tool %s\n%s\n", tool.Name, g.normalize(raw))
	}

	// MCP on with steering, in Preferences and on the machine.
	req, _ := http.NewRequestWithContext(r.ctx, http.MethodPut, r.url+"/api/v1/preferences", strings.NewReader(`{"mcp":true,"mcpSteer":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer web")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()
	must(t, b.Call(r.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: true, Steer: true}, nil))

	machine := map[string]any{"machine": r.hostID}
	g.tool(cs, "", "whoami", map[string]any{})
	g.tool(cs, "off", "usage_read", map[string]any{})
	g.tool(cs, "", "machines_list", map[string]any{})
	g.tool(cs, "none", "sessions_list", machine)
	g.tool(cs, "none", "folders_list", map[string]any{})
	g.tool(cs, "unknown machine", "sessions_list", map[string]any{"machine": "nope"})

	// A second harness uses the same named-agent, timer and delivery contract.
	oc := g.tool(cs, "OpenCode", "agent_create", mcptools.AgentCreateInput{Machine: r.hostID, Name: "OpenCode helper", Job: "Check", Harness: "opencode", Prompt: "Use the assigned test folder."})
	var helper mcptools.AgentCreated
	data, _ := json.Marshal(oc.StructuredContent)
	must(t, json.Unmarshal(data, &helper))
	if helper.SessionID == "" {
		t.Fatal("OpenCode agent_create returned no session")
	}
	g.tool(cs, "OpenCode", "agent_schedule", map[string]any{"machine": r.hostID, "session": helper.SessionID, "action": "set", "schedule": map[string]any{"kind": "daily", "time": "09:30", "zone": "UTC", "task": "Check."}})
	g.tool(cs, "OpenCode", "agent_wake", map[string]any{"machine": r.hostID, "session": helper.SessionID, "at": "2099-01-02T03:04:05Z", "message": "Review the update."})

	// And so does Pi.
	pc := g.tool(cs, "Pi", "agent_create", mcptools.AgentCreateInput{Machine: r.hostID, Name: "Pi helper", Job: "Check", Harness: "pi", Prompt: "Use the assigned test folder."})
	var piHelper mcptools.AgentCreated
	data, _ = json.Marshal(pc.StructuredContent)
	must(t, json.Unmarshal(data, &piHelper))
	if piHelper.SessionID == "" {
		t.Fatal("Pi agent_create returned no session")
	}
	g.tool(cs, "Pi", "agent_schedule", map[string]any{"machine": r.hostID, "session": piHelper.SessionID, "action": "set", "schedule": map[string]any{"kind": "daily", "time": "09:30", "zone": "UTC", "task": "Check."}})
	g.tool(cs, "Pi", "agent_wake", map[string]any{"machine": r.hostID, "session": piHelper.SessionID, "at": "2099-01-02T03:04:05Z", "message": "Review the update."})

	// A named agent, its schedule and its wake.
	created := g.tool(cs, "", "agent_create", mcptools.AgentCreateInput{Machine: r.hostID, Name: "Navi", Job: "Releases", Harness: "claude", Prompt: "Coordinate."})
	var agent mcptools.AgentCreated
	raw, _ := json.Marshal(created.StructuredContent)
	must(t, json.Unmarshal(raw, &agent))
	named := map[string]any{"machine": r.hostID, "session": agent.SessionID}
	g.tool(cs, "named agent", "session_read", named)
	g.tool(cs, "named agent", "session_complete", named)
	g.tool(cs, "get", "agent_schedule", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "get"})
	g.tool(cs, "daily", "agent_schedule", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "set",
		"schedule": map[string]any{"kind": "daily", "time": "09:30", "zone": "Europe/Dublin", "task": "Check."}})
	g.tool(cs, "cancel", "agent_schedule", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "cancel"})
	g.tool(cs, "bad", "agent_schedule", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "nope"})
	g.tool(cs, "set", "agent_wake", map[string]any{"machine": r.hostID, "session": agent.SessionID, "at": "2099-01-02T03:04:05+01:00"})
	g.tool(cs, "cancel", "agent_wake", map[string]any{"machine": r.hostID, "session": agent.SessionID, "cancel": true})
	got := g.tool(cs, "get", "agent_profile", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "get"})
	var profile mcptools.AgentProfileResult
	raw, _ = json.Marshal(got.StructuredContent)
	must(t, json.Unmarshal(raw, &profile))
	g.tool(cs, "set", "agent_profile", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "set", "prompt": "Coordinate releases.", "revision": profile.Revision})
	g.tool(cs, "stale", "agent_profile", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "set", "prompt": "Stale.", "revision": profile.Revision})
	g.tool(cs, "bad", "agent_profile", map[string]any{"machine": r.hostID, "session": agent.SessionID, "action": "set", "prompt": "No revision."})

	// A Claude session that waits on an approval, is answered, and finishes.
	work := filepath.Join(r.home, "work")
	// What session_start answers depends on how far the session got in its first moments, so it
	// is not recorded; the session is found by its name.
	_, _ = cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "session_start", Arguments: mcptools.SessionStartInput{
		Machine: r.hostID, Agent: "claude", Folder: work, Prompt: "hello", Name: "Golden"}})
	var id string
	read := func(what string, ok func(*mcp.CallToolResult, error) bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			if id == "" {
				list, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "sessions_list", Arguments: machine})
				must(t, err)
				var ss mcptools.Sessions
				raw, _ := json.Marshal(list.StructuredContent)
				must(t, json.Unmarshal(raw, &ss))
				for _, row := range ss.Sessions {
					if row.Title == "Golden" {
						id = row.ID
					}
				}
			}
			if id != "" {
				res, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "session_read", Arguments: map[string]any{"machine": r.hostID, "session": id}})
				if ok(res, err) {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("the session never got to %s", what)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The command approval, with the options it offers.
	read("waiting", func(res *mcp.CallToolResult, err error) bool {
		if err != nil {
			return false
		}
		var s mcptools.SessionRead
		raw, _ := json.Marshal(res.StructuredContent)
		return json.Unmarshal(raw, &s) == nil && s.WaitingOn != nil
	})
	session := map[string]any{"machine": r.hostID, "session": id}
	g.tool(cs, "waiting", "session_read", session)
	g.tool(cs, "waiting", "sessions_list", machine)
	g.tool(cs, "a later request", "session_answer", map[string]any{"machine": r.hostID, "session": id, "request": "req_nope", "decision": "accept"})
	// The request to answer, as a subscriber sees it.
	var snap struct {
		Snapshot struct{ Requests []struct{ ID string } }
	}
	must(t, b.Call(r.ctx, wire.MethodSessionSubscribe, map[string]any{"sessionId": id}, &snap))
	answer := map[string]any{"machine": r.hostID, "session": id, "request": snap.Snapshot.Requests[0].ID, "decision": "accept"}
	_, _ = cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "session_answer", Arguments: answer})
	read("the end of its turn", func(res *mcp.CallToolResult, err error) bool {
		if err != nil {
			return false
		}
		var s mcptools.SessionRead
		raw, _ := json.Marshal(res.StructuredContent)
		return json.Unmarshal(raw, &s) == nil && s.Session.Status == "idle" && s.WaitingOn == nil
	})
	g.tool(cs, "idle", "session_read", session)
	g.tool(cs, "two messages", "session_read", map[string]any{"machine": r.hostID, "session": id, "messages": 2})
	g.tool(cs, "answered already", "session_answer", answer)
	g.tool(cs, "with sessions", "folders_list", machine)

	// Groups on Activity: off until the account's Labs switch is on. A named agent's chat is
	// refused; the session is put in a group, the group renamed, and the session taken out.
	g.tool(cs, "off", "groups_list", map[string]any{})
	req, _ = http.NewRequestWithContext(r.ctx, http.MethodPut, r.url+"/api/v1/features/options/"+server.FeatureActivityGroups, strings.NewReader(`{"on":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer web")
	resp, err = http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	made := g.tool(cs, "", "group_create", mcptools.GroupCreateInput{Name: "Releases"})
	var group mcptools.Group
	raw, _ = json.Marshal(made.StructuredContent)
	must(t, json.Unmarshal(raw, &group))
	g.tool(cs, "named agent", "session_group", mcptools.SessionGroupInput{Machine: r.hostID, Session: agent.SessionID, Group: group.ID})
	g.tool(cs, "", "session_group", mcptools.SessionGroupInput{Machine: r.hostID, Session: id, Group: group.ID})
	g.tool(cs, "", "group_rename", mcptools.GroupRenameInput{ID: group.ID, Name: "Shipping"})
	g.tool(cs, "", "groups_list", map[string]any{})
	// The machine's own connection (local MCP's way) reaches the same groups.
	listed, err := relay.Groups(r.ctx, wire.MethodGroupsList, wire.GroupsListParams{})
	must(t, err)
	if !strings.Contains(string(listed), `"name":"Shipping"`) || !strings.Contains(string(listed), `"sessionId":"`+id+`"`) {
		t.Fatalf("groups over the machine's socket: %s", listed)
	}
	g.tool(cs, "out", "session_group", mcptools.SessionGroupInput{Machine: r.hostID, Session: id})
	req, _ = http.NewRequestWithContext(r.ctx, http.MethodPut, r.url+"/api/v1/features/options/"+server.FeatureMCPUsage, strings.NewReader(`{"on":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer web")
	resp, err = http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	g.tool(cs, "claude", "usage_read", map[string]any{"machine": r.hostID, "harness": "claude"})
	g.tool(cs, "", "session_complete", session)
	g.tool(cs, "archived", "sessions_list", map[string]any{"machine": r.hostID, "archived": true})
	g.tool(cs, "unknown session", "session_read", map[string]any{"machine": r.hostID, "session": "ses_nope"})
	// The receipt can race the first tool call. Read back the committed message
	// independently of the turn's progress and verify its sender attribution.
	for harness, sid := range map[string]string{"opencode": helper.SessionID, "pi": piHelper.SessionID} {
		note := mcptools.SessionSendInput{Machine: r.hostID, Session: sid, From: "Build monitor", Text: "Check the build."}
		receipt, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "session_send", Arguments: note})
		must(t, err)
		if receipt.IsError {
			t.Fatalf("%s delivery: %+v", harness, receipt.Content)
		}
		history, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "session_read", Arguments: mcptools.SessionReadInput{Machine: r.hostID, Session: sid}})
		must(t, err)
		var delivered mcptools.SessionRead
		raw, err = json.Marshal(history.StructuredContent)
		must(t, err)
		must(t, json.Unmarshal(raw, &delivered))
		found := false
		for _, entry := range delivered.Entries {
			if entry.Kind == "user" && entry.Text == `<agent-message from="Build monitor" source="mcp">
Check the build.
</agent-message>` {
				found = true
			}
		}
		if delivered.Session.Harness != harness || !found {
			t.Fatalf("%s did not receive the attributed message: %+v", harness, delivered)
		}
	}
	g.check("mcp.golden")
}
