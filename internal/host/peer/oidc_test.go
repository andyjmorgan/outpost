package peer

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// OIDCVerifier against a stand-in issuer: real discovery, keys and signatures.
func TestOIDCVerifier(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "jwks_uri": issuer + "/keys", "authorization_endpoint": issuer + "/auth",
			"token_endpoint": issuer + "/token", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	issuer = srv.URL

	var extra map[string]any
	mint := func(signWith *rsa.PrivateKey, iss, aud, sub, nonce string, exp time.Time) string {
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: signWith}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		if err != nil {
			t.Fatal(err)
		}
		claims := map[string]any{"iss": iss, "aud": aud, "sub": sub, "exp": exp.Unix(), "iat": time.Now().Unix(), "name": "Ann"}
		if nonce != "" {
			claims["nonce"] = nonce
		}
		for k, v := range extra {
			claims[k] = v
		}
		tok, err := jwt.Signed(signer).Claims(claims).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	ctx := context.Background()
	v := NewOIDCVerifier(ctx, issuer, "outpost")
	soon := time.Now().Add(time.Minute)

	extra = map[string]any{"azp": "outpost", "typ": "ID"}
	if _, err := v.Verify(ctx, mint(key, issuer, "outpost", "alice", "n-1", soon)); err != nil {
		t.Fatalf("the web client's identity token: %v", err)
	}
	extra = nil
	id, err := v.Verify(ctx, mint(key, issuer, "outpost", "alice", "n-1", soon))
	if err != nil || id.Subject != "alice" || id.Nonce != "n-1" || id.Name != "Ann" {
		t.Fatalf("a good token: %+v %v", id, err)
	}
	bad := map[string]string{
		"signed by another key":    mint(other, issuer, "outpost", "alice", "n-1", soon),
		"issued to another client": mint(key, issuer, "outpost-host", "alice", "n-1", soon),
		"from another issuer":      mint(key, "https://evil.example", "outpost", "alice", "n-1", soon),
		"expired":                  mint(key, issuer, "outpost", "alice", "n-1", time.Now().Add(-time.Minute)),
		"without a nonce":          mint(key, issuer, "outpost", "alice", "", soon),
		"without a subject":        mint(key, issuer, "outpost", "", "n-1", soon),
		"not a token":              "abc.def.ghi",
		"from another OAuth client": func() string {
			extra = map[string]any{"azp": "claude-dcr", "typ": "ID"}
			defer func() { extra = nil }()
			return mint(key, issuer, "outpost", "alice", "n-1", soon)
		}(),
		"an access token": func() string {
			extra = map[string]any{"azp": "outpost", "typ": "Bearer"}
			defer func() { extra = nil }()
			return mint(key, issuer, "outpost", "alice", "n-1", soon)
		}(),
		"empty": "",
	}
	for name, tok := range bad {
		if id, err := v.Verify(ctx, tok); err == nil {
			t.Errorf("a token %s verified as %+v", name, id)
		}
	}
}
