//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func localMCPRig(t *testing.T, home string, env func() []string) (context.Context, *agent.Agent, *localmcp.Server, func(string, any)) {
	t.Helper()
	bin, err := exec.LookPath("outpost-host")
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	state := t.TempDir()
	local := &localmcp.Server{Owner: "fixture-" + wire.NewUUID(), DeviceID: "test-machine"}
	must(t, local.Listen(localmcp.SocketPath(state)))
	base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"prompt": "You are an Outpost agent."})
	}))
	t.Cleanup(base.Close)
	a := agent.New(agent.Options{Home: home, StateDir: state, Env: env, DeviceID: local.DeviceID,
		Binary: bin, OpenURLDir: filepath.Join(state, "links"),
		LocalMCP: func() []string { return local.Launch(bin) }, PublicMCP: func() bool { return false }})
	t.Cleanup(func() { a.Shutdown(2 * time.Second) })
	local.Router, local.Hello, local.Spawns = a.Router, a.Hello, a.OpenURL
	go local.Serve(ctx)
	if local.Spawns == nil {
		t.Fatal("missing process ancestry guard")
	}
	call := func(method string, args any) {
		t.Helper()
		_, err := hostCall(t, ctx, a, method, args, "admin", "steer", "terminal")
		must(t, err)
	}
	return ctx, a, local, call
}

// The model can only learn this synthetic subject from the guarded stdio server.
// Use the same profile-save and turn handlers as the web client's agent editor.
func TestLiveGeminiLocalMCP(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_GEMINI") != "1" {
		t.Skip("requires a signed-in Antigravity CLI and outpost-host on PATH")
	}
	checkLiveLocalMCP(t, wire.HarnessAntigravity, "")
}

func TestLiveOpenCodeLocalMCP(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_OPENCODE") != "1" {
		t.Skip("set OUTPOST_LIVE_OPENCODE=1 to run the OpenCode free-provider MCP smoke test")
	}
	checkLiveLocalMCP(t, wire.HarnessOpencode, "opencode/nemotron-3.5-lightning-free")
}

func TestLivePiLocalMCP(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_PI") != "1" {
		t.Skip("set OUTPOST_LIVE_PI=1 to run the Pi MCP smoke test")
	}
	checkLiveLocalMCP(t, wire.HarnessPi, cmp.Or(os.Getenv("OUTPOST_LIVE_PI_MODEL"), "lab/qwen3.6:35b-a3b"))
}

func checkLiveLocalMCP(t *testing.T, harness wire.Harness, model string) {
	t.Helper()
	home := t.TempDir()
	ctx, a, local, call := localMCPRig(t, home, os.Environ)
	const question = "Call the outpost-local whoami MCP tool. Reply only with the subject it returns. Use no other tools."
	for _, kind := range []string{"regular", "named"} {
		id := "ses_" + string(harness) + "_local_" + kind
		if kind == "regular" {
			args, err := json.Marshal(map[string]string{"harness": string(harness), "model": model, "cwd": home, "sessionId": id, "mode": "full-access", "prompt": question})
			must(t, err)
			call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), Op: "session.start", Args: args})
		} else {
			call(wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &id, Name: wire.Ptr("MCP check"), Job: wire.Ptr("Check the local connection"),
				Harness: wire.Ptr(harness), Model: wire.Opt(model), Mode: wire.Ptr(wire.SessionModeFullAccess), Prompt: "Answer using the requested tool."})
			args, err := json.Marshal(map[string]string{"text": question})
			must(t, err)
			call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), SessionID: &id, Op: "turn.send", Args: args})
		}
		checkLocalMCPReply(t, ctx, a, id, local.Owner)
	}
}

func checkLocalMCPReply(t *testing.T, ctx context.Context, a *agent.Agent, id, subject string) {
	t.Helper()
	snap := watchSession(t, ctx, a, id, "the reply", func(snap *session.Snapshot) bool {
		if len(snap.Turns) == 1 && snap.Turns[0].Status == session.TurnCompleted {
			return true
		}
		if snap.Session.LastError != nil {
			t.Fatalf("session failed: %+v", snap.Session.LastError)
		}
		return false
	})
	var tool, reply bool
	for _, i := range snap.Items {
		if !strings.Contains(string(i.Body), subject) {
			continue
		}
		tool = tool || i.Type == "tool" && i.Status == session.ItemCompleted
		reply = reply || i.Type == "assistant_message"
	}
	if !tool || !reply {
		t.Fatalf("%s: missing whoami subject in completed tool result (%v) or assistant reply (%v)", id, tool, reply)
	}
}

// Ask each installed CLI for its own MCP inventory. Fresh CLI homes exercise only
// the injected server, and inspection never sends a prompt to a model.
func TestLiveRegularChatLocalMCPInventory(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_LOCAL_MCP") != "1" {
		t.Skip("requires claude, codex and outpost-host on PATH")
	}
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			home := t.TempDir()
			ctx, a, _, call := localMCPRig(t, home, func() []string {
				return []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
			})
			id := "ses_inventory_" + harness
			args, err := json.Marshal(map[string]string{"harness": harness, "cwd": home, "sessionId": id, "mode": "ask"})
			must(t, err)
			call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), Op: "session.start", Args: args})
			for {
				d, err := a.Sessions2.Inspect(ctx, id)
				must(t, err)
				for _, srv := range d.MCPServers {
					if srv.Name == "outpost-local" && srv.Status == "connected" && srv.Tools > 0 {
						t.Logf("%s reports %d connected Outpost tools", harness, srv.Tools)
						return
					}
				}
				select {
				case <-ctx.Done():
					t.Fatalf("missing connected outpost-local: %+v", d.MCPServers)
				case <-time.After(300 * time.Millisecond):
				}
			}
		})
	}
}
