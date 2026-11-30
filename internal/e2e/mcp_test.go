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
	svc, err := mcpserver.New(r.ctx, mcpserver.Config{Audience: "outpost", PublicURL: "http://mcp.test", Outpost: r.url, WebURL: "https://outpost.test",
		Keys: keys, Version: "test", Verify: func(_ context.Context, token string) (mcpserver.Identity, error) {
			if token != "claude-token" {
				return mcpserver.Identity{}, errors.New("bad token")
			}
			return mcpserver.Identity{Subject: "alice", Session: "sid-claude", Name: "Alice", Expiry: time.Now().Add(time.Hour)}, nil
		}})
	must(t, err)
	hs := httptest.NewServer(svc.Handler())
	defer hs.Close()

	// No token, no MCP.
	if _, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(r.ctx, &mcp.StreamableClientTransport{Endpoint: hs.URL}, nil); err == nil {
		t.Fatal("connected without a token")
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: hs.URL, HTTPClient: &http.Client{Transport: bearer{"claude-token"}}}, nil)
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
	key, err := keys.For("alice", "sid-claude")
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
}
