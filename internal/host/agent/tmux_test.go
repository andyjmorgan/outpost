//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"fmt"
	"math/rand/v2"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Every tmux here runs on its own named socket (shape-test-<rand>) under the temp home's
// TMUX_TMPDIR, so no test can see or touch the real tmux server of the machine running it. Each
// test kills only the server it started.

func privateTmux(t *testing.T, r *rig) (socket string, run func(args ...string) (string, error)) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	socket = fmt.Sprintf("shape-test-%d", rand.IntN(1_000_000_000))
	env := sealedEnv(t, r.home)
	run = func(args ...string) (string, error) {
		cmd := exec.Command("tmux", append([]string{"-L", socket}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { _, _ = run("kill-server") }) // this test's own private server only
	return socket, run
}

func TestTmuxListWithNoServerIsEmpty(t *testing.T) {
	r := start(t)
	socket, _ := privateTmux(t, r)
	var list wire.TmuxListResult
	must(t, r.host.Call(r.ctx, wire.MethodTmuxList, wire.TmuxListParams{Socket: &socket}, &list))
	if !list.Installed || list.Sessions == nil || len(list.Sessions) != 0 {
		t.Fatalf("no server: %+v", list)
	}

	// A bad socket name is refused, not passed to tmux.
	bad := "../x"
	if err := r.host.Call(r.ctx, wire.MethodTmuxList, wire.TmuxListParams{Socket: &bad}, &list); err == nil {
		t.Fatal("a bad socket name was accepted")
	}
}

func TestTerminalCommandAttachesTmuxAndKillOnlyDetaches(t *testing.T) {
	r := start(t)
	socket, run := privateTmux(t, r)
	name := fmt.Sprintf("shape-tmux-%d", rand.IntN(1_000_000_000))

	// terminal.open with a tmux argv: new-session -A creates the session and attaches.
	var term wire.TerminalOpenResult
	must(t, r.host.Call(r.ctx, wire.MethodTerminalOpen, wire.TerminalOpenParams{
		Cols: 100, Rows: 30,
		Command: []string{"tmux", "-L", socket, "new-session", "-A", "-s", name},
		Env:     map[string]*string{"TMUX": nil},
	}, &term))
	tty := r.host.Chan(term.Channel)
	must(t, tty.Send(r.ctx, []byte("echo tmux-said-$((6*7))\r")))
	_, err := tty.WaitFor(r.ctx, "tmux-said-42")
	must(t, err)

	var list wire.TmuxListResult
	waitList := func(want func(wire.TmuxListResult) bool) {
		t.Helper()
		for range 50 {
			must(t, r.host.Call(r.ctx, wire.MethodTmuxList, wire.TmuxListParams{Socket: &socket}, &list))
			if want(list) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("tmux.list: %+v", list)
	}
	waitList(func(l wire.TmuxListResult) bool {
		return len(l.Sessions) == 1 && l.Sessions[0].Name == name && l.Sessions[0].Attached == 1 && l.Sessions[0].Windows == 1
	})
	if _, err := time.Parse(time.RFC3339, list.Sessions[0].Activity); err != nil {
		t.Fatalf("activity %q: %v", list.Sessions[0].Activity, err)
	}

	// Killing the terminal (the browser leaving) ends the client only: the session stays.
	var ok wire.OkResult
	must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: term.ID}, &ok))
	waitList(func(l wire.TmuxListResult) bool {
		return len(l.Sessions) == 1 && l.Sessions[0].Name == name && l.Sessions[0].Attached == 0
	})
	if out, err := run("has-session", "-t", "="+name); err != nil {
		t.Fatalf("the session went with the client: %v %s", err, out)
	}
}

func TestTerminalCommandRunsTheArgvNotTheShell(t *testing.T) {
	r := start(t)
	var term wire.TerminalOpenResult
	must(t, r.host.Call(r.ctx, wire.MethodTerminalOpen, wire.TerminalOpenParams{
		Cols: 80, Rows: 24, Shell: wire.Ptr("/nonexistent/shell"),
		Command: []string{"sh", "-c", "echo argv:$0:$1", "one", "two words"},
	}, &term))
	out, err := r.host.Chan(term.Channel).ReadAll(r.ctx)
	must(t, err)
	if !strings.Contains(string(out), "argv:one:two words") {
		t.Fatalf("output %q", out)
	}

	// An empty program is refused.
	if err := r.host.Call(r.ctx, wire.MethodTerminalOpen, wire.TerminalOpenParams{Cols: 80, Rows: 24, Command: []string{""}}, &term); err == nil {
		t.Fatal("an empty command was accepted")
	}
}
