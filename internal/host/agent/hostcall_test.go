//go:build unix

package agent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// hostCall runs a registered host RPC method as a caller holding scopes.
func hostCall(t *testing.T, ctx context.Context, a *agent.Agent, method string, args any, scopes ...string) (any, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	must(t, err)
	handler, _, ok := a.Router.Lookup(method)
	if !ok {
		t.Fatalf("missing method %s", method)
	}
	return handler(&rpc.Call{Ctx: ctx, Method: method, Params: raw, Caller: rpc.Caller{Scopes: scopes}})
}

// sessionCommand runs op on the session id as a caller holding scopes. A session.start names
// its session in args.
func sessionCommand(t *testing.T, ctx context.Context, a *agent.Agent, id, op string, args any, scopes ...string) error {
	t.Helper()
	raw, err := json.Marshal(args)
	must(t, err)
	c := wire.Command{ID: wire.NewUUID(), Args: raw, Op: op}
	if op != "session.start" {
		c.SessionID = &id
	}
	_, err = hostCall(t, ctx, a, wire.MethodCommand, c, scopes...)
	return err
}

// snapshot is the session as a client that subscribes now is given it.
func snapshot(t *testing.T, ctx context.Context, a *agent.Agent, id string) *session.Snapshot {
	t.Helper()
	sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
	must(t, err)
	sub.Close()
	return snap
}

// watchSession reads the session until done says it has what it was waiting for, and returns
// it as it was then. done may fail the test for a session that will never get there. When ctx
// ends first the test fails, saying what it waited for and what the session did get to.
func watchSession(t *testing.T, ctx context.Context, a *agent.Agent, id, what string, done func(*session.Snapshot) bool) *session.Snapshot {
	t.Helper()
	for {
		snap := snapshot(t, ctx, a, id)
		if done(snap) {
			return snap
		}
		select {
		case <-ctx.Done():
			// For a live run that stalled.
			for _, turn := range snap.Turns {
				t.Logf("turn %d: %s", turn.Ordinal, turn.Status)
			}
			for _, item := range snap.Items {
				t.Logf("%s %s %.200s", item.Type, item.Status, item.Body)
			}
			t.Fatalf("waiting for %s: %v", what, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
