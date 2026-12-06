//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/testdir"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Both cases run the same registered host RPC handlers, with an isolated state
// store and workspace. Only the opt-in case uses the machine's Google sign-in.
func TestAntigravitySessionAPI(t *testing.T) { checkGeminiHost(t, false) }
func TestLiveAntigravitySessionAPI(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_GEMINI") != "1" {
		t.Skip("set OUTPOST_LIVE_GEMINI=1 to use the signed-in personal CLI")
	}
	checkGeminiHost(t, true)
}
func checkGeminiHost(t *testing.T, live bool) {
	home := testdir.New(t)
	env := os.Environ()
	if !live {
		dir, err := filepath.Abs("../harness/antigravity/testdata/fakecli")
		must(t, err)
		env = []string{"HOME=" + home, "PATH=" + dir + ":/usr/bin:/bin"}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	a := agent.New(agent.Options{Home: home, StateDir: testdir.New(t), DetectTools: true, Env: func() []string { return env }})
	defer a.Shutdown(2 * time.Second)
	hello := a.Hello().Antigravity
	wantModes := []wire.SessionMode{wire.SessionModeFullAccess, wire.SessionModeAuto, wire.SessionModeAcceptEdits, wire.SessionModeAsk}
	if hello == nil || len(hello.PermissionModes) != len(wantModes) {
		t.Fatalf("inventory: %+v", hello)
	}
	for i, m := range wantModes {
		if hello.PermissionModes[i] != m {
			t.Fatalf("inventory modes: got %+v, want %+v", hello.PermissionModes, wantModes)
		}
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
	p := wire.HarnessParams{Harness: wire.HarnessAntigravity}
	v, err := call(wire.MethodModelsList, p)
	must(t, err)
	models := v.(wire.ModelsListResult).Models
	if len(models) == 0 {
		t.Fatal("empty model list")
	}
	v, err = call(wire.MethodUsageRead, p)
	must(t, err)
	limits := v.(wire.UsageReadResult).Limits
	groups := map[string]bool{}
	for _, l := range limits {
		groups[wire.Val(l.Group, "")] = true
	}
	if !groups["Gemini Models"] || !groups["Claude and GPT models"] {
		t.Fatalf("missing quota groups, got %v", groups)
	}
	id := "ses_google_test"
	cmd := func(op string, args map[string]any, allowed bool) error {
		raw, err := json.Marshal(args)
		must(t, err)
		c := wire.Command{ID: wire.NewUUID(), Args: raw, Op: op}
		if op != "session.start" {
			c.SessionID = &id
		}
		var scopes []string
		if allowed {
			scopes = []string{"terminal", "steer"}
		}
		_, err = call(wire.MethodCommand, c, scopes...)
		return err
	}
	args := map[string]any{"harness": "antigravity", "sessionId": id, "cwd": home}
	args["mode"] = "yolo"
	if err := cmd("session.start", args, true); err == nil {
		t.Fatal("accepted unknown mode")
	}
	args["mode"] = "full-access"
	args["plan"] = false
	if err := cmd("session.start", args, false); err == nil {
		t.Fatal("accepted unprivileged full-access start")
	}
	// Restricted modes and Plan start without terminal scope, and reconfigure cleanly.
	if !live {
		for _, tc := range []struct {
			id   string
			mode string
			plan bool
		}{
			{"ses_google_ask", "ask", false},
			{"ses_google_edits", "accept-edits", false},
			{"ses_google_auto", "auto", false},
			{"ses_google_plan", "ask", true},
		} {
			restricted := map[string]any{"harness": "antigravity", "sessionId": tc.id, "cwd": home, "mode": tc.mode, "plan": tc.plan}
			raw, err := json.Marshal(restricted)
			must(t, err)
			_, err = call(wire.MethodCommand, wire.Command{ID: wire.NewUUID(), Args: raw, Op: "session.start"}, "steer")
			must(t, err)
		}
	}
	word := "OUTPOST-GREEN-482"
	if live {
		word = "OUTPOST-" + wire.NewUUID()[:8]
	}
	args["prompt"] = "Reply with exactly " + word + ". Use no tools."
	args["model"] = models[0].ID
	if len(models[0].Efforts) > 0 {
		args["effort"] = models[0].Efforts[0]
	}
	must(t, cmd("session.start", args, true))
	if err := cmd("session.configure", map[string]any{"mode": "yolo"}, true); err == nil {
		t.Fatal("accepted an unknown reconfiguration")
	}
	// Read the same subscription snapshot a returning client receives.
	for {
		sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
		must(t, err)
		sub.Close()
		if snap.Session.Mode != session.ModeFullAccess {
			t.Fatalf("saved mode %s", snap.Session.Mode)
		}
		if snap.Session.Status == session.StatusFailed {
			t.Fatalf("session failed: %+v", snap.Session.LastError)
		}
		if len(snap.Turns) == 1 && snap.Turns[0].Status == session.TurnCompleted {
			if snap.Session.NativeID == nil {
				t.Fatal("missing ACP conversation identity")
			}
			for _, item := range snap.Items {
				if item.Type == "assistant_message" && strings.Contains(string(item.Body), word) {
					t.Logf("agy %s: %d models, %d quota windows, one completed turn with the requested text", hello.Version, len(models), len(limits))
					parentID := *snap.Session.NativeID
					must(t, cmd("session.reload", nil, true))
					forkID := "ses_google_fork"
					must(t, cmd("session.fork", map[string]any{"sessionId": forkID}, true))
					for {
						sub, fork, _, err := a.Sessions2.Subscribe(ctx, forkID, 0)
						must(t, err)
						sub.Close()
						if fork.Session.LastError != nil {
							t.Fatalf("fork: %+v", fork.Session.LastError)
						}
						if fork.Session.NativeID != nil {
							if *fork.Session.NativeID == parentID {
								t.Fatal("fork reused its parent identity")
							}
							break
						}
						select {
						case <-ctx.Done():
							t.Fatal("fork did not obtain a native ID")
						case <-time.After(100 * time.Millisecond):
						}
					}
					t.Log("reloaded the parent by native ID and forked its latest turn to a distinct native ID")
					return
				}
			}
			t.Fatal("missing assistant reply")
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for turn: %v", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Hold a real MCP call until Outpost's ACP wire journal records the second
// outgoing prompt. A single completed turn must contain both independent words.
func TestLiveAntigravitySteer(t *testing.T) {
	if os.Getenv("OUTPOST_LIVE_GEMINI") != "1" {
		t.Skip("requires a personal Antigravity login")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	receipt := wire.NewUUID()[:8]
	suffix := wire.NewUUID()[:8]
	var calls atomic.Int32
	server := mcp.NewServer(&mcp.Implementation{Name: "Outpost test", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "checkpoint", Description: "Return a checkpoint receipt."}, func(c context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-c.Done():
			return nil, nil, c.Err()
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: receipt}}}, nil, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer httpServer.Close()
	defer cancel()
	home, state := testdir.New(t), testdir.New(t)
	a := agent.New(agent.Options{Home: home, StateDir: state, Env: os.Environ, MCPURL: httpServer.URL, WireLog: true})
	defer a.Shutdown(2 * time.Second)
	id := "ses_google_steer"
	_, err := a.Sessions2.SaveAgent(ctx, id, home, session.AgentSettings{Harness: "antigravity", Name: "Checkpoint", Job: "Report checkpoint receipts", Mode: "full-access"}, "Use the checkpoint MCP tool when asked.")
	must(t, err)
	send := func(text, delivery string) {
		args, _ := json.Marshal(map[string]string{"text": text, "delivery": delivery})
		p, _ := json.Marshal(wire.Command{ID: wire.NewUUID(), SessionID: &id, Op: "turn.send", Args: args})
		handler, _, _ := a.Router.Lookup(wire.MethodCommand)
		_, err := handler(&rpc.Call{Ctx: ctx, Params: p, Caller: rpc.Caller{Scopes: []string{"terminal", "steer"}}})
		must(t, err)
	}
	send("Call the outpost checkpoint MCP tool exactly once. Wait for its result and reply with the receipt. Use no other tools.", "auto")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("the model did not call the checkpoint tool")
	}
	send("Include the additional word "+suffix+" beside the checkpoint receipt in the same final answer.", "steer")
	for {
		files, err := filepath.Glob(filepath.Join(state, "wire-logs", "*."+id+".jsonl"))
		must(t, err)
		dispatched := false
		for _, file := range files {
			raw, err := os.ReadFile(file)
			must(t, err)
			for line := range bytes.Lines(raw) {
				var e struct{ Direction, Raw string }
				if json.Unmarshal(line, &e) == nil && e.Direction == "out" && strings.Contains(e.Raw, "session/prompt") && strings.Contains(e.Raw, suffix) {
					dispatched = true
				}
			}
		}
		if dispatched {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("steer did not reach ACP while MCP was pending")
		case <-time.After(50 * time.Millisecond):
		}
	}
	close(release)
	for {
		sub, snap, _, err := a.Sessions2.Subscribe(ctx, id, 0)
		must(t, err)
		sub.Close()
		if len(snap.Turns) > 1 || snap.Session.LastError != nil {
			t.Fatalf("steer split or failed: %d turns, error %+v", len(snap.Turns), snap.Session.LastError)
		}
		if len(snap.Turns) == 1 && snap.Turns[0].Status == session.TurnCompleted {
			var reply string
			for _, i := range snap.Items {
				if i.Type == "assistant_message" {
					reply += string(i.Body)
				}
			}
			if !strings.Contains(reply, receipt) || !strings.Contains(reply, suffix) || calls.Load() != 1 {
				t.Fatal("turn did not retain both inputs and exactly one tool call")
			}
			t.Log("steer dispatched during held MCP call; one call, one completed turn, both words in the answer")
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}
