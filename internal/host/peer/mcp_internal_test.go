package peer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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
