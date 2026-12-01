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
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcpserver"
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

// claude.ai, through the MCP service, reaches nothing until a browser grants the sign-in's key,
// then lists machines and sessions with only the scope it was given.
func TestTheMCPServiceNeedsABrowsersGrant(t *testing.T) {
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
			client := "claude-dcr"
			if token == "other-client-token" {
				client = "other-dcr"
			}
			if token == "claude-token-unscoped" {
				scopes = scopes[:1]
			}
			return mcpserver.Identity{Subject: "alice", Client: client, Session: "sid-claude", Name: "Alice", Scopes: scopes, Expiry: time.Now().Add(time.Hour)}, nil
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

	who := callTool[mcpserver.WhoAmI](t, r.ctx, cs, "whoami", map[string]any{})
	if who.Subject != "alice" || who.GrantID != "sid-claude" || !strings.HasPrefix(who.ApproveURL, "https://outpost.test/grant#") {
		t.Fatalf("whoami: %+v", who)
	}
	ms := callTool[mcpserver.Machines](t, r.ctx, cs, "machines_list", map[string]any{})
	if len(ms.Machines) != 1 || ms.Machines[0].Access != mcpserver.AccessNeedsApproval || ms.ApproveURL != who.ApproveURL {
		t.Fatalf("machines before the grant: %+v", ms)
	}

	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()
	pending := func() []peer.GrantRequest {
		t.Helper()
		var res struct{ Requests []peer.GrantRequest }
		must(t, b.Call(r.ctx, peer.MethodGrantsList, nil, &res))
		return res.Requests
	}
	// Only the enrolled account can establish a service identity for this inbox.
	foreignKey, err := keys.For("another-account", "claude-dcr", "sid-claude")
	must(t, err)
	foreign, err := r.dial(foreignKey, "IK")
	must(t, err)
	if err := foreign.Call(r.ctx, peer.MethodGrantRequest, map[string]string{"id": "sid-claude", "client": "claude-dcr", "scope": peer.ScopeSteer}, nil); err == nil {
		t.Fatal("machine accepted a request for another account")
	}
	foreign.Close()
	if requests := pending(); len(requests) != 1 || requests[0].Scope != peer.ScopeView || requests[0].ClientID != who.KeyID {
		t.Fatalf("new connection missing from Preferences: %+v", requests)
	}
	steerURL := who.ApproveURL + "&machine=" + r.hostID + "&scope=steer"
	input := mcpserver.AgentCreateInput{Machine: r.hostID, Name: "Navi", Job: "Release coordinator", Harness: "codex", Prompt: "  " + canary + "\n"}
	wakeInput := mcpserver.AgentWakeInput{Machine: r.hostID, Session: "not-created-yet", At: time.Now().Add(time.Hour).Format(time.RFC3339Nano)}
	needsGrant := func() {
		t.Helper()
		wake := callTool[mcpserver.AgentWakeResult](t, r.ctx, cs, "agent_wake", wakeInput)
		if wake.Access != mcpserver.AccessNeedsApproval || wake.ApproveURL != steerURL {
			t.Fatalf("scheduling without steer: %+v", wake)
		}
		schedule := callTool[mcpserver.AgentScheduleResult](t, r.ctx, cs, "agent_schedule", mcpserver.AgentScheduleInput{Machine: r.hostID, Session: wakeInput.Session, Action: "get"})
		if schedule.Access != mcpserver.AccessNeedsApproval || schedule.ApproveURL != steerURL {
			t.Fatalf("schedule without steer: %+v", schedule)
		}
		out := callTool[mcpserver.AgentCreated](t, r.ctx, cs, "agent_create", input)
		if out.Access != mcpserver.AccessNeedsApproval || out.ApproveURL != steerURL || out.SessionID != "" {
			t.Fatalf("creating an agent without steer: %+v", out)
		}
	}
	needsGrant()

	// The browser approves what the link names.
	key, err := keys.For("alice", "claude-dcr", "sid-claude")
	must(t, err)
	if who.KeyID != mcpserver.ClientID(key) || !strings.Contains(who.ApproveURL, hex.EncodeToString(key.Public)) {
		t.Fatalf("the approval link names another key: %+v", who)
	}
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, peer.GrantParams{PublicKey: hex.EncodeToString(key.Public), ID: who.GrantID, Name: "Claude (MCP)",
		Scopes: []string{peer.ScopeView}, LifetimeSeconds: 3600, IdleSeconds: 3600}, nil))

	ms = callTool[mcpserver.Machines](t, r.ctx, cs, "machines_list", map[string]any{})
	if m := ms.Machines[0]; m.Access != mcpserver.AccessGranted || len(m.Scopes) != 1 || m.Scopes[0] != peer.ScopeView || ms.ApproveURL != "" {
		t.Fatalf("machines after the grant: %+v", ms)
	}
	ss := callTool[mcpserver.Sessions](t, r.ctx, cs, "sessions_list", map[string]any{})
	if len(ss.Skipped) != 0 || ss.Sessions == nil {
		t.Fatalf("sessions: %+v", ss)
	}
	if res, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "sessions_list", Arguments: map[string]any{"machine": "nope"}}); err == nil && !res.IsError {
		t.Fatal("an unknown machine was not an error")
	}

	sent := callTool[mcpserver.SessionRead](t, r.ctx, cs, "session_send", map[string]string{"machine": r.hostID, "session": "navi", "text": "check the release"})
	if sent.Access != mcpserver.AccessNeedsApproval || sent.ApproveURL != steerURL {
		t.Fatalf("steering did not offer approval: %+v", sent)
	}
	requests := pending()
	if len(requests) != 1 || requests[0].Scope != peer.ScopeSteer {
		t.Fatalf("expected one upgrade: %+v", requests)
	}
	must(t, b.Call(r.ctx, peer.MethodGrantDismiss, requests[0], nil))
	if len(pending()) != 0 {
		t.Fatal("dismissed request remained")
	}
	if err := b.Call(r.ctx, peer.MethodGrantsAdd, peer.GrantParams{PublicKey: requests[0].PublicKey, ID: who.GrantID, Name: requests[0].Name, Scopes: []string{peer.ScopeView, peer.ScopeSteer}, LifetimeSeconds: 3600, IdleSeconds: 3600, RequestedAt: &requests[0].RequestedAt}, nil); err == nil {
		t.Fatal("dismissed request was approved from a stale tab")
	}
	needsGrant() // the view-only grant cannot create one
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, peer.GrantParams{PublicKey: hex.EncodeToString(key.Public), ID: who.GrantID, Name: "Claude (MCP)",
		Scopes: []string{peer.ScopeView, peer.ScopeSteer}, LifetimeSeconds: 3600, IdleSeconds: 3600}, nil))
	if len(pending()) != 0 {
		t.Fatal("approved request remained")
	}
	created := callTool[mcpserver.AgentCreated](t, r.ctx, cs, "agent_create", input)
	if created.SessionID == "" || created.MachineID != r.hostID || created.Name != input.Name || created.ChatURL != "https://outpost.test/agents/"+r.hostID+"/"+created.SessionID {
		t.Fatalf("created agent: %+v", created)
	}
	if again := callTool[mcpserver.AgentCreated](t, r.ctx, cs, "agent_create", input); again != created {
		t.Fatalf("retry created another agent: %+v", again)
	}
	input.Prompt = "Replace the owner's instructions"
	if res, err := cs.CallTool(r.ctx, &mcp.CallToolParams{Name: "agent_create", Arguments: input}); err == nil && !res.IsError {
		t.Fatal("create overwrote a profile")
	}
	state := callTool[mcpserver.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID})
	if state.Session.Title != "Navi" || state.Session.Status != "idle" || len(state.Entries) != 0 {
		t.Fatalf("permanent chat: %+v", state)
	}
	manage := func(action string, definition *wire.AgentSchedule, revision *string) mcpserver.AgentScheduleResult {
		t.Helper()
		return callTool[mcpserver.AgentScheduleResult](t, r.ctx, cs, "agent_schedule", mcpserver.AgentScheduleInput{
			Machine: r.hostID, Session: created.SessionID, Action: action, Schedule: definition, Revision: revision,
		})
	}
	empty := manage("get", nil, nil)
	daily := &wire.AgentSchedule{Kind: "daily", Time: time.Now().UTC().Add(12 * time.Hour).Format("15:04"), Zone: "UTC", Task: canary}
	saved := manage("set", daily, &empty.Revision)
	if saved.Schedule == nil || *saved.Schedule != *daily || saved.NextAt == nil || saved.Revision == "" {
		t.Fatalf("daily assignment not confirmed: %+v", saved)
	}
	// A real MCP registration goes over the encrypted channel. The server delivers
	// only the timer ID; the attributed turn and its fixed prompt originate on the device.
	wakeInput.Session = created.SessionID
	at := time.Now().UTC().Add(time.Second)
	wakeInput.At = at.Format(time.RFC3339Nano)
	wake := callTool[mcpserver.AgentWakeResult](t, r.ctx, cs, "agent_wake", wakeInput)
	if wake.At == nil || !wake.At.Equal(at) {
		t.Fatalf("unconfirmed wake: %+v", wake)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := callTool[mcpserver.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID})
		if len(got.Entries) > 0 && strings.Contains(got.Entries[0].Text, "Scheduled wake from Outpost") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduled turn did not arrive: %+v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	afterWake := manage("get", nil, nil)
	if afterWake.WakeAt != nil || afterWake.Schedule == nil || *afterWake.Schedule != *daily || afterWake.Revision != saved.Revision {
		t.Fatalf("wake disturbed the standing assignment: %+v", afterWake)
	}
	if cleared := manage("cancel", nil, &saved.Revision); cleared.Schedule != nil || cleared.NextAt != nil {
		t.Fatalf("cancel kept the schedule: %+v", cleared)
	}
	once := &wire.AgentSchedule{Kind: "once", At: time.Now().Add(time.Second).Format(time.RFC3339Nano), Task: "Write today's ship report."}
	manage("set", once, nil)
	deadline = time.Now().Add(5 * time.Second)
	for {
		if current := manage("get", nil, nil); current.Schedule == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("one-time assignment never settled")
		}
		time.Sleep(50 * time.Millisecond)
	}
	history := callTool[mcpserver.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": created.SessionID})
	found := 0
	for _, entry := range history.Entries {
		if entry.Text == "Scheduled assignment from Outpost:\n\n"+once.Task {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("one-time assignment appeared %d times: %+v", found, history.Entries)
	}
	doc, err := os.ReadFile(filepath.Join(r.home, ".config", "outpost-host", "agents", created.SessionID, "AGENT.md"))
	must(t, err)
	if !strings.HasPrefix(string(doc), "You are a named agent in Outpost.") || !strings.HasSuffix(string(doc), "## Standing prompt\n\n  "+canary+"\n") || r.srv.Stats.CanaryHits.Load() != 0 {
		t.Fatal("private standing prompt failed the encrypted round trip")
	}
	delegated, err := r.dial(key, "KK")
	must(t, err)
	for _, method := range []string{"agents.saveProfile", "agents.readDefinition", "agents.saveDefinition"} {
		if err := delegated.Call(r.ctx, method, map[string]string{"id": created.SessionID}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("delegated key reached %s: %v", method, err)
		}
	}
	if err := delegated.Call(r.ctx, "agents.create", map[string]string{"id": created.SessionID, "revision": "spoof"}, nil); err == nil {
		t.Fatal("create accepted a target ID and revision")
	}
	if err := delegated.Call(r.ctx, "agents.create", map[string]string{"requestKey": "other", "name": "Other", "job": "Review", "harness": "codex", "prompt": "Review changes", "mode": "full-access"}, nil); code(err) != wire.CodeBadParams {
		t.Fatalf("delegated creation accepted owner run settings: %v", err)
	}
	delegated.Close()

	// Another OAuth client in the same sign-in session is a different key, not yet approved.
	other, err := mcp.NewClient(&mcp.Implementation{Name: "other"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{"other-client-token"}}}, nil)
	must(t, err)
	defer other.Close()
	if ms := callTool[mcpserver.Machines](t, r.ctx, other, "machines_list", map[string]any{}); ms.Machines[0].Access != mcpserver.AccessNeedsApproval {
		t.Fatalf("another client rode on the grant: %+v", ms)
	}
}
