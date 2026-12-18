package peer

import (
	"encoding/json"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The session a call to another machine is made for is this machine's word: whatever the
// caller wrote in its place is dropped.
func TestACommandToAnotherMachineCarriesThisMachinesSession(t *testing.T) {
	const mine = "agent_5c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c0075c00"
	const forged = "agent_0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef0badbeef"
	read := func(params any) map[string]any {
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	cmd := wire.Command{ID: "c1", Op: "question.answer", SessionID: wire.Ptr("navi"), CallerSession: wire.Ptr(forged)}
	got := read(attributed(cmd, mine))
	if got["callerSession"] != mine || got["id"] != "c1" || got["op"] != "question.answer" || got["sessionId"] != "navi" {
		t.Fatalf("attributed = %v", got)
	}
	// With no session attributed, or one that is no session id, the field is absent.
	for _, session := range []string{"", "navi"} {
		if got := read(attributed(cmd, session)); got["callerSession"] != nil || got["op"] != "question.answer" {
			t.Fatalf("for %q = %v", session, got)
		}
	}
}
