//go:build unix

package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Run the same session through the host command API with the recording and, on request,
// the installed CLI. Each turn explicitly chooses the free provider in the live test.
func TestOpenCodeSessionAPI(t *testing.T) { checkOpenCodeSession(t, false) }
func TestLiveOpenCodeSessionAPI(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_OPENCODE") != "1" {
		t.Skip("set OUTPOST_LIVE_OPENCODE=1 to use the real OpenCode CLI")
	}
	checkOpenCodeSession(t, true)
}

func checkOpenCodeSession(t *testing.T, live bool) {
	home := t.TempDir()
	env := os.Environ()
	model := "opencode/nemotron-3.5-lightning-free"
	if !live {
		dir, err := filepath.Abs("../harness/opencode/testdata/fakecli")
		must(t, err)
		env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + home}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	a := agent.New(agent.Options{Home: home, StateDir: t.TempDir(), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	cli := a.Hello().Opencode
	if cli == nil || !slices.Equal(cli.PermissionModes, []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}) {
		t.Fatalf("inventory: %+v", cli)
	}
	p := wire.HarnessParams{Harness: wire.HarnessOpencode}
	value, err := hostCall(t, ctx, a, wire.MethodUsageRead, p)
	must(t, err)
	if got := value.(wire.UsageReadResult); len(got.Limits) != 0 || got.Reason == nil || *got.Reason != "unsupported" {
		t.Fatalf("limits: %+v", got)
	}
	id := "ses_opencode_rpc"
	cmd := func(op string, args any) {
		t.Helper()
		must(t, sessionCommand(t, ctx, a, id, op, args, "terminal", "steer"))
	}
	watch := func(what string, condition func(*session.Snapshot) bool) *session.Snapshot {
		t.Helper()
		return watchSession(t, ctx, a, id, what, func(s *session.Snapshot) bool {
			if s.Session.LastError != nil {
				t.Fatalf("failed: %v", s.Session.LastError)
			}
			return condition(s)
		})
	}
	prompt := "Use the bash tool to execute pwd exactly once. Then say done."
	cmd("session.start", map[string]any{"harness": "opencode", "cwd": home, "sessionId": id, "mode": "ask", "model": model, "prompt": prompt})
	var native string
	for n, mode := range []string{"ask", "accept-edits"} {
		if n > 0 {
			cmd("session.configure", map[string]string{"mode": mode})
			cmd("turn.send", map[string]string{"text": prompt, "messageId": wire.NewUUID()})
		}
		var request string
		watch("permission", func(s *session.Snapshot) bool {
			for _, r := range s.Requests {
				if r.Status == session.RequestPending && r.Kind == "command" {
					request = r.ID
					return true
				}
			}
			return false
		})
		cmd("request.answer", map[string]string{"requestId": request, "decision": "accept"})
		snap := watch("completed turn", func(s *session.Snapshot) bool {
			return len(s.Turns) == n+1 && s.Turns[n].Status == session.TurnCompleted
		})
		if snap.Session.NativeID == nil || n > 0 && *snap.Session.NativeID != native || snap.Session.Mode != mode {
			t.Fatal("lost native conversation or mode", snap.Session)
		}
		native = *snap.Session.NativeID
	}
}
