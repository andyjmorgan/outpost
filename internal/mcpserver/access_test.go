package mcpserver

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// One key per account: the same for every OAuth client and sign-in session of the account,
// different between accounts, and a working X25519 pair.
func TestOneKeyPerAccount(t *testing.T) {
	keys, err := NewKeys(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewKeys(make([]byte, 31)); err == nil {
		t.Fatal("a short secret was taken")
	}
	a1, _ := keys.For("alice")
	a2, _ := keys.For("alice")
	b, _ := keys.For("bob")
	if !bytes.Equal(a1.Public, a2.Public) || !bytes.Equal(a1.Private, a2.Private) {
		t.Fatal("the same account gave two keys")
	}
	if bytes.Equal(a1.Public, b.Public) {
		t.Fatal("two accounts share a key")
	}
	if _, err := keys.For(""); err == nil {
		t.Fatal("a key for no account")
	}
	priv, err := ecdh.X25519().NewPrivateKey(a1.Private)
	if err != nil || !bytes.Equal(priv.PublicKey().Bytes(), a1.Public) {
		t.Fatal("the public half does not match the private")
	}
	// Not a key of before, which mixed in the OAuth client and sign-in session.
	old, _ := hkdf.Key(sha256.New, bytes.Repeat([]byte{7}, 32), []byte("outpost-mcp/1"), "alice\x00claude\x00sid", 32)
	if bytes.Equal(old, a1.Private) {
		t.Fatal("the per-sign-in key is still derived")
	}
	other, _ := NewKeys(bytes.Repeat([]byte{8}, 32))
	if o, _ := other.For("alice"); bytes.Equal(o.Public, a1.Public) {
		t.Fatal("another secret gave the same key")
	}
}

// The gates follow the account's setting: off refuses everything, read-only refuses steering.
func TestGatesFollowTheSetting(t *testing.T) {
	var setting mcptools.Access
	fail := false
	outpost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/mcp-access" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if fail {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(setting)
	}))
	defer outpost.Close()
	keys, _ := NewKeys(make([]byte, 32))
	s, err := New(context.Background(), Config{Outpost: outpost.URL, Keys: keys, Verify: func(context.Context, string) (Identity, error) { return Identity{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	u := user{Token: "tok", Subject: "alice"}
	ctx := context.Background()
	for _, c := range []struct {
		setting     mcptools.Access
		read, steer error
	}{
		{mcptools.Access{}, mcptools.ErrMCPOff, mcptools.ErrMCPOff},
		{mcptools.Access{Steer: true}, mcptools.ErrMCPOff, mcptools.ErrMCPOff},
		{mcptools.Access{Enabled: true}, nil, mcptools.ErrReadOnly},
		{mcptools.Access{Enabled: true, Steer: true}, nil, nil},
	} {
		setting = c.setting
		if _, err := s.tools().Gate(ctx, u, false); !errors.Is(err, c.read) && !(err == nil && c.read == nil) {
			t.Fatalf("%+v read: %v", c.setting, err)
		}
		if _, err := s.tools().Gate(ctx, u, true); !errors.Is(err, c.steer) && !(err == nil && c.steer == nil) {
			t.Fatalf("%+v steer: %v", c.setting, err)
		}
	}
	// Not knowing the setting is not taken as on.
	fail = true
	if _, err := s.tools().Gate(ctx, u, false); err == nil {
		t.Fatal("an unreadable setting let a tool through")
	}
}

// Machines fetch an account's public key; it matches the derived key.
func TestKeyEndpoint(t *testing.T) {
	keys, _ := NewKeys(make([]byte, 32))
	s, _ := New(context.Background(), Config{Keys: keys, Verify: func(context.Context, string) (Identity, error) { return Identity{}, nil }})
	h := s.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Path+"/key", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("no account: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Path+"/key?account=alice", nil))
	var out struct{ PublicKey, ClientID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	k, _ := keys.For("alice")
	if rec.Code != 200 || out.ClientID != ClientID(k) {
		t.Fatalf("key: %d %s", rec.Code, rec.Body)
	}
}
