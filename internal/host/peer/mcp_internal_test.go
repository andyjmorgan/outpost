package peer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Of two changes, the later one asked wins, even when the earlier one finishes last; and the
// same setting again changes nothing.
func TestTheLaterMCPChangeWins(t *testing.T) {
	key, _ := sc.GenerateKeypair()
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("account") != "alice" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"publicKey": hex.EncodeToString(key.Public)})
	}))
	defer svc.Close()
	tb := &Table{Store: &Store{}, Owner: "alice", MCPURL: svc.URL + "/mcp"}
	ctx := context.Background()
	if err := tb.setMCP(ctx, 2, MCPSetting{}, "b"); err != nil {
		t.Fatal(err)
	}
	if err := tb.setMCP(ctx, 1, MCPSetting{Enabled: true, Steer: true}, "a"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); st.Enabled {
		t.Fatalf("an overtaken change was applied: %+v", st)
	}
	if err := tb.setMCP(ctx, 3, MCPSetting{Enabled: true}, "a"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); !st.Enabled || st.Steer || st.ClientID != sc.ClientID(key.Public) {
		t.Fatalf("after turning on: %+v", st)
	}
	before := tb.Store.Lookup(sc.ClientID(key.Public)).AddedAt
	if _, gone, err := tb.Store.SetMCP(key.Public, MCPName, []string{ScopeView}, "c", 0); err != nil || len(gone) != 0 {
		t.Fatalf("the same setting again: %v %v", gone, err)
	}
	if !tb.Store.Lookup(sc.ClientID(key.Public)).AddedAt.Equal(before) {
		t.Fatal("the same setting replaced the record")
	}
	// With the key service unreachable (here: no key for this account), a change of scope still
	// applies, with the key already held; never another account's.
	tb.Owner = "mallory"
	if err := tb.setMCP(ctx, 4, MCPSetting{Enabled: true, Steer: true}, "a"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); !st.Steer || st.ClientID != sc.ClientID(key.Public) {
		t.Fatalf("re-scoped during an outage: %+v", st)
	}
	if err := tb.setMCP(ctx, 5, MCPSetting{Enabled: true, Steer: false, Revision: 10}, "a"); err != nil {
		t.Fatal(err)
	}
	// A browser holding an older revision of the setting cannot undo a newer one.
	if err := tb.setMCP(ctx, 6, MCPSetting{Enabled: true, Steer: true, Revision: 9}, "stale"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); st.Steer || st.Revision != 10 {
		t.Fatalf("a stale revision was applied: %+v", st)
	}
	if err := tb.setMCP(ctx, 7, MCPSetting{Revision: 11}, "a"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); st.Enabled {
		t.Fatalf("a newer revision was refused: %+v", st)
	}
	// A newer revision wins even when it reaches the lock after a later-asked older one.
	tb.Owner = "alice"
	if err := tb.setMCP(ctx, 21, MCPSetting{Enabled: true, Revision: 20}, "a"); err != nil {
		t.Fatal(err)
	}
	if err := tb.setMCP(ctx, 20, MCPSetting{Revision: 21}, "b"); err != nil {
		t.Fatal(err)
	}
	if st := tb.mcpState(); st.Enabled || st.Revision != 21 {
		t.Fatalf("the newer revision lost to arrival order: %+v", st)
	}
	tb.Owner = "mallory"
	// With nothing held, a key-service failure is an error.
	if err := tb.setMCP(ctx, 8, MCPSetting{Enabled: true, Revision: 22}, "a"); err == nil {
		t.Fatal("turned on with no key")
	}
}

