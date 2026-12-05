package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcpserver"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// mcpFixture is a throwaway account, machine and Outpost MCP service, with its browser.
type mcpFixture struct {
	*rig
	cs      *mcp.ClientSession
	browser interface {
		Call(ctx context.Context, method string, params, result any) error
	}
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	r := start(t)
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
	t.Cleanup(hs.Close)
	r.table.MCPURL = hs.URL + mcpserver.Path
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: hs.URL + mcpserver.Path, HTTPClient: &http.Client{Transport: bearer{"token"}}}, nil)
	must(t, err)
	t.Cleanup(func() { cs.Close() })
	b, err := r.dial(browser, "KK")
	must(t, err)
	t.Cleanup(func() { b.Close() })
	return &mcpFixture{rig: r, cs: cs, browser: b}
}

// prefs saves account preferences, as the web app's Preferences page does.
func (f *mcpFixture) prefs(t *testing.T, body string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(f.ctx, http.MethodPut, f.url+"/api/v1/preferences", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer web")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("preferences %s: %d", body, resp.StatusCode)
	}
}

// apply hands the machine the MCP setting, as a trusted browser does.
func (f *mcpFixture) apply(t *testing.T, steer, fullAccess bool) {
	t.Helper()
	must(t, f.browser.Call(f.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: true, Steer: steer, FullAccess: fullAccess}, nil))
}

// stored is the agent as the machine holds it, read by the owner's browser.
func (f *mcpFixture) stored(t *testing.T, id string) wire.AgentProfile {
	t.Helper()
	var p wire.AgentProfile
	must(t, f.browser.Call(f.ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: id}, &p))
	return p
}

func (f *mcpFixture) create(t *testing.T, name string) mcptools.AgentCreated {
	t.Helper()
	return callTool[mcptools.AgentCreated](t, f.ctx, f.cs, "agent_create", mcptools.AgentCreateInput{
		Machine: f.hostID, Name: name, Job: "Disposable test agent", Harness: "codex", Prompt: "Test fixture."})
}

// agent_create starts a named agent in the account's saved Default permissions, only as far as
// the Outpost MCP setting allows, and Ask otherwise. The mode is stored on the agent's permanent
// session, which its scheduled runs and wakes resume in.
func TestMCPAgentCreateUsesTheSavedDefaultMode(t *testing.T) {
	f := newMCPFixture(t)
	f.prefs(t, `{"mcp":true,"mcpSteer":true}`)
	f.apply(t, true, false)

	check := func(name, want, note string) mcptools.AgentCreated {
		t.Helper()
		got := f.create(t, name)
		if got.Permissions != want || (note == "") != (got.Note == "") || !strings.Contains(got.Note, note) {
			t.Fatalf("%s: permissions %q note %q, want %q note containing %q", name, got.Permissions, got.Note, want, note)
		}
		if stored := f.stored(t, got.SessionID); string(wire.Val(stored.Mode, "")) != want {
			t.Fatalf("%s: stored mode %q, want %q", name, wire.Val(stored.Mode, ""), want)
		}
		return got
	}
	// Unset (the web app shows full access then, but nothing was chosen): Ask.
	check("Unset", "ask", "")
	// Safer saved modes are used as they are, and Ask is Ask.
	f.prefs(t, `{"defaultMode":"auto"}`)
	check("Auto", "auto", "")
	f.prefs(t, `{"defaultMode":"accept-edits"}`)
	check("Edits", "accept-edits", "")
	f.prefs(t, `{"defaultMode":"ask"}`)
	check("Ask", "ask", "")

	// Full access saved, but Allow full access is off: Ask, and the result says why.
	f.prefs(t, `{"defaultMode":"full-access"}`)
	check("Not allowed", "ask", "may not start full-access sessions")
	// Allowed in Preferences, but the machine has not taken it: the machine refuses full access,
	// and the one agent is made in Ask rather than not at all.
	f.prefs(t, `{"mcpFullAccess":true}`)
	pending := check("Not taken", "ask", "has not taken the Allow full access setting")
	if again := f.create(t, "Not taken"); again.SessionID != pending.SessionID || again.Permissions != "ask" {
		t.Fatalf("a retry made another agent or changed its mode: %+v then %+v", pending, again)
	}

	// Allowed, and taken: Full access, which the agent keeps for its scheduled runs.
	f.apply(t, true, true)
	full := check("Full", "full-access", "")
	set := callTool[mcptools.AgentScheduleResult](t, f.ctx, f.cs, "agent_schedule", mcptools.AgentScheduleInput{
		Machine: f.hostID, Session: full.SessionID, Action: "set", Schedule: &mcptools.Schedule{Kind: "daily", Time: "09:30", Zone: "UTC", Task: "Check."}})
	if set.Schedule == nil || set.NextAt == nil {
		t.Fatalf("schedule: %+v", set)
	}
	callTool[mcptools.AgentWakeResult](t, f.ctx, f.cs, "agent_wake", mcptools.AgentWakeInput{
		Machine: f.hostID, Session: full.SessionID, At: time.Now().Add(time.Hour).Format(time.RFC3339)})
	if stored := f.stored(t, full.SessionID); wire.Val(stored.Mode, "") != wire.SessionModeFullAccess {
		t.Fatalf("the scheduled agent's stored mode: %q", wire.Val(stored.Mode, ""))
	}
	read := callTool[mcptools.AgentProfileResult](t, f.ctx, f.cs, "agent_profile", mcptools.AgentProfileInput{Machine: f.hostID, Session: full.SessionID, Action: "get"})
	if read.Mode != "full-access" {
		t.Fatalf("agent_profile mode: %+v", read)
	}

	// Taking full access away again: the saved default no longer gives it to new agents, and
	// the existing full-access agent is not touched by that.
	f.prefs(t, `{"mcpFullAccess":false}`)
	f.apply(t, true, false)
	check("Taken away", "ask", "may not start full-access sessions")
	// The preference is not consent by itself: read-only MCP still cannot create anything.
	f.prefs(t, `{"mcpSteer":false}`)
	f.apply(t, false, false)
	if msg := toolError(t, f.ctx, f.cs, "agent_create", mcptools.AgentCreateInput{Machine: f.hostID, Name: "Read-only", Job: "x", Harness: "codex", Prompt: "x"}); !strings.Contains(msg, "read-only") {
		t.Fatalf("create while read-only: %q", msg)
	}
}

