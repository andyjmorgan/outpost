//go:build unix

package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
)

// Both cases run the registered host RPC handlers with an isolated state store. The live one
// spends two short prompts of the machine's own Grok subscription, so it is asked for by name
// and still skips where grok is missing or signed out.
func TestGrokSessionAPI(t *testing.T) { checkGrokHost(t, false) }
func TestLiveGrokSessionAPI(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_GROK") != "1" {
		t.Skip("set OUTPOST_LIVE_GROK=1 to use the signed-in Grok CLI")
	}
	if _, err := exec.LookPath("grok"); err != nil {
		t.Skip("grok not installed")
	}
	home, err := os.UserHomeDir()
	must(t, err)
	if _, err := os.Stat(filepath.Join(home, ".grok", "auth.json")); err != nil {
		t.Skip("grok is not signed in")
	}
	checkGrokHost(t, true)
}

func checkGrokHost(t *testing.T, live bool) {
	home := testdir.New(t)
	env := os.Environ()
	if !live {
		dir, err := filepath.Abs("../harness/grok/testdata/fakecli")
		must(t, err)
		env = []string{"HOME=" + home, "PATH=" + dir + ":/usr/bin:/bin"}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	a := agent.New(agent.Options{Home: home, StateDir: testdir.New(t), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	hello := a.Hello().Grok
	wantModes := []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}
	if hello == nil || !slices.Equal(hello.PermissionModes, wantModes) {
		t.Fatalf("inventory: %+v", hello)
	}
	call := func(method string, args any, scopes ...string) (any, error) {
		raw, err := json.Marshal(args)
		must(t, err)
		handler, _, ok := a.Router.Lookup(method)
		if !ok {
			t.Fatalf("missing method %s", method)
		}
		return handler(&rpc.Call{Ctx: ctx, Method: method, Params: raw, Caller: rpc.Caller{Scopes: scopes}})
	}
	p := wire.HarnessParams{Harness: wire.HarnessGrok}
	v, err := call(wire.MethodModelsList, p)
	must(t, err)
	models := v.(wire.ModelsListResult).Models
	if len(models) == 0 {
		t.Fatal("empty model list")
	}
	v, err = call(wire.MethodUsageRead, p)
	must(t, err)
	limits := v.(wire.UsageReadResult).Limits
	if len(limits) == 0 {
		t.Fatal("no usage limit")
	}
	id := "ses_grok_test"
	cmd := func(op string, args map[string]any, scopes ...string) error {
		raw, err := json.Marshal(args)
		must(t, err)
		c := wire.Command{ID: wire.NewUUID(), Args: raw, Op: op}
		if op != "session.start" {
			c.SessionID = &id
		}
		_, err = call(wire.MethodCommand, c, scopes...)
		return err
	}
	// reply waits for the nth turn to complete and returns what the agent said in it.
	reply := func(n int) string {
		for {
			sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
			must(t, err)
			sub.Close()
			if snap.Session.Status == session.StatusFailed {
				t.Fatalf("session failed: %+v", snap.Session.LastError)
			}
			if len(snap.Turns) == n && snap.Turns[n-1].Status == session.TurnCompleted {
				if snap.Session.NativeID == nil {
					t.Fatal("missing Grok session id")
				}
				var said []string
				for _, item := range snap.Items {
					if item.Type == "assistant_message" && item.TurnID == snap.Turns[n-1].ID {
						said = append(said, string(item.Body))
					}
				}
				return strings.Join(said, "\n")
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for turn %d: %v", n, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	args := map[string]any{"harness": "grok", "sessionId": id, "cwd": home, "mode": "yolo"}
	if err := cmd("session.start", args, "terminal", "steer"); err == nil {
		t.Fatal("accepted unknown mode")
	}
	args["mode"] = "full-access"
	if err := cmd("session.start", args); err == nil {
		t.Fatal("accepted unprivileged full-access start")
	}

	// The fake answers "report" with the state the CLI was started and set up in.
	first, second := "report", "report"
	wantFirst, wantSecond := "launch=", "launch=acceptEdits"
	if live {
		wantFirst, wantSecond = "OUTPOST-"+wire.NewUUID()[:8], "OUTPOST-"+wire.NewUUID()[:8]
		first, second = "Reply with exactly "+wantFirst+". Use no tools.", "Reply with exactly "+wantSecond+". Use no tools."
	}
	args["mode"], args["prompt"] = "ask", first
	must(t, cmd("session.start", args, "steer"))
	if got := reply(1); !strings.Contains(got, wantFirst) {
		t.Fatalf("first turn said %q, want %q", got, wantFirst)
	}
	sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
	must(t, err)
	sub.Close()
	native := *snap.Session.NativeID

	// Accept edits is fixed when the CLI starts, so the next turn runs in a new process that
	// resumes the same conversation.
	must(t, cmd("session.configure", map[string]any{"mode": "accept-edits"}, "steer"))
	must(t, cmd("turn.send", map[string]any{"messageId": wire.NewUUID(), "text": second}, "steer"))
	if got := reply(2); !strings.Contains(got, wantSecond) {
		t.Fatalf("second turn said %q, want %q", got, wantSecond)
	}
	sub, snap, _, err = a.Sessions2.Subscribe(ctx, id, 0)
	must(t, err)
	sub.Close()
	if snap.Session.Mode != session.ModeAcceptEdits || *snap.Session.NativeID != native {
		t.Fatalf("after the mode change: mode %s, id %s (was %s)", snap.Session.Mode, *snap.Session.NativeID, native)
	}
	t.Logf("grok %s: %d models, %d limits, two turns of one conversation across a restart into accept-edits", hello.Version, len(models), len(limits))
}