// Steering is the whole of acting: it carries the terminal scope, which is what putting a session
// in full access is checked against, and reading alone never does. The state says fullAccess as
// steer, for browsers from when the two were separate.
func TestMCPSteeringGrantsTerminal(t *testing.T) {
	key, _ := sc.GenerateKeypair()
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"publicKey": hex.EncodeToString(key.Public)})
	}))
	defer svc.Close()
	tb := &Table{Store: &Store{}, Owner: "alice", MCPURL: svc.URL + "/mcp"}
	ctx := context.Background()
	scopes := func() []string { return tb.Store.Lookup(sc.ClientID(key.Public)).Scopes }
	set := func(seq uint64, in MCPSetting) {
		t.Helper()
		if err := tb.setMCP(ctx, seq, in, "a"); err != nil {
			t.Fatal(err)
		}
	}
	set(1, MCPSetting{Enabled: true, Steer: true})
	if got := scopes(); !slices.Equal(got, []string{ScopeView, ScopeSteer, ScopeTerminal}) {
		t.Fatalf("steering: %v", got)
	}
	if w := tb.mcpState().wire(); !w.Steer || w.FullAccess == nil || !*w.FullAccess {
		t.Fatalf("state with steering: %+v", w)
	}
	set(2, MCPSetting{Enabled: true})
	if got := scopes(); !slices.Equal(got, []string{ScopeView}) {
		t.Fatalf("read-only: %v", got)
	}
	if w := tb.mcpState().wire(); w.Steer || w.FullAccess == nil || *w.FullAccess {
		t.Fatalf("the state must say full access is off, not leave it out: %+v", w)
	}
	// Never admin or files, whatever is asked.
	set(3, MCPSetting{Enabled: true, Steer: true})
	if got := scopes(); slices.Contains(got, ScopeAdmin) || slices.Contains(got, ScopeFiles) {
		t.Fatalf("the MCP key was given %v", got)
	}
}

// A key granted steering when full access was a separate setting holds no terminal scope on
// disk. It is read as holding it, so the machine needs no browser to apply the setting again;
// a read-only key, and a browser's key, are read as they are.
func TestASteeringGrantIsReadWithTerminal(t *testing.T) {
	p, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}), nil)
	if who := p.who(); !who.Delegated || !who.Has(ScopeTerminal) || !who.Has(ScopeSteer) {
		t.Fatalf("a steering grant: %+v", who)
	}
	p, _ = testPeer(t, grantRecord([]string{ScopeView}), nil)
	if who := p.who(); who.Has(ScopeTerminal) || who.Has(ScopeSteer) {
		t.Fatalf("a read-only grant: %+v", who)
	}
	browser := grantRecord([]string{ScopeView, ScopeSteer})
	browser.Grant = nil
	p, _ = testPeer(t, browser, nil)
	if who := p.who(); who.Delegated || who.Has(ScopeTerminal) {
		t.Fatalf("a browser key without terminal: %+v", who)
	}
}

// Even holding terminal, the MCP key reaches no shell, process or raw CLI: a delegated key is
// held to GrantMethods whatever its scopes.
func TestFullAccessGrantReachesNoShell(t *testing.T) {
	p, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer, ScopeTerminal}), nil)
	for method, scope := range methodScope {
		if scope == ScopeTerminal && p.allow(method) == nil {
			t.Errorf("a full-access MCP key may call %s", method)
		}
	}
	if err := p.allow(wire.MethodCommand); err != nil {
		t.Fatalf("command: %v", err)
	}
}

// The MCP key reaches a named agent's profile and standing prompt when it may steer, and never a
// standalone definition or deletion. The handlers hold it to the prompt alone.
func TestGrantReachesAgentProfileWithSteer(t *testing.T) {
	steer, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer}), nil)
	// agents.delete too: the handler holds a key without admin to a named agent at the revision it read.
	for _, method := range []string{wire.MethodAgentsReadDefinition, wire.MethodAgentsSaveProfile, wire.MethodAgentsDelete} {
		if err := steer.allow(method); err != nil {
			t.Errorf("a steering MCP key was refused %s: %v", method, err)
		}
	}
	full, _ := testPeer(t, grantRecord([]string{ScopeView, ScopeSteer, ScopeTerminal}), nil)
	for _, method := range []string{wire.MethodAgentsSaveDefinition} {
		if err := full.allow(method); err == nil {
			t.Errorf("a full-access MCP key may call %s", method)
		}
	}
	view, _ := testPeer(t, grantRecord([]string{ScopeView}), nil)
	for _, method := range []string{wire.MethodAgentsReadDefinition, wire.MethodAgentsSaveProfile, wire.MethodAgentsDelete} {
		if err := view.allow(method); err == nil {
			t.Errorf("a read-only MCP key may call %s", method)
		}
	}
}