// agent_profile rename changes the name and nothing else: the session ID, permanent chat,
// schedule and wakes stay.
func TestMCPAgentRename(t *testing.T) {
	f := newMCPFixture(t)
	f.prefs(t, `{"mcp":true,"mcpSteer":true}`)
	f.apply(t, true, false)
	a := f.create(t, "Before")
	schedule := callTool[mcptools.AgentScheduleResult](t, f.ctx, f.cs, "agent_schedule", mcptools.AgentScheduleInput{
		Machine: f.hostID, Session: a.SessionID, Action: "set", Schedule: &mcptools.Schedule{Kind: "daily", Time: "09:30", Zone: "UTC", Task: "Check."}})
	wake := callTool[mcptools.AgentWakeResult](t, f.ctx, f.cs, "agent_wake", mcptools.AgentWakeInput{
		Machine: f.hostID, Session: a.SessionID, At: time.Now().Add(time.Hour).Format(time.RFC3339), Message: "Later."})
	profile := func(action, name, revision string) mcptools.AgentProfileInput {
		return mcptools.AgentProfileInput{Machine: f.hostID, Session: a.SessionID, Action: action, Name: name, Revision: revision}
	}
	read := callTool[mcptools.AgentProfileResult](t, f.ctx, f.cs, "agent_profile", profile("get", "", ""))

	renamed := callTool[mcptools.AgentProfileResult](t, f.ctx, f.cs, "agent_profile", profile("rename", "  After  ", read.Revision))
	if renamed.Name != "After" || renamed.Revision == read.Revision || renamed.Prompt != read.Prompt || renamed.Job != read.Job ||
		renamed.Harness != read.Harness || renamed.Mode != read.Mode {
		t.Fatalf("rename: %+v after %+v", renamed, read)
	}
	state := callTool[mcptools.SessionRead](t, f.ctx, f.cs, "session_read", map[string]string{"machine": f.hostID, "session": a.SessionID})
	if state.Session.ID != a.SessionID || state.Session.Title != "After" {
		t.Fatalf("the permanent chat after a rename: %+v", state.Session)
	}
	after := callTool[mcptools.AgentScheduleResult](t, f.ctx, f.cs, "agent_schedule", mcptools.AgentScheduleInput{Machine: f.hostID, Session: a.SessionID, Action: "get"})
	if after.Schedule == nil || *after.Schedule != *schedule.Schedule || len(after.Wakes) != 1 || after.Wakes[0].ID != wake.ID {
		t.Fatalf("schedule or wake lost in a rename: %+v", after)
	}
	doc, err := os.ReadFile(filepath.Join(f.home, ".config", "outpost-host", "agents", a.SessionID, "AGENT.md"))
	must(t, err)
	if !strings.HasSuffix(string(doc), "## Standing prompt\n\n"+read.Prompt) {
		t.Fatalf("AGENT.md after a rename: %q", doc)
	}

	// A stale revision is refused and changes nothing; so are a blank name and a mixed action.
	if msg := toolError(t, f.ctx, f.cs, "agent_profile", profile("rename", "Stale", read.Revision)); !strings.Contains(msg, "changed since you read it") {
		t.Fatalf("a stale rename: %q", msg)
	}
	prompt := "x"
	for _, in := range []mcptools.AgentProfileInput{profile("rename", "  ", renamed.Revision), profile("rename", "X", ""),
		{Machine: f.hostID, Session: a.SessionID, Action: "set", Prompt: &prompt, Name: "X", Revision: renamed.Revision}} {
		if msg := toolError(t, f.ctx, f.cs, "agent_profile", in); !strings.Contains(msg, "choose get;") {
			t.Fatalf("agent_profile %+v: %q", in, msg)
		}
	}
	// Not a named agent: nothing to rename.
	if msg := toolError(t, f.ctx, f.cs, "agent_profile", mcptools.AgentProfileInput{Machine: f.hostID, Session: "agent_missing", Action: "rename", Name: "X", Revision: "rev"}); !strings.Contains(msg, "no longer exists") {
		t.Fatalf("rename of a missing agent: %q", msg)
	}
	if got := f.stored(t, a.SessionID); wire.Val(got.Name, "") != "After" {
		t.Fatalf("a refused rename changed the name: %+v", got)
	}
	// Read-only MCP cannot rename.
	f.prefs(t, `{"mcpSteer":false}`)
	f.apply(t, false, false)
	if msg := toolError(t, f.ctx, f.cs, "agent_profile", profile("rename", "Denied", renamed.Revision)); msg != linked(mcptools.ErrReadOnly, mcptools.AnchorMCP) {
		t.Fatalf("rename while read-only: %q", msg)
	}
}

