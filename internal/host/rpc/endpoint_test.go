package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A handler sees who sent the call, asked of the endpoint when the call arrives, so a key that
// changes while the channel is open is seen as it is now.
func TestAHandlerSeesItsCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := make(chan Caller, 2)
	r := NewRouter()
	r.Handle("who", func(c *Call) (any, error) { seen <- c.Caller; return struct{}{}, nil }, false)
	e := NewEndpoint(ctx, r, func(*wire.Message) error { return nil })
	now := Caller{Scopes: []string{"view", "steer"}, Delegated: true}
	e.Who = func() Caller { return now }
	call := func() Caller {
		t.Helper()
		msg, _, err := wire.NewRequest("who", nil)
		if err != nil {
			t.Fatal(err)
		}
		e.Dispatch(msg)
		select {
		case c := <-seen:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("the handler never ran")
		}
		return Caller{}
	}
	if c := call(); !c.Delegated || !c.Has("steer") || c.Has("terminal") {
		t.Fatalf("first call saw %+v", c)
	}
	now = Caller{Scopes: []string{"view", "steer", "files", "terminal", "admin"}}
	if c := call(); c.Delegated || !c.Has("terminal") {
		t.Fatalf("second call saw %+v", c)
	}
	// Without a Who hook nobody vouched for the caller, and it holds nothing.
	e.Who = nil
	if c := call(); c.Delegated || len(c.Scopes) != 0 {
		t.Fatalf("an unnamed caller was given %+v", c)
	}
}
