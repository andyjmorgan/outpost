//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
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
	"github.com/andyjmorgan/outpost/internal/host/rpc"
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
		Binary: bin, OpenURLDir: filepath.Join(state, "links"), StablePromptURL: base.URL,
		LocalMCP: func() []string { return local.Launch(bin) }, PublicMCP: func() bool { return false }})
	t.Cleanup(func() { a.Shutdown(2 * time.Second) })
	local.Router, local.Hello, local.Spawns = a.Router, a.Hello, a.OpenURL
	go local.Serve(ctx)
	if local.Spawns == nil {
		t.Fatal("missing process ancestry guard")
	}
	call := func(method string, args any) {
		t.Helper()
		handler, _, ok := a.Router.Lookup(method)
		if !ok {
			t.Fatalf("missing method %s", method)
		}
		raw, err := json.Marshal(args)
		must(t, err)
		_, err = handler(&rpc.Call{Ctx: ctx, Method: method, Params: raw, Caller: rpc.Caller{Scopes: []string{"admin", "steer", "terminal"}}})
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
	home := t.TempDir()
	ctx, a, local, call := localMCPRig(t, home, os.Environ)
	const question = "Call the outpost-local whoami MCP tool. Reply only with the subject it returns. Use no other tools."
	for _, kind := range []string{"regular", "named"} {
		id := "ses_google_local_" + kind
		if kind == "regular" {
			args, err := json.Marshal(map[string]string{"harness": "antigravity", "cwd": home, "sessionId": id, "mode": "full-access", "prompt": question})
			must(t, err)
			call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), Op: "session.start", Args: args})
		} else {
			call(wire.MethodAgentsSaveProfile, wire.AgentProfile{ID: &id, Name: wire.Ptr("MCP check"), Job: wire.Ptr("Check the local connection"),
				Harness: wire.Ptr(wire.HarnessAntigravity), Mode: wire.Ptr(wire.SessionModeFullAccess), Prompt: "Answer using the requested tool."})
			args, err := json.Marshal(map[string]string{"text": question})
			must(t, err)
			call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), SessionID: &id, Op: "turn.send", Args: args})
		}
		checkLocalMCPReply(t, ctx, a, id, local.Owner)
	}
}

func checkLocalMCPReply(t *testing.T, ctx context.Context, a *agent.Agent, id, subject string) {
	t.Helper()
	for {
		sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
		must(t, err)
		sub.Close()
		if len(snap.Turns) == 1 && snap.Turns[0].Status == session.TurnCompleted {
			var tool, reply bool
			for _, i := range snap.Items {
				if !strings.Contains(string(i.Body), subject) {
					continue
				}
				tool = tool || i.Type == "tool" && i.Status == session.ItemCompleted
				reply = reply || i.Type == "assistant_message"
			}
			if !tool || !reply {
				t.Fatalf("%s: missing whoami subject in completed tool result (%v) or Gemini reply (%v)", id, tool, reply)
			}
			return
		}
		if snap.Session.LastError != nil {
			t.Fatalf("session failed: %+v", snap.Session.LastError)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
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
