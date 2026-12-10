//go:build unix

package agent_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// A named agent created without a mode starts in full access where its creator may give it, and
// otherwise in the most permissive mode it may. A mode the creator names wins, and a retry finds
// the agent as it is: an agent that exists is never changed by it.
func TestAgentsCreateDefaultsToFullAccess(t *testing.T) {
	home := testdir.New(t)
	env := sealedEnv(t, home)
	a := agent.New(agent.Options{DeviceID: "dev-test", Version: "test", Home: home, StateDir: filepath.Join(home, ".config", "outpost-host"),
		DetectTools: true, Env: func() []string { return append([]string(nil), env...) }})
	defer a.Shutdown(2 * time.Second)
	handler, _, ok := a.Router.Lookup(wire.MethodAgentsCreate)
	if !ok {
		t.Fatal("agents.create is not registered")
	}
	create := func(key, mode string, scopes ...string) (wire.Session, error) {
		t.Helper()
		args := map[string]string{"name": key, "job": "Test", "harness": "codex", "prompt": "Test.", "requestKey": key}
		if mode != "" {
			args["mode"] = mode
		}
		raw, err := json.Marshal(args)
		must(t, err)
		v, err := handler(&rpc.Call{Ctx: context.Background(), Method: wire.MethodAgentsCreate, Params: raw,
			Caller: rpc.Caller{ClientID: "client", Scopes: scopes}})
		if err != nil {
			return wire.Session{}, err
		}
		return v.(wire.Session), nil
	}
	for _, c := range []struct {
		name, key, mode string
		scopes          []string
		want            wire.SessionMode
	}{
		{"allowed", "allowed", "", []string{"view", "steer", "terminal"}, wire.SessionModeFullAccess},
		{"not allowed", "not-allowed", "", []string{"view", "steer"}, wire.SessionModeAuto},
		{"explicit", "explicit", "ask", []string{"view", "steer", "terminal"}, wire.SessionModeAsk},
		{"explicit, not allowed", "explicit-edits", "accept-edits", []string{"view", "steer"}, wire.SessionModeAcceptEdits},
		{"a retry", "allowed", "", []string{"view", "steer"}, wire.SessionModeFullAccess},
	} {
		got, err := create(c.key, c.mode, c.scopes...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got.Mode != c.want {
			t.Fatalf("%s: mode %q, want %q", c.name, got.Mode, c.want)
		}
	}
	if _, err := create("refused", "full-access", "view", "steer"); err == nil {
		t.Fatal("full access named without the terminal scope")
	}
}
