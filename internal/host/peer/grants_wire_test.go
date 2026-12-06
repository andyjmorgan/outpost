package peer

import (
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire/sametest"
)

func TestGrantsWriteWhatTheyDid(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 11, 12, 345, time.UTC)
	for _, r := range []*Record{
		{ClientID: "c", PublicKey: "ab", Name: "Outpost MCP", Scopes: []string{ScopeView, ScopeSteer}, AddedAt: at, LastUsed: at,
			Grant: &Grant{ID: MCPGrantID, LastUsed: at.In(time.FixedZone("", 3600)), By: "browser"}},
		{ClientID: "c", PublicKey: "ab", Scopes: []string{}, AddedAt: at},
		{ClientID: "c"},
	} {
		sametest.JSON(t, "grant", r, r.wire())
	}
	for _, st := range []MCPState{
		{MCPSetting: MCPSetting{Enabled: true, Steer: true, Revision: 9}, FullAccess: true, ClientID: "c", Revision: 7, Configured: true},
		{},
	} {
		sametest.JSON(t, "MCP state", st, st.wire())
	}
}
