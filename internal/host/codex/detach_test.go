package codex

import (
	"errors"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

type nopSender struct{}

func (nopSender) Notify(string, any) error { return nil }

// codex.detach from one connection must not close an app-server another connection attached,
// even when the two happen to use the same channel id.
func TestDetachOnlyTheCallersAttachment(t *testing.T) {
	mine, theirs := channel.NewMux(nopSender{}), channel.NewMux(nopSender{})
	a := &attachment{mux: theirs}
	s := &Service{attaches: map[attachKey]*attachment{{theirs, 1}: a}}
	_, err := s.Detach(&rpc.Call{Mux: mine}, &wire.CodexDetachParams{Channel: 1})
	var we *wire.Error
	if !errors.As(err, &we) || we.Code != wire.CodeNotFound {
		t.Fatalf("detach from another connection: %v", err)
	}
	if s.attaches[attachKey{theirs, 1}] != a {
		t.Fatal("the other connection's attachment was dropped")
	}
}
