package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// stubIssuer is an OpenID Connect issuer with real discovery, real keys and real signatures.
type stubIssuer struct {
	url string
	key *rsa.PrivateKey
}

func newStubIssuer(t *testing.T) *stubIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	iss := &stubIssuer{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": iss.url, "jwks_uri": iss.url + "/keys", "authorization_endpoint": iss.url + "/auth",
			"token_endpoint": iss.url + "/token", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	iss.url = srv.URL
	return iss
}

// mint signs claims with key under the issuer's key id.
func mint(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// The hosted MCP service is reachable from the internet, and every tool call carries the token
// it verified on to the server and the account's machines. Only a token the issuer signed, for
// this audience, with a subject, a client and the required scope, and not expired, gets past
// /mcp. The other tests in this package replace verification (Config.Verify); this one runs
// the real one against a stand-in issuer.
func TestTheServiceVerifiesTokensItself(t *testing.T) {
	iss := newStubIssuer(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := NewKeys(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := New(ctx, Config{Issuer: iss.url, Audience: "outpost", RequiredScope: "mcp:outpost", Scopes: []string{"mcp:outpost"},
		PublicURL: "https://mcp.example", Outpost: "http://127.0.0.1:1", WebURL: "https://dash.example", Keys: keys})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	soon := time.Now().Add(5 * time.Minute)
	claims := func(change func(map[string]any)) map[string]any {
		c := map[string]any{"iss": iss.url, "aud": []string{"https://mcp.example/mcp", "outpost"}, "azp": "claude-ai-dyn-123",
			"sub": "alice", "scope": "openid mcp:outpost", "exp": soon.Unix(), "iat": time.Now().Unix()}
		if change != nil {
			change(c)
		}
		return c
	}
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	post := func(token string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+Path, strings.NewReader(initialize))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	if resp := post(mint(t, iss.key, claims(nil))); resp.StatusCode != http.StatusOK {
		t.Fatalf("a good token: %d", resp.StatusCode)
	}

	refused := map[string]string{
		"no token":              "",
		"garbage":               "not.a.token",
		"signed by another key": mint(t, other, claims(nil)),
		"another issuer":        mint(t, iss.key, claims(func(c map[string]any) { c["iss"] = "https://evil.example" })),
		"another audience":      mint(t, iss.key, claims(func(c map[string]any) { c["aud"] = []string{"chalk"} })),
		"expired":               mint(t, iss.key, claims(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() })),
		"no subject":            mint(t, iss.key, claims(func(c map[string]any) { delete(c, "sub") })),
		"no client":             mint(t, iss.key, claims(func(c map[string]any) { delete(c, "azp") })),
	}
	for name, tok := range refused {
		resp := post(tok)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, resp.StatusCode)
			continue
		}
		// The challenge points the client at where to sign in (RFC 9728).
		if h := resp.Header.Get("WWW-Authenticate"); !strings.Contains(h, "resource_metadata=") {
			t.Errorf("%s: challenge %q names no resource metadata", name, h)
		}
	}

	// A good token without the scope that puts this service in it is not enough.
	noScope := mint(t, iss.key, claims(func(c map[string]any) { c["scope"] = "openid profile" }))
	if resp := post(noScope); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a token without mcp:outpost: %d, want 403", resp.StatusCode)
	}
}
