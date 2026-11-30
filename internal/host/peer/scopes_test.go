package peer_test

import (
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/peer"
)

// A new method must be given a scope on purpose; falling through to admin is a mistake to catch.
func TestEveryMethodHasAScope(t *testing.T) {
	a := agent.New(agent.Options{DeviceID: "d", Home: t.TempDir(), Env: func() []string { return nil }})
	defer a.Shutdown(0)
	for _, m := range a.Router.Methods() {
		if !peer.Listed(m) {
			t.Errorf("%s has no entry in the scope table", m)
		}
	}
}
