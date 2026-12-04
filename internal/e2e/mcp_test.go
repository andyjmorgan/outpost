package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcpserver"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func callTool[T any](t *testing.T, ctx context.Context, s *mcp.ClientSession, name string, args any) T {
	t.Helper()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	must(t, err)
	if res.IsError {
		detail, _ := json.Marshal(res.Content)
		t.Fatalf("%s: %s", name, detail)
	}
	var out T
	raw, _ := json.Marshal(res.StructuredContent)
	must(t, json.Unmarshal(raw, &out))
	return out
}

// toolError calls a tool that must fail, and returns what it said.
func toolError(t *testing.T, ctx context.Context, s *mcp.ClientSession, name string, args any) string {
	t.Helper()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		t.Fatalf("%s succeeded: %s", name, raw)
	}
	var text string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	return text
}

// An MCP client signs in and calls tools with no approval step: the account's Preferences say
// whether MCP is on and whether it may steer, a trusted browser applies that to the machine, and
// every MCP client the account signs in with acts with the one key.
func TestTheMCPServiceFollowsTheProfileSetting(t *testing.T) {
	r := start(t)
	browser := r.signIn()

	secret := make([]byte, 32)
	keys, err := mcpserver.NewKeys(secret)
	must(t, err)
	svc, err := mcpserver.New(r.ctx, mcpserver.Config{Audience: "outpost", PublicURL: "http://mcp.test", RequiredScope: "mcp:outpost", Outpost: r.url, WebURL: "https://outpost.test",
		Keys: keys, Version: "test", Verify: func(_ context.Context, token string) (mcpserver.Identity, error) {
			if token != "claude-token" && token != "claude-token-unscoped" && token != "other-client-token" {
				return mcpserver.Identity{}, errors.New("bad token")
			}
			scopes := []string{"openid", "mcp:outpost"}
			client, sid := "claude-dcr", "sid-claude"
			if token == "other-client-token" {
				client, sid = "codex-dcr", "sid-codex"
			}
			if token == "claude-token-unscoped" {
				scopes = scopes[:1]
			}
			return mcpserver.Identity{Subject: "alice", Client: client, Session: sid, Name: "Alice", Scopes: scopes, Expiry: time.Now().Add(time.Hour)}, nil
		}})
	must(t, err)
	hs := httptest.NewServer(svc.Handler())
	defer hs.Close()

	endpoint := hs.URL + mcpserver.Path
	r.table.MCPURL = endpoint
	// No token, no MCP; the challenge points at the metadata and names the scope to ask for.
	resp, err := http.Post(endpoint, "application/json", strings.NewReader(`{}`))
	must(t, err)
	resp.Body.Close()
	if ch := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != 401 || !strings.Contains(ch, `resource_metadata="http://mcp.test/.well-known/oauth-protected-resource/mcp"`) || !strings.Contains(ch, `scope="mcp:outpost"`) {
		t.Fatalf("challenge: %d %q", resp.StatusCode, ch)
	}
	resp, err = http.Get(hs.URL + "/.well-known/oauth-protected-resource/mcp")
	must(t, err)
	var prm struct{ Resource string }
	must(t, json.NewDecoder(resp.Body).Decode(&prm))
	resp.Body.Close()
	if prm.Resource != "http://mcp.test/mcp" {
		t.Fatalf("protected resource: %+v", prm)
	}
	if _, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{"claude-token-unscoped"}}}, nil); err == nil {
		t.Fatal("connected without the required scope")
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{"claude-token"}}}, nil)
	must(t, err)
	defer cs.Close()

	key, err := keys.For("alice")
	must(t, err)
	who := callTool[mcptools.WhoAmI](t, r.ctx, cs, "whoami", map[string]any{})
	if who.Subject != "alice" || who.KeyID != mcpserver.ClientID(key) || who.MCP || who.Steer {
		t.Fatalf("whoami: %+v", who)
	}
	// Off by default: a plain error, not a link to approve.
	if msg := toolError(t, r.ctx, cs, "machines_list", map[string]any{}); msg != linked(mcptools.ErrMCPOff, mcptools.AnchorMCP) {
		t.Fatalf("machines_list with MCP off: %q", msg)
	}

	prefs := func(body string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(r.ctx, http.MethodPut, r.url+"/api/v1/preferences", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer web")
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("preferences %s: %d", body, resp.StatusCode)
		}
	}
	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()
	apply := func(enabled, steer bool) {
		t.Helper()
		var st peer.MCPState
		must(t, b.Call(r.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: enabled, Steer: steer}, &st))
		if st.Enabled != enabled || (enabled && st.ClientID != who.KeyID) {
			t.Fatalf("mcp.set: %+v", st)
		}
	}
	// The setting is on, but the machine has not taken it: it says so, still with no link.
	prefs(`{"mcp":true,"mcpSteer":false}`)
	ms := callTool[mcptools.Machines](t, r.ctx, cs, "machines_list", map[string]any{})
	if len(ms.Machines) != 1 || ms.Machines[0].Access != mcptools.AccessNotEnabled || !strings.Contains(ms.Machines[0].Error, "Preferences") {
		t.Fatalf("machines before the browser applied it: %+v", ms)
	}
	// The browser applies it, read-only. Tools answer at once.
	apply(true, false)
	ms = callTool[mcptools.Machines](t, r.ctx, cs, "machines_list", map[string]any{})
	if m := ms.Machines[0]; m.Access != mcptools.AccessGranted || !slices.Equal(m.Scopes, []string{peer.ScopeView}) {
		t.Fatalf("machines read-only: %+v", ms)
	}
	ss := callTool[mcptools.Sessions](t, r.ctx, cs, "sessions_list", map[string]any{})
	if len(ss.Skipped) != 0 || ss.Sessions == nil {
		t.Fatalf("sessions: %+v", ss)
	}
	if res, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "sessions_list", Arguments: map[string]any{"machine": "nope"}}); err == nil && !res.IsError {
		t.Fatal("an unknown machine was not an error")
	}
	input := mcptools.AgentCreateInput{Machine: r.hostID, Name: "Navi", Job: "Release coordinator", Harness: "codex", Prompt: "  " + canary + "\n"}
	wakeInput := mcptools.AgentWakeInput{Machine: r.hostID, Session: "not-created-yet", At: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	send := map[string]string{"machine": r.hostID, "session": "navi", "text": "check the release"}
	// Read-only: every steering tool says so plainly.
	for name, args := range map[string]any{"session_send": send, "agent_create": input, "agent_wake": wakeInput,
		"session_complete": map[string]string{"machine": r.hostID, "session": "navi"},
		"agent_schedule":   mcptools.AgentScheduleInput{Machine: r.hostID, Session: wakeInput.Session, Action: "get"},
		"agent_profile":    mcptools.AgentProfileInput{Machine: r.hostID, Session: wakeInput.Session, Action: "get"}} {
		if msg := toolError(t, r.ctx, cs, name, args); msg != linked(mcptools.ErrReadOnly, mcptools.AnchorMCP) {
			t.Fatalf("%s read-only: %q", name, msg)
		}
	}
	// Steering allowed in Preferences, but not yet on the machine: the machine still refuses.
	prefs(`{"mcpSteer":true}`)
	if msg := toolError(t, r.ctx, cs, "session_send", send); !strings.Contains(msg, "read-only on") {
		t.Fatalf("steer before the machine took it: %q", msg)
	}
	apply(true, true)
	if w := callTool[mcptools.WhoAmI](t, r.ctx, cs, "whoami", map[string]any{}); !w.MCP || !w.Steer {
		t.Fatalf("whoami with steer: %+v", w)
	}
	created := callTool[mcptools.AgentCreated](t, r.ctx, cs, "agent_create", input)
	if created.SessionID == "" || created.MachineID != r.hostID || created.Name != input.Name || created.ChatURL != "https://outpost.test/agents/"+r.hostID+"/"+created.SessionID {
		t.Fatalf("created agent: %+v", created)
	}
	if again := callTool[mcptools.AgentCreated](t, r.ctx, cs, "agent_create", input); again != created {
		t.Fatalf("retry created another agent: %+v", again)
	}
	input.Prompt = "Replace the owner's instructions"
	if res, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "agent_create", Arguments: input}); err == nil && !res.IsError {
		t.Fatal("create overwrote a profile")
	}
	state := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID})
	if state.Detail != "full" {
		t.Fatalf("steering account read a summary: %+v", state)
	}
	if state.Session.Title != "Navi" || state.Session.Status != "idle" || len(state.Entries) != 0 {
		t.Fatalf("permanent chat: %+v", state)
	}
	// A named agent's permanent chat is never complete.
	if msg := toolError(t, r.ctx, cs, "session_complete", map[string]string{"machine": r.hostID, "session": created.SessionID}); !strings.Contains(msg, "named agent's permanent chat") {
		t.Fatalf("completed a named agent: %q", msg)
	}
	// An ordinary session is marked complete and reopened, as the web app's Complete does.
	started := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_start", mcptools.SessionStartInput{
		Machine: r.hostID, Agent: "codex", Folder: filepath.Join(r.home, "work"), Prompt: "tidy up", Name: "Tidy"})
	plain := map[string]any{"machine": r.hostID, "session": started.Session.ID}
	listed := func(archived bool) *mcptools.Session {
		t.Helper()
		for _, row := range callTool[mcptools.Sessions](t, r.ctx, cs, "sessions_list", map[string]any{"archived": archived}).Sessions {
			if row.ID == started.Session.ID {
				return &row
			}
		}
		return nil
	}
	done := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_complete", plain)
	if done.Session.ID != started.Session.ID || done.Session.ArchivedAt == nil || done.Session.Status == "" {
		t.Fatalf("complete: %+v", done.Session)
	}
	if row := listed(false); row != nil {
		t.Fatalf("a complete session is in the usual list: %+v", row)
	}
	if row := listed(true); row == nil || row.ArchivedAt == nil {
		t.Fatalf("a complete session with archived: %+v", row)
	}
	plain["reopen"] = true
	if again := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_complete", plain); again.Session.ArchivedAt != nil {
		t.Fatalf("reopen: %+v", again.Session)
	}
	if row := listed(false); row == nil || row.ArchivedAt != nil {
		t.Fatalf("a reopened session: %+v", row)
	}
	// Full access is a third, opt-in grant. Off, session_start says where to turn it on.
	fullStart := mcptools.SessionStartInput{Machine: r.hostID, Agent: "codex", Folder: filepath.Join(r.home, "work"), Prompt: "ship it", Permissions: "full-access"}
	if msg := toolError(t, r.ctx, cs, "session_start", fullStart); msg != linked(mcptools.ErrNoFullAccess, mcptools.AnchorFullAccess) || !strings.Contains(msg, "Danger zone") {
		t.Fatalf("full access while not allowed: %q", msg)
	}
	// Allowed in Preferences, but the machine has not taken it: the machine refuses, and the tool says so.
	prefs(`{"mcpFullAccess":true}`)
	if msg := toolError(t, r.ctx, cs, "session_start", fullStart); !strings.Contains(msg, "has not taken the Allow full access setting") {
		t.Fatalf("full access before the machine took it: %q", msg)
	}
	var fa peer.MCPState
	must(t, b.Call(r.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: true, Steer: true, FullAccess: true}, &fa))
	if !fa.FullAccess || !fa.Steer {
		t.Fatalf("mcp.set with full access: %+v", fa)
	}
	if w := callTool[mcptools.WhoAmI](t, r.ctx, cs, "whoami", map[string]any{}); !w.FullAccess {
		t.Fatalf("whoami with full access: %+v", w)
	}
	if full := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_start", fullStart); full.Session.ID == "" {
		t.Fatalf("full-access start: %+v", full.Session)
	}
	// The terminal scope reaches only full-access sessions: a delegated key still cannot open a
	// shell or spawn a process.
	withTerminal, err := r.dial(key, "KK")
	must(t, err)
	for _, method := range []string{wire.MethodTerminalOpen, wire.MethodProcessSpawn, wire.MethodClaudeSpawn, wire.MethodFilesWrite} {
		if err := withTerminal.Call(r.ctx, method, map[string]any{}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("a full-access MCP key reached %s: %v", method, err)
		}
	}
	withTerminal.Close()
	// Turning it off takes the scope away again.
	prefs(`{"mcpFullAccess":false}`)
	apply(true, true)
	if msg := toolError(t, r.ctx, cs, "session_start", fullStart); msg != linked(mcptools.ErrNoFullAccess, mcptools.AnchorFullAccess) {
		t.Fatalf("full access after turning it off: %q", msg)
	}
	manage := func(action string, definition *mcptools.Schedule, revision *string) mcptools.AgentScheduleResult {
		t.Helper()
		return callTool[mcptools.AgentScheduleResult](t, r.ctx, cs, "agent_schedule", mcptools.AgentScheduleInput{
			Machine: r.hostID, Session: created.SessionID, Action: action, Schedule: definition, Revision: revision,
		})
	}
	empty := manage("get", nil, nil)
	daily := &mcptools.Schedule{Kind: "daily", Time: time.Now().UTC().Add(12 * time.Hour).Format("15:04"), Zone: "UTC", Task: canary}
	saved := manage("set", daily, &empty.Revision)
	if saved.Schedule == nil || *saved.Schedule != *daily || saved.NextAt == nil || saved.Revision == "" {
		t.Fatalf("daily assignment not confirmed: %+v", saved)
	}
	// A real MCP registration goes over the encrypted channel. The server delivers
	// only the timer ID; the attributed turn and its text originate on the device.
	wakeInput.Session = created.SessionID
	later := func(d time.Duration, message string) mcptools.AgentWakeResult {
		t.Helper()
		in := wakeInput
		in.At, in.Message = time.Now().UTC().Add(d).Format(time.RFC3339Nano), message
		w := callTool[mcptools.AgentWakeResult](t, r.ctx, cs, "agent_wake", in)
		if w.ID == "" || w.At == nil {
			t.Fatalf("unconfirmed wake: %+v", w)
		}
		return w
	}
	cancelWake := func(id string) int64 {
		t.Helper()
		w := callTool[mcptools.AgentWakeResult](t, r.ctx, cs, "agent_wake", mcptools.AgentWakeInput{Machine: r.hostID, Session: created.SessionID, Cancel: true, ID: id})
		if w.Cancelled == nil {
			t.Fatalf("cancel did not say how many: %+v", w)
		}
		return *w.Cancelled
	}
	soon := later(3*time.Second, "Check the release notes.\n\n<b>plain</b>")
	later(3*time.Second, "")
	keep, drop := later(time.Hour, "Look again in an hour."), later(2*time.Hour, "Look again in two hours.")
	if msg := toolError(t, r.ctx, cs, "agent_wake", mcptools.AgentWakeInput{Machine: r.hostID, Session: created.SessionID, At: time.Now().Add(time.Hour).Format(time.RFC3339), Message: strings.Repeat("x", 4097)}); !strings.Contains(msg, "4 KiB") {
		t.Fatalf("an oversized message: %q", msg)
	}
	pending := manage("get", nil, nil)
	if len(pending.Wakes) != 4 || pending.Wakes[0].ID != soon.ID && pending.Wakes[1].ID != soon.ID || pending.Wakes[2].ID != keep.ID || pending.Wakes[2].Message != "Look again in an hour." || pending.Wakes[3].ID != drop.ID {
		t.Fatalf("pending wakes: %+v", pending.Wakes)
	}
	if n := cancelWake(drop.ID); n != 1 {
		t.Fatalf("cancel by id removed %d", n)
	}
	if msg := toolError(t, r.ctx, cs, "agent_wake", mcptools.AgentWakeInput{Machine: r.hostID, Session: created.SessionID, Cancel: true, ID: drop.ID}); !strings.Contains(msg, "no pending wake") {
		t.Fatalf("cancelling a removed wake: %q", msg)
	}
	notice := "<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>\n\n"
	want := map[string]bool{notice + "Check the release notes.\n\n<b>plain</b>": false, notice + "Scheduled wake from Outpost. Check the latest assignment and any newer instructions in this chat. Continue only if there is work remaining.": false}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_read", map[string]any{"machine": r.hostID, "session": created.SessionID, "messages": 20})
		for _, e := range got.Entries {
			if _, ok := want[e.Text]; ok {
				want[e.Text] = true
			}
		}
		arrived := 0
		for _, seen := range want {
			if seen {
				arrived++
			}
		}
		if arrived == len(want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wakes did not arrive as written: %v in %+v", want, got.Entries)
		}
		time.Sleep(50 * time.Millisecond)
	}
	afterWake := manage("get", nil, nil)
	if len(afterWake.Wakes) != 1 || afterWake.Wakes[0].ID != keep.ID || afterWake.Schedule == nil || *afterWake.Schedule != *daily || afterWake.Revision != saved.Revision {
		t.Fatalf("wakes disturbed the standing assignment, or stayed after running: %+v", afterWake)
	}
	later(3*time.Hour, "")
	if n := cancelWake(""); n != 2 || len(manage("get", nil, nil).Wakes) != 0 {
		t.Fatalf("cancel all removed %d", n)
	}
	if cleared := manage("cancel", nil, &saved.Revision); cleared.Schedule != nil || cleared.NextAt != nil {
		t.Fatalf("cancel kept the schedule: %+v", cleared)
	}
	first := time.Now().UTC().Add(time.Second)
	interval := &mcptools.Schedule{Kind: "interval", At: first.Format(time.RFC3339Nano), Hours: 5, Task: "Check progress."}
	confirmed := manage("set", interval, nil)
	if confirmed.Schedule == nil || *confirmed.Schedule != *interval || confirmed.NextAt == nil || !confirmed.NextAt.Equal(first) {
		t.Fatalf("interval not confirmed: %+v", confirmed)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		current := manage("get", nil, nil)
		if current.NextAt != nil && current.NextAt.Equal(first.Add(5*time.Hour)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first run did not rearm the interval: %+v", current)
		}
		time.Sleep(50 * time.Millisecond)
	}
	interval.Task = "Check the latest changes."
	if edited := manage("set", interval, &confirmed.Revision); edited.NextAt == nil || !edited.NextAt.Equal(first.Add(5*time.Hour)) {
		t.Fatalf("editing the assignment moved its next run: %+v", edited)
	}
	once := &mcptools.Schedule{Kind: "once", At: time.Now().Add(time.Hour).Format(time.RFC3339Nano), Task: "Write today's ship report."}
	if msg := toolError(t, r.ctx, cs, "agent_schedule", mcptools.AgentScheduleInput{Machine: r.hostID, Session: created.SessionID, Action: "set", Schedule: once}); !strings.Contains(msg, "agent_wake") {
		t.Fatalf("a one-time schedule: %q", msg)
	}
	doc, err := os.ReadFile(filepath.Join(r.home, ".config", "outpost-host", "agents", created.SessionID, "AGENT.md"))
	must(t, err)
	if !strings.HasPrefix(string(doc), "You are a named agent in Outpost.") || !strings.HasSuffix(string(doc), "## Standing prompt\n\n  "+canary+"\n") || r.srv.Stats.CanaryHits.Load() != 0 {
		t.Fatal("private standing prompt failed the encrypted round trip")
	}
	// agent_profile reads the stored profile and replaces only its standing prompt, at the
	// revision it read.
	profile := func(action string, prompt *string, revision string) mcptools.AgentProfileInput {
		return mcptools.AgentProfileInput{Machine: r.hostID, Session: created.SessionID, Action: action, Prompt: prompt, Revision: revision}
	}
	read := callTool[mcptools.AgentProfileResult](t, r.ctx, cs, "agent_profile", profile("get", nil, ""))
	if read.Prompt != "  "+canary+"\n" || read.Name != "Navi" || read.Job != "Release coordinator" || read.Harness != "codex" || read.Mode != "ask" || read.Revision == "" {
		t.Fatalf("agent_profile get: %+v", read)
	}
	// The prompt round-trips verbatim, even holding the divider's own heading.
	newPrompt := "  Keep the release notes current.\n\n## Standing prompt\n\nStill mine.\n"
	edited := callTool[mcptools.AgentProfileResult](t, r.ctx, cs, "agent_profile", profile("set", &newPrompt, read.Revision))
	if edited.Prompt != newPrompt || edited.Revision == "" || edited.Revision == read.Revision || edited.Name != read.Name || edited.Job != read.Job ||
		edited.Harness != read.Harness || edited.Mode != read.Mode || edited.Model != read.Model || edited.Plan != read.Plan {
		t.Fatalf("agent_profile set: %+v after %+v", edited, read)
	}
	if again := callTool[mcptools.AgentProfileResult](t, r.ctx, cs, "agent_profile", profile("get", nil, "")); again.AgentProfile != edited.AgentProfile {
		t.Fatalf("agent_profile get after set: %+v", again)
	}
	doc, err = os.ReadFile(filepath.Join(r.home, ".config", "outpost-host", "agents", created.SessionID, "AGENT.md"))
	must(t, err)
	if !strings.HasPrefix(string(doc), "You are a named agent in Outpost.") || !strings.HasSuffix(string(doc), "## Standing prompt\n\n"+newPrompt) {
		t.Fatalf("AGENT.md does not mirror the edited profile: %q", doc)
	}
	stalePrompt := "Overwrite the newer prompt."
	if msg := toolError(t, r.ctx, cs, "agent_profile", profile("set", &stalePrompt, read.Revision)); !strings.Contains(msg, "changed since you read it") {
		t.Fatalf("a stale revision: %q", msg)
	}
	for _, in := range []mcptools.AgentProfileInput{profile("set", &stalePrompt, ""), profile("set", nil, edited.Revision), profile("get", &stalePrompt, ""), profile("delete", nil, "")} {
		if msg := toolError(t, r.ctx, cs, "agent_profile", in); !strings.Contains(msg, "choose get; set") {
			t.Fatalf("agent_profile %+v: %q", in, msg)
		}
	}
	if msg := toolError(t, r.ctx, cs, "agent_profile", mcptools.AgentProfileInput{Machine: r.hostID, Session: started.Session.ID, Action: "get"}); !strings.Contains(msg, "no longer exists") {
		t.Fatalf("agent_profile on an ordinary session: %q", msg)
	}
	// The MCP key reaches a named agent's profile, but changes nothing beyond its prompt and name,
	// makes no agent this way, reaches no standalone definition, and deletes only at a revision it read.
	delegated, err := r.dial(key, "KK")
	must(t, err)
	var held wire.AgentProfile
	must(t, delegated.Call(r.ctx, wire.MethodAgentsReadDefinition, map[string]string{"id": created.SessionID}, &held))
	if held.Prompt != newPrompt || wire.Val(held.Revision, "") != edited.Revision {
		t.Fatalf("delegated read: %+v", held)
	}
	for _, change := range []map[string]any{{"mode": "full-access"}, {"harness": "claude"}, {"job": "Other"}, {"plan": true}, {"model": "other"}, {"iconUrl": "https://example.com/i.png"}, {"iconColor": "#80aaff"}} {
		change["id"], change["prompt"], change["revision"] = created.SessionID, "Run anything.", edited.Revision
		if err := delegated.Call(r.ctx, wire.MethodAgentsSaveProfile, change, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("delegated key changed %v: %v", change, err)
		}
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsSaveProfile, map[string]string{"id": "agent_new", "prompt": "New agent.", "name": "New", "job": "x", "harness": "codex"}, nil); code(err) != wire.CodeBadParams {
		t.Fatalf("delegated key created through saveProfile: %v", err)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsSaveProfile, map[string]string{"id": "agent_new", "prompt": "New agent.", "revision": "spoof"}, nil); code(err) != wire.CodeNotFound {
		t.Fatalf("delegated key saved a missing agent: %v", err)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsSaveDefinition, map[string]string{"id": created.SessionID, "prompt": "x"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("delegated key reached agents.saveDefinition: %v", err)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsDelete, map[string]string{"id": created.SessionID}, nil); code(err) != wire.CodeBadParams {
		t.Fatalf("delegated key deleted without a revision: %v", err)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsDelete, map[string]string{"id": created.SessionID, "revision": "spoof"}, nil); code(err) != wire.CodeConflict {
		t.Fatalf("delegated key deleted at a revision it did not read: %v", err)
	}
	if again := callTool[mcptools.AgentProfileResult](t, r.ctx, cs, "agent_profile", profile("get", nil, "")); again.AgentProfile != edited.AgentProfile {
		t.Fatalf("a refused change touched the profile: %+v", again)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsCreate, map[string]string{"id": created.SessionID, "revision": "spoof"}, nil); err == nil {
		t.Fatal("create accepted a target ID and revision")
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsCreate, map[string]string{"requestKey": "other", "name": "Other", "job": "Review", "harness": "codex", "prompt": "Review changes", "mode": "full-access"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("delegated creation without the terminal scope took full access: %v", err)
	}
	if err := delegated.Call(r.ctx, wire.MethodAgentsCreate, map[string]any{"requestKey": "other", "name": "Other", "job": "Review", "harness": "codex", "prompt": "Review changes", "plan": true}, nil); code(err) != wire.CodeBadParams {
		t.Fatalf("delegated creation accepted owner run settings: %v", err)
	}
	delegated.Close()

	// Another MCP client the account signs in with (another OAuth client, another sign-in
	// session) acts with the same key: nothing to approve for it.
	other, err := mcp.NewClient(&mcp.Implementation{Name: "codex"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{"other-client-token"}}}, nil)
	must(t, err)
	defer other.Close()
	if w := callTool[mcptools.WhoAmI](t, r.ctx, other, "whoami", map[string]any{}); w.KeyID != who.KeyID {
		t.Fatalf("another client has another key: %+v", w)
	}
	if ms := callTool[mcptools.Machines](t, r.ctx, other, "machines_list", map[string]any{}); ms.Machines[0].Access != mcptools.AccessGranted {
		t.Fatalf("another client: %+v", ms)
	}

	// Back to read-only, then off: each takes effect at once.
	prefs(`{"mcpSteer":false}`)
	// Read-only on the account is read-only at once, even on a machine that still holds steer:
	// no tool output or thinking.
	if got := callTool[mcptools.SessionRead](t, r.ctx, other, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID}); got.Detail != "summary" {
		t.Fatalf("read-only account read in full: %+v", got)
	}
	apply(true, false)
	if msg := toolError(t, r.ctx, other, "session_stop", map[string]string{"machine": r.hostID, "session": created.SessionID}); msg != linked(mcptools.ErrReadOnly, mcptools.AnchorMCP) {
		t.Fatalf("stop after steering was turned off: %q", msg)
	}
	callTool[mcptools.SessionRead](t, r.ctx, other, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID})
	prefs(`{"mcp":false}`)
	apply(false, false)
	if msg := toolError(t, r.ctx, cs, "sessions_list", map[string]any{}); msg != linked(mcptools.ErrMCPOff, mcptools.AnchorMCP) {
		t.Fatalf("sessions_list with MCP off: %q", msg)
	}
	if _, err := r.dial(key, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("the key outlived MCP being turned off: %v", err)
	}

	// The key endpoint machines fetch from names the account's one key.
	resp, err = http.Get(endpoint + "/key?account=alice")
	must(t, err)
	var pub struct{ PublicKey string }
	must(t, json.NewDecoder(resp.Body).Decode(&pub))
	resp.Body.Close()
	if pub.PublicKey != hex.EncodeToString(key.Public) {
		t.Fatalf("key endpoint: %+v", pub)
	}
}

// linked is a refusal as a tool gives it: the plain answer, then a link to the setting that
// lifts it.
func linked(err error, anchor string) string {
	return err.Error() + " Change it here: https://outpost.test/preferences#" + anchor
}
