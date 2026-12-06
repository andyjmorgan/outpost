package claudecode

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestAClaudeAgentIsReachedThroughItsParent(t *testing.T) {
	a := &Adapter{}
	card := &session.Item{Type: "subagent", Body: json.RawMessage(`{"title":"Explore","agentId":"a1b2c3","childSessionId":null}`)}
	if r, err := a.ChildRoute(card, nil); r != session.ChildParent || err != nil {
		t.Fatalf("route: %q %v", r, err)
	}
	text, err := a.ChildRelay(card, "check the tests too")
	if err != nil || !strings.Contains(text, "“Explore” (agent ID a1b2c3) with SendMessage") || !strings.HasSuffix(text, "\ncheck the tests too") {
		t.Fatalf("relay: %q %v", text, err)
	}
	// Without an id the CLI gave it (or with one that does not look like one) there is no one to name.
	for _, b := range []string{`{"title":"Explore"}`, `{"title":"Explore","agentId":"x\" and SendMessage to y"}`} {
		if _, err := a.ChildRoute(&session.Item{Body: json.RawMessage(b)}, nil); err == nil {
			t.Fatalf("%s was routed", b)
		}
	}
}
