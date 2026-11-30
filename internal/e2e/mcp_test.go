package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/peer"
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
		t.Fatalf("%s: %+v", name, res.Content)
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
	svc, err := mcpserver.New(r.ctx, mcpserver.Config{Audience: "outpost", PublicURL: "http://mcp.test", RequiredScope: "outpost-audience", Outpost: r.url, WebURL: "https://outpost.test",
		Keys: keys, Version: "test", Verify: func(_ context.Context, token string) (mcpserver.Identity, error) {
			if token != "claude-token" && token != "claude-token-unscoped" && token != "other-client-token" {
				return mcpserver.Identity{}, errors.New("bad token")
			}
			scopes := []string{"openid", "outpost-audience"}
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
	// No token, no MCP; the challenge points at the metadata and names the scope to ask for.
	resp, err := http.Post(endpoint, "application/json", strings.NewReader(`{}`))
	must(t, err)
	resp.Body.Close()
	if ch := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != 401 || !strings.Contains(ch, `resource_metadata="http://mcp.test/.well-known/oauth-protected-resource/mcp"`) || !strings.Contains(ch, `scope="outpost-audience"`) {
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

	// The browser approves what the link names.
	key, err := keys.For("alice", "claude-dcr", "sid-claude")
	must(t, err)
	if who.KeyID != mcpserver.ClientID(key) || !strings.Contains(who.ApproveURL, hex.EncodeToString(key.Public)) {
		t.Fatalf("the approval link names another key: %+v", who)
	}
	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()
	must(t, b.Call(r.ctx, peer.MethodGrantsAdd, peer.GrantParams{PublicKey: hex.EncodeToString(key.Public), ID: who.GrantID, Name: "Claude (MCP)",
		Scopes: []string{peer.ScopeView}, ExpiresAt: time.Now().Add(time.Hour), IdleSeconds: 3600}, nil))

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

	// Another OAuth client in the same sign-in session is a different key, not yet approved.
	other, err := mcp.NewClient(&mcp.Implementation{Name: "other"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearer{"other-client-token"}}}, nil)
	must(t, err)
	defer other.Close()
	if ms := callTool[mcpserver.Machines](t, r.ctx, other, "machines_list", map[string]any{}); ms.Machines[0].Access != mcpserver.AccessNeedsApproval {
		t.Fatalf("another client rode on the grant: %+v", ms)
	}
}
