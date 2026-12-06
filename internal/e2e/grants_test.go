package e2e

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// keyService stands in for the Outpost MCP service's key endpoint: one key per account.
func keyService(t *testing.T, keys map[string]noiseKey) *httptest.Server {
	t.Helper()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k, ok := keys[r.URL.Query().Get("account")]
		if r.URL.Path != "/mcp/key" || !ok {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"publicKey": hex.EncodeToString(k.Public)})
	}))
	t.Cleanup(hs.Close)
	return hs
}

// A trusted browser turns the account's MCP key on, read-only or with steering, and off. The
// machine fetches the key from its own MCP service; the key reaches sessions only, cannot manage
// its own access, and loses its channels whenever the setting changes.
func TestABrowserTurnsTheMCPKeyOnAndOff(t *testing.T) {
	r := start(t)
	browser := r.signIn()
	b, err := r.dial(browser, "KK")
	must(t, err)
	defer b.Close()

	svc, _ := sc.GenerateKeypair()
	stranger, _ := sc.GenerateKeypair()
	set := func(enabled, steer bool) (peer.MCPState, error) {
		var out peer.MCPState
		err := b.Call(r.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: enabled, Steer: steer}, &out)
		return out, err
	}
	// No MCP service configured: nothing to fetch a key from.
	if _, err := set(true, false); err == nil {
		t.Fatal("MCP turned on with no MCP service configured")
	}
	// The key is the owner's ("alice"), not whatever account the service is asked about.
	r.table.MCPURL = keyService(t, map[string]noiseKey{"alice": svc, "mallory": stranger}).URL + "/mcp"
	if _, err := r.dial(svc, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("before MCP is on: %v", err)
	}
	st, err := set(true, false)
	must(t, err)
	if !st.Enabled || st.Steer || st.ClientID != sc.ClientID(svc.Public) || !st.Configured {
		t.Fatalf("after turning on: %+v", st)
	}
	if _, err := r.dial(stranger, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("another account's key was trusted: %v", err)
	}
	s, err := r.dial(svc, "KK")
	must(t, err)
	var info struct{ Scopes []string }
	must(t, s.Call(r.ctx, wire.MethodHostInfo, nil, &info))
	if !slices.Equal(info.Scopes, []string{peer.ScopeView}) {
		t.Fatalf("read-only scopes: %v", info.Scopes)
	}
	must(t, s.Call(r.ctx, wire.MethodSessionsWatch, nil, nil))
	// It reaches sessions, not the machine's files or git, and cannot steer read-only.
	for _, m := range []string{wire.MethodFilesRead, wire.MethodFilesPull, wire.MethodFilesList, wire.MethodGitDiff, wire.MethodProcessList, wire.MethodSessionSubscribe, wire.MethodSessionPage, wire.MethodCommand} {
		if err := s.Call(r.ctx, m, map[string]any{"path": "work"}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("the MCP key reached %s: %v", m, err)
		}
	}
	// It cannot read or change its own access.
	for _, m := range []string{wire.MethodGrantsList, wire.MethodMcpSet} {
		if err := s.Call(r.ctx, m, peer.MCPSetting{Enabled: true, Steer: true}, nil); code(err) != peer.CodeForbidden {
			t.Fatalf("the MCP key called %s: %v", m, err)
		}
	}
	// Nor say which other machines this one may talk to: only an owner's browser does.
	other := wire.TrustedMachine{DeviceID: "box-other", NoisePub: strings.Repeat("ab", 32), Level: wire.MachineLevelSteer}
	if err := s.Call(r.ctx, wire.MethodMachinesSet, wire.TrustedMachines{Machines: []wire.TrustedMachine{other}}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("the MCP key called machines.set: %v", err)
	}
	for what, bad := range map[string]wire.TrustedMachine{
		"this machine itself": {DeviceID: r.hostID, NoisePub: other.NoisePub, Level: other.Level},
		"a short key":         {DeviceID: "box-other", NoisePub: "abcd", Level: other.Level},
		"an unknown level":    {DeviceID: "box-other", NoisePub: other.NoisePub, Level: "admin"},
	} {
		if err := b.Call(r.ctx, wire.MethodMachinesSet, wire.TrustedMachines{Machines: []wire.TrustedMachine{bad}}, nil); err == nil {
			t.Fatalf("machines.set took %s", what)
		}
	}
	var set1 wire.TrustedMachines
	must(t, b.Call(r.ctx, wire.MethodMachinesSet, wire.TrustedMachines{Machines: []wire.TrustedMachine{other}}, &set1))
	var held wire.GrantsListResult
	must(t, b.Call(r.ctx, wire.MethodGrantsList, nil, &held))
	if len(set1.Machines) != 1 || len(held.Machines) != 1 || held.Machines[0] != other {
		t.Fatalf("machines.set: %+v, then grants.list: %+v", set1, held.Machines)
	}
	must(t, b.Call(r.ctx, wire.MethodMachinesSet, wire.TrustedMachines{Machines: []wire.TrustedMachine{}}, nil))
	// A machine that trusts none says so with an empty list: a browser reads a missing one as
	// an agent from before machines.set, and would never offer to confirm a machine to it.
	var raw map[string]json.RawMessage
	must(t, b.Call(r.ctx, wire.MethodGrantsList, nil, &raw))
	if string(raw["machines"]) != "[]" {
		t.Fatalf("grants.list with no machines: machines = %q", raw["machines"])
	}
	var list struct {
		Grants []peer.Record
		MCP    peer.MCPState
	}
	must(t, b.Call(r.ctx, wire.MethodGrantsList, nil, &list))
	if len(list.Grants) != 1 || list.Grants[0].Name != peer.MCPName || !list.MCP.Enabled || list.MCP.Steer {
		t.Fatalf("grants.list: %+v", list)
	}

	// Steering is a change of scope: channels under the old one close, and reopen with steer.
	_, err = set(true, true)
	must(t, err)
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a channel kept its old scopes")
	}
	s, err = r.dial(svc, "KK")
	must(t, err)
	must(t, s.Call(r.ctx, wire.MethodHostInfo, nil, &info))
	if !slices.Equal(info.Scopes, []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeTerminal}) {
		t.Fatalf("steer scopes: %v", info.Scopes)
	}
	// Applying the same setting again (as each browser does) leaves the open channel be.
	_, err = set(true, true)
	must(t, err)
	must(t, s.Call(r.ctx, wire.MethodSessionsWatch, nil, nil))
	// Still never the terminal: a raw CLI is a shell.
	if err := s.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: "work"}, nil); code(err) != peer.CodeForbidden {
		t.Fatalf("the MCP key spawned a CLI: %v", err)
	}

	// Off ends the open channel and refuses the next.
	st, err = set(false, true)
	must(t, err)
	if st.Enabled || st.ClientID != "" {
		t.Fatalf("after turning off: %+v", st)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the channel stayed open after MCP was turned off")
	}
	if _, err := r.dial(svc, "KK"); reason(err) != sc.ReasonUnknownClient {
		t.Fatalf("after turning off: %v", err)
	}
}

