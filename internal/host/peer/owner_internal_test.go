package peer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Keys are trusted for the account the machine is enrolled to. Enrolled to another account, the
// machine forgets them all, the MCP key and its revision included; under the same account, and
// for a store written before the owner was recorded, they stay.
func TestTrustedKeysDoNotCarryOverToAnotherAccount(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		s := &Store{Dir: dir}
		browser, _ := sc.GenerateKeypair()
		service, _ := sc.GenerateKeypair()
		if _, err := s.Add(sc.ClientID(browser.Public), browser.Public, "alice's browser", AllScopes); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.SetMCP(service.Public, MCPName, []string{ScopeView, ScopeSteer, ScopeTerminal}, "browser", 7); err != nil {
			t.Fatal(err)
		}
		// A store from before the owner was recorded keeps its keys and takes the owner.
		if dropped, err := s.BindOwner("alice"); err != nil || dropped != 0 || len(s.List()) != 2 {
			t.Fatalf("first binding: dropped %d, %v, %d keys", dropped, err, len(s.List()))
		}
		// The same account again, as every start does.
		if dropped, err := s.BindOwner("alice"); err != nil || dropped != 0 || len(s.List()) != 2 || s.mcpRevision() != 7 {
			t.Fatalf("the same account: dropped %d, %v, %d keys", dropped, err, len(s.List()))
		}
		// No account named (nothing to compare): nothing changes.
		if dropped, err := s.BindOwner(""); err != nil || dropped != 0 || len(s.List()) != 2 {
			t.Fatalf("no account: dropped %d, %v", dropped, err)
		}
		// Another account.
		dropped, err := s.BindOwner("mallory")
		if err != nil || dropped != 2 || len(s.List()) != 0 || s.mcpRecord() != nil || s.mcpRevision() != 0 {
			t.Fatalf("another account: dropped %d, %v, %d keys left, MCP revision %d", dropped, err, len(s.List()), s.mcpRevision())
		}
		if s.Lookup(sc.ClientID(browser.Public)) != nil || s.Lookup(sc.ClientID(service.Public)) != nil {
			t.Fatal("a key trusted for the old account still opens a channel")
		}
		// And back: the first account's keys are not remembered.
		if dropped, err := s.BindOwner("alice"); err != nil || dropped != 0 || len(s.List()) != 0 {
			t.Fatalf("back to the first account: dropped %d, %v, %d keys", dropped, err, len(s.List()))
		}
		if dir != "" && runtime.GOOS != "windows" { // Windows keeps no permission bits
			if st, err := os.Stat(filepath.Join(dir, "peers.json")); err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("peers.json: %v, %v", st, err)
			}
		}
	}
}
