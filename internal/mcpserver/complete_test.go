package mcpserver

import (
	"errors"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The machine's refusals to complete a session come back as plain words.
func TestCompleteRefusalsArePlain(t *testing.T) {
	for msg, want := range map[string]string{
		"a named agent keeps its permanent chat; use Edit agent to change its profile": "named agent's permanent chat",
		"cancel worktree setup first": "still being set up",
		"session not found":           "session not found",
	} {
		got := completeRefusal(&wire.Error{Code: 409, Message: msg})
		if got == nil || !strings.Contains(got.Error(), want) {
			t.Errorf("%q: got %v, want %q", msg, got, want)
		}
	}
	if completeRefusal(nil) != nil {
		t.Error("no error became one")
	}
	other := errors.New("dial failed")
	if completeRefusal(other) != other {
		t.Error("an error that is not the machine's was changed")
	}
}