// A machine drops the time-boxed, per-sign-in grants of before when it next looks at them.
func TestOldGrantsAreDropped(t *testing.T) {
	dir := t.TempDir()
	old, _ := sc.GenerateKeypair()
	legacy := map[string]any{"peers": []map[string]any{{"clientId": sc.ClientID(old.Public), "publicKey": hex.EncodeToString(old.Public), "name": "Claude (MCP)",
		"scopes": []string{"view", "steer"}, "addedAt": time.Now(), "grant": map[string]any{"id": "sid-1", "expiresAt": time.Now().Add(24 * time.Hour), "idleSeconds": 3600, "lastUsed": time.Now()}}},
		"requests": []map[string]any{{"clientId": "x", "scope": "view", "requestedAt": time.Now()}}}
	data, _ := json.Marshal(legacy)
	must(t, os.WriteFile(filepath.Join(dir, "peers.json"), data, 0o600))
	store := &peer.Store{Dir: dir}
	if rec := store.Lookup(sc.ClientID(old.Public)); rec == nil || rec.Active(time.Now()) {
		t.Fatalf("a legacy grant is still honoured: %+v", rec)
	}
	if gone := store.Expire(time.Now()); len(gone) != 1 {
		t.Fatalf("expired %v", gone)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "peers.json"))
	var st map[string]json.RawMessage
	must(t, json.Unmarshal(after, &st))
	if string(st["peers"]) != "[]" || st["requests"] != nil {
		t.Fatalf("peers.json after migration: %s", after)
	}
}