// agent_delete deletes nothing until it is confirmed with the agent's exact name and the revision
// it showed, then removes what the web app's Delete removes and nothing else.
func TestMCPAgentDeleteNeedsConfirmation(t *testing.T) {
	f := newMCPFixture(t)
	f.prefs(t, `{"mcp":true,"mcpSteer":true}`)
	f.apply(t, true, false)
	// Two agents with one name: only the session ID tells them apart.
	doomed := f.create(t, "Twin")
	twin := callTool[mcptools.AgentCreated](t, f.ctx, f.cs, "agent_create", mcptools.AgentCreateInput{
		Machine: f.hostID, Name: "Twin", Job: "Disposable test agent", Harness: "codex", Prompt: "Test fixture.", RequestKey: "twin-2"})
	if twin.SessionID == doomed.SessionID {
		t.Fatal("two creation keys made one agent")
	}
	plain := callTool[mcptools.SessionRead](t, f.ctx, f.cs, "session_start", mcptools.SessionStartInput{
		Machine: f.hostID, Agent: "codex", Folder: filepath.Join(f.home, "work"), Prompt: "unrelated", Name: "Unrelated"})
	callTool[mcptools.AgentScheduleResult](t, f.ctx, f.cs, "agent_schedule", mcptools.AgentScheduleInput{
		Machine: f.hostID, Session: doomed.SessionID, Action: "set", Schedule: &mcptools.Schedule{Kind: "daily", Time: "09:30", Zone: "UTC", Task: "Check."}})
	callTool[mcptools.AgentWakeResult](t, f.ctx, f.cs, "agent_wake", mcptools.AgentWakeInput{
		Machine: f.hostID, Session: doomed.SessionID, At: time.Now().Add(time.Hour).Format(time.RFC3339)})
	del := func(session, confirm, revision string) mcptools.AgentDeleteInput {
		return mcptools.AgentDeleteInput{Machine: f.hostID, Session: session, Confirm: confirm, Revision: revision}
	}
	alive := func(id string) bool {
		t.Helper()
		var p wire.AgentProfile
		err := f.browser.Call(f.ctx, wire.MethodAgentsReadDefinition, wire.AgentIDParams{ID: id}, &p)
		return err == nil
	}

	// A look first: it shows the agent, its schedule and wake, and deletes nothing.
	look := callTool[mcptools.AgentDeleteResult](t, f.ctx, f.cs, "agent_delete", del(doomed.SessionID, "", ""))
	if look.Deleted || look.Name != "Twin" || look.Revision == "" || look.Schedule == nil || look.Schedule.Schedule == nil || len(look.Schedule.Wakes) != 1 ||
		!strings.Contains(look.Next, "Nothing was deleted") {
		t.Fatalf("look: %+v", look)
	}
	twinLook := callTool[mcptools.AgentDeleteResult](t, f.ctx, f.cs, "agent_delete", del(twin.SessionID, "", ""))

	// Refused, each deleting nothing: half a confirmation, the wrong name, the other twin's
	// revision, a stale revision, an ordinary session, a missing ID, a name in place of an ID.
	for _, c := range []struct {
		in   mcptools.AgentDeleteInput
		want string
	}{
		{del(doomed.SessionID, "Twin", ""), "pass both confirm"},
		{del(doomed.SessionID, "", look.Revision), "pass both confirm"},
		{del(doomed.SessionID, "twin", look.Revision), "exact name"},
		{del(doomed.SessionID, "Twin ", look.Revision), "exact name"},
		{del(doomed.SessionID, "Twin", twinLook.Revision), "changed since you looked"},
		{del(plain.Session.ID, "Unrelated", "rev"), "no named agent"},
		{del("agent_missing", "Twin", look.Revision), "no named agent"},
		{del("Twin", "Twin", look.Revision), "no named agent"},
	} {
		if msg := toolError(t, f.ctx, f.cs, "agent_delete", c.in); !strings.Contains(msg, c.want) {
			t.Fatalf("agent_delete %+v: %q, want %q", c.in, msg, c.want)
		}
	}
	// A rename after the look makes its revision stale.
	read := callTool[mcptools.AgentProfileResult](t, f.ctx, f.cs, "agent_profile", mcptools.AgentProfileInput{Machine: f.hostID, Session: doomed.SessionID, Action: "get"})
	renamed := callTool[mcptools.AgentProfileResult](t, f.ctx, f.cs, "agent_profile", mcptools.AgentProfileInput{Machine: f.hostID, Session: doomed.SessionID, Action: "rename", Name: "Doomed", Revision: read.Revision})
	if msg := toolError(t, f.ctx, f.cs, "agent_delete", del(doomed.SessionID, "Doomed", look.Revision)); !strings.Contains(msg, "changed since you looked") {
		t.Fatalf("delete at a revision from before a rename: %q", msg)
	}
	if !alive(doomed.SessionID) || !alive(twin.SessionID) {
		t.Fatal("a refused delete removed an agent")
	}

	// Read-only MCP cannot delete, even confirmed.
	f.prefs(t, `{"mcpSteer":false}`)
	f.apply(t, false, false)
	if msg := toolError(t, f.ctx, f.cs, "agent_delete", del(doomed.SessionID, "Doomed", renamed.Revision)); msg != linked(mcptools.ErrReadOnly, mcptools.AnchorMCP) {
		t.Fatalf("delete while read-only: %q", msg)
	}
	f.prefs(t, `{"mcpSteer":true}`)
	f.apply(t, true, false)

	// Confirmed: the agent, its AGENT.md, schedule and wake go. The twin and the ordinary session stay.
	gone := callTool[mcptools.AgentDeleteResult](t, f.ctx, f.cs, "agent_delete", del(doomed.SessionID, "Doomed", renamed.Revision))
	if !gone.Deleted || gone.SessionID != doomed.SessionID {
		t.Fatalf("delete: %+v", gone)
	}
	if alive(doomed.SessionID) {
		t.Fatal("the deleted agent is still there")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "outpost-host", "agents", doomed.SessionID)); !os.IsNotExist(err) {
		t.Fatalf("the deleted agent's AGENT.md folder: %v", err)
	}
	var sched wire.AgentScheduleState
	if err := f.browser.Call(f.ctx, wire.MethodAgentsGetSchedule, wire.SessionIDParams{SessionID: doomed.SessionID}, &sched); err == nil && (sched.Schedule != nil || len(sched.Wakes) != 0) {
		t.Fatalf("the deleted agent's schedule or wakes survived: %+v", sched)
	}
	if !alive(twin.SessionID) {
		t.Fatal("deleting one twin removed the other")
	}
	if s := callTool[mcptools.SessionRead](t, f.ctx, f.cs, "session_read", map[string]string{"machine": f.hostID, "session": plain.Session.ID}); s.Session.ID != plain.Session.ID {
		t.Fatalf("the unrelated session: %+v", s.Session)
	}
	// Again: already gone, nothing more happens.
	if msg := toolError(t, f.ctx, f.cs, "agent_delete", del(doomed.SessionID, "Doomed", renamed.Revision)); !strings.Contains(msg, "no named agent") {
		t.Fatalf("a repeat delete: %q", msg)
	}
}
