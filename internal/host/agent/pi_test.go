//go:build unix

package agent_test

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Run the same session through the host command API with the recording and, on request,
// the installed CLI pointed at a lab model.
func TestPiSessionAPI(t *testing.T) { checkPiSession(t, false) }
func TestLivePiSessionAPI(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_PI") != "1" {
		t.Skip("set OUTPOST_LIVE_PI=1 to use the real Pi CLI")
	}
	checkPiSession(t, true)
}

// fakePiEnv is an environment whose only pi is the stand-in, which logs to the returned file.
func fakePiEnv(t *testing.T, home string, extra ...string) ([]string, string) {
	dir, err := filepath.Abs("../harness/pi/testdata/fakecli")
	must(t, err)
	log := filepath.Join(t.TempDir(), "pi.log")
	return append([]string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + home, "FAKE_PI_LOG=" + log}, extra...), log
}

func checkPiSession(t *testing.T, live bool) {
	home := t.TempDir()
	env, log := os.Environ(), ""
	model := cmp.Or(os.Getenv("OUTPOST_LIVE_PI_MODEL"), "lab/qwen3.6:35b-a3b")
	if !live {
		env, log = fakePiEnv(t, home)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	a := agent.New(agent.Options{Home: home, StateDir: t.TempDir(), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	cli := a.Hello().Pi
	if cli == nil || !slices.Equal(cli.PermissionModes, []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}) {
		t.Fatalf("inventory: %+v", cli)
	}
	p := wire.HarnessParams{Harness: wire.HarnessPi}
	value, err := hostCall(t, ctx, a, wire.MethodUsageRead, p)
	must(t, err)
	if got := value.(wire.UsageReadResult); len(got.Limits) != 0 || got.Reason == nil || *got.Reason != "unsupported" {
		t.Fatalf("limits: %+v", got)
	}
	id := "ses_pi_rpc"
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
	// The stand-in picks its recording by the first word; the real CLI reads the rest.
	prompt := "Bash: use the bash tool to execute pwd exactly once. Then say done."
	cmd("session.start", map[string]any{"harness": "pi", "cwd": home, "sessionId": id, "mode": "ask", "model": model, "prompt": prompt})
	var native string
	// Bash is asked about in ask and in accept-edits, and allowed unasked in full access.
	for n, mode := range []string{"ask", "accept-edits", "full-access"} {
		if n > 0 {
			cmd("session.configure", map[string]string{"mode": mode})
			cmd("turn.send", map[string]string{"text": prompt, "messageId": wire.NewUUID()})
		}
		if mode != "full-access" {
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
		}
		snap := watch("completed turn", func(s *session.Snapshot) bool {
			return len(s.Turns) == n+1 && s.Turns[n].Status == session.TurnCompleted
		})
		if snap.Session.NativeID == nil || n > 0 && *snap.Session.NativeID != native || snap.Session.Mode != mode {
			t.Fatal("lost native conversation or mode", snap.Session)
		}
		native = *snap.Session.NativeID
		if mode == "full-access" && slices.ContainsFunc(snap.Requests, func(r *session.Request) bool { return r.TurnID == snap.Turns[n].ID }) {
			t.Fatalf("full access still asked: %+v", snap.Requests)
		}
	}
	if live {
		return
	}
	// Pi's mode is the host's policy, so changing it restarted nothing: one session process.
	data, err := os.ReadFile(log)
	must(t, err)
	if n := strings.Count(string(data), `"--append-system-prompt"`); n != 1 {
		t.Fatalf("Pi started %d times:\n%s", n, data)
	}
}

// A CLI older than the RPC the adapter speaks is listed with its version, so that it can be
// updated from here. It offers no permission modes, and a session on it is refused.
func TestOldPiOffersNoModes(t *testing.T) {
	home := t.TempDir()
	version := filepath.Join(t.TempDir(), "version")
	must(t, os.WriteFile(version, []byte("1.9.0\n"), 0o600))
	env, _ := fakePiEnv(t, home, "FAKE_PI_VERSION_FILE="+version)
	a := agent.New(agent.Options{Home: home, StateDir: t.TempDir(), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	if cli := a.Hello().Pi; cli == nil || cli.Version != "1.9.0" || len(cli.PermissionModes) != 0 {
		t.Fatalf("inventory: %+v", cli)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	id := "ses_pi_old"
	must(t, sessionCommand(t, ctx, a, id, "session.start", map[string]any{"harness": "pi", "cwd": home, "sessionId": id, "mode": "ask", "prompt": "text"}, "terminal", "steer"))
	snap := watchSession(t, ctx, a, id, "the refusal", func(s *session.Snapshot) bool { return s.Session.LastError != nil })
	if why := snap.Session.LastError.Error(); !strings.Contains(why, "1.9.1") {
		t.Fatalf("an old CLI was not refused for its version: %s", why)
	}
}
