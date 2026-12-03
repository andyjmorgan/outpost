package mcpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// publicKey answers a machine's GET /mcp/key?account=<sub>: the public half of that account's
// MCP key. A trusted browser asks the machine to turn MCP on; the machine then fetches the key
// here itself, over TLS, so neither the browser nor the relay can hand it a key of their own.
// A public key is no secret, so this needs no sign-in.
func (s *Server) publicKey(w http.ResponseWriter, r *http.Request) {
	account := r.URL.Query().Get("account")
	if account == "" || len(account) > 256 {
		http.Error(w, "account is required", http.StatusBadRequest)
		return
	}
	key, err := s.cfg.Keys.For(account)
	if err != nil {
		http.Error(w, "no key", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]string{"publicKey": hex.EncodeToString(key.Public), "clientId": ClientID(key), "name": s.cfg.GrantName})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

// access reads the account's setting from the server. It decides only what the tools say: the
// machines enforce it, each holding the account's key with exactly the scopes a trusted browser
// gave it.
func (s *Server) access(ctx context.Context, u user) (mcptools.Access, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Outpost+"/api/v1/mcp-access", nil)
	if err != nil {
		return mcptools.Access{}, err
	}
	req.Header.Set("Authorization", "Bearer "+u.Token)
	resp, err := s.http.Do(req)
	if err != nil {
		return mcptools.Access{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mcptools.Access{}, fmt.Errorf("outpost answered %d reading the MCP setting", resp.StatusCode)
	}
	var a mcptools.Access
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&a); err != nil {
		return mcptools.Access{}, err
	}
	return a, nil
}
