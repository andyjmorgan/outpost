package mcpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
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

// Access is the account's Outpost MCP setting, from Preferences.
type Access struct {
	Enabled bool `json:"enabled"`
	Steer   bool `json:"steer"`
	// FullAccess: the account lets MCP start sessions in full-access mode (Danger zone).
	FullAccess bool `json:"fullAccess"`
}

// The plain answers a tool gives when the account's setting does not allow it.
var (
	ErrMCPOff       = errors.New("Outpost MCP is turned off for this account. Turn on Allow MCP in the Outpost web app, under Preferences → Outpost MCP.")
	ErrNoFullAccess = errors.New("Outpost MCP cannot start full-access sessions for this account. Start it with ask, accept-edits or auto instead, " +
		"or ask the user to turn on Allow full access under Danger zone in Outpost Preferences.")
	ErrReadOnly = errors.New("Outpost MCP is read-only for this account, so it cannot start, message, answer or stop sessions, or create, wake or edit agents. Turn on Allow steering in the Outpost web app, under Preferences → Outpost MCP.")
)

// access reads the account's setting from the server. It decides only what the tools say: the
// machines enforce it, each holding the account's key with exactly the scopes a trusted browser
// gave it.
func (s *Server) access(ctx context.Context, u user) (Access, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Outpost+"/api/v1/mcp-access", nil)
	if err != nil {
		return Access{}, err
	}
	req.Header.Set("Authorization", "Bearer "+u.Token)
	resp, err := s.http.Do(req)
	if err != nil {
		return Access{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Access{}, fmt.Errorf("outpost answered %d reading the MCP setting", resp.StatusCode)
	}
	var a Access
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&a); err != nil {
		return Access{}, err
	}
	return a, nil
}

// gate refuses a tool the account's setting does not allow, in words a person can act on, and
// otherwise answers the setting.
func (s *Server) gate(ctx context.Context, u user, steer bool) (Access, error) {
	a, err := s.access(ctx, u)
	switch {
	case err != nil:
		return a, err
	case !a.Enabled:
		return a, ErrMCPOff
	case steer && !a.Steer:
		return a, ErrReadOnly
	}
	return a, nil
}

// needsSteer reports a machine refusing a call for want of the steer scope.
func needsSteer(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"steer" scope`)
}

// needsTerminal reports a machine refusing a full-access session for want of the terminal scope.
func needsTerminal(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == 403 && strings.Contains(rpcErr.Message, "terminal scope")
}

// noFullAccessOn is a machine that holds the key without full access: it was allowed only after
// the machine last took the setting, or the machine's Outpost predates it.
func noFullAccessOn(h relayHost) error {
	return fmt.Errorf("Outpost MCP cannot start full-access sessions on %s yet: it has not taken the Allow full access setting. "+
		"Open Preferences in the Outpost web app while it is online, and update Outpost there if it says so", h.Name)
}

// readOnlyOn is a machine that still holds the key read-only: steering was allowed only after
// it last took the setting.
func readOnlyOn(h relayHost) error {
	return fmt.Errorf("Outpost MCP is read-only on %s: it has not taken the steering setting yet. Open Preferences in the Outpost web app while it is online", h.Name)
}
