//go:build unix

package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/localmcp"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

func TestHandoffOffByDefault(t *testing.T) {
	r := newRig(t, true)
	r.svc.LocalMCP = func() []string { return []string{"outpost-host", "mcp"} }
	id := r.start("/handoff remote")
	rt := r.untilCalls(1)
	commands, err := r.svc.composerCommands(r.ctx, id)
	if err != nil || HasCommand(commands, handoffToken) || strings.Contains(rt.Calls()[0], "session_handoff") {
		t.Fatalf("disabled handoff: %v %v", commands, err)
	}
	if err := r.svc.Handoff(r.ctx, id, func(wire.Session, func() error) error {
		t.Fatal("disabled handoff reached destination")
		return nil
	}); err == nil {
		t.Fatal("disabled handoff accepted")
	}
}

func TestHandoffGuard(t *testing.T) {
	for _, test := range []string{"success", "ordinary prompt", "failure", "queued", "steer", "while preparing", "turn interrupted"} {
		t.Run(test, func(t *testing.T) {
			r := newRig(t, true)
			r.svc.AgentMigration = func() bool { return true }
			r.svc.LocalMCP = func() []string { return []string{"outpost-host", "mcp"} }
			prompt := "/handoff remote"
			if test == "ordinary prompt" {
				prompt = "hello"
			}
			id := r.start(prompt)
			rt := r.untilCalls(1)
			commands, err := r.svc.composerCommands(r.ctx, id)
			if err != nil || !HasCommand(commands, handoffToken) {
				t.Fatalf("missing composer command: %v %v", commands, err)
			}
			if test != "ordinary prompt" && !strings.Contains(rt.Calls()[0], "outpost-local.session_handoff") {
				t.Fatal("missing handoff instructions")
			}
			rt.events <- AdapterEvent{Kind: EventTurnStarted}
			r.until(id, "running", func(s *Session) bool { return s.Status == StatusRunning })
			send := func(delivery string) {
				r.must(r.cmd(id, "turn.send", map[string]any{"text": "wait", "delivery": delivery}))
			}
			err = r.svc.Handoff(r.ctx, id, func(src wire.Session, check func() error) error {
				if test == "ordinary prompt" || src.ID != id {
					t.Fatal("unrequested handoff")
				}
				if test == "failure" {
					return errors.New("offline")
				}
				if test == "while preparing" {
					send("queue")
				}
				return check()
			})
			failed := test == "ordinary prompt" || test == "failure" || test == "while preparing"
			if (err != nil) != failed {
				t.Fatalf("handoff: %v", err)
			}
			if test == "steer" {
				send("steer")
				r.untilCalls(2)
			}
			if test == "queued" {
				send("queue")
			}
			if s, _ := r.store.Session(r.ctx, id); s.ArchivedAt != nil {
				t.Fatal("source closed during tool call")
			}
			status := TurnCompleted
			if test == "turn interrupted" {
				status = TurnInterrupted
			}
			rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: status}
			if test == "success" {
				r.until(id, "automatic completion", func(s *Session) bool { return s.ArchivedAt != nil })
				return
			}
			if test == "queued" || test == "while preparing" {
				r.untilCalls(2)
			} else {
				r.until(id, "turn ended", func(s *Session) bool { return s.ActiveTurnID == nil })
			}
			done := make(chan struct{})
			l := r.svc.session(id)
			l.mu.Lock()
			l.effects.push(func() { close(done) })
			l.mu.Unlock()
			<-done
			if s, _ := r.store.Session(r.ctx, id); s.ArchivedAt != nil {
				t.Fatal("source closed despite changed state")
			}
		})
	}
}

type handoffCLI struct{ *fake }

func (handoffCLI) Harness() string { return "codex" }

// Two real session stores, RPC routers and Git repositories with a stand-in CLI.
type handoffMachines struct {
	mcptools.Backend
	source, remote *localmcp.Server
}

func (handoffMachines) Caller(*mcp.CallToolRequest) (mcptools.Caller, error) { return struct{}{}, nil }
func (handoffMachines) Access(context.Context, mcptools.Caller) (mcptools.Access, error) {
	return mcptools.Access{Enabled: true, Steer: true}, nil
}
func (handoffMachines) Hosts(context.Context, mcptools.Caller) ([]mcptools.Host, error) {
	return []mcptools.Host{{ID: "source"}, {ID: "remote"}}, nil
}
func (b handoffMachines) Dial(_ context.Context, _ mcptools.Caller, h mcptools.Host) (mcptools.Conn, string, error) {
	if h.ID == "source" {
		return b.source.Dial(), mcptools.AccessGranted, nil
	}
	return b.remote.Dial(), mcptools.AccessGranted, nil
}
func (handoffMachines) GroupsList(context.Context, mcptools.Caller) (wire.GroupsListResult, error) {
	return wire.GroupsListResult{}, nil
}

func TestHandoffAcrossMachines(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires git")
	}
	for _, scenario := range []string{"existing clone", "published", "branch advanced"} {
		t.Run(scenario, func(t *testing.T) { exerciseHandoff(t, scenario) })
	}
}

func exerciseHandoff(t *testing.T, scenario string) {
	home := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = home
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	source, dest := filepath.Join(home, "source"), filepath.Join(home, "remote")
	git("init", "-b", "transfer", source)
	git("-C", source, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "checkpoint")
	head := git("-C", source, "rev-parse", "HEAD")
	args := map[string]any{"machine": "remote", "branch": "transfer", "commit": head, "prompt": "Run the remaining tests."}
	if scenario == "existing clone" {
		git("clone", source, dest)
		args["folder"] = dest
	} else {
		args["github"] = "org/repo"
		git("clone", "--bare", source, filepath.Join(home, "org", "repo.git"))
		if scenario == "branch advanced" {
			git("-C", source, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "later")
			git("-C", source, "push", filepath.Join(home, "org", "repo.git"), "transfer")
			git("-C", source, "switch", "-c", "saved")
			git("-C", source, "branch", "-f", "transfer", head)
			git("-C", source, "switch", "transfer")
		}
	}
	makeHost := func(id string) (*rig, *localmcp.Server) {
		r := newRig(t, true)
		r.svc.AddProfile("", handoffCLI{r.fake})
		r.svc.AgentMigration = func() bool { return true }
		r.svc.LocalMCP = func() []string { return []string{"outpost-host", "mcp"} }
		g := gitops.Service{Fence: fence.New(home), Env: os.Environ, GitHubBase: "file://" + home,
			GitHubToken: func(context.Context, string) (string, error) { return "test", nil }}
		r.svc.PrepareGitHub = g.PrepareGitHub
		r.svc.GitHubFolder = g.GitHubFolder
		r.svc.Prepare = g.PrepareWorktree
		router := rpc.NewRouter()
		g.Register(router)
		r.svc.Register(router)
		return r, &localmcp.Server{DeviceID: id, Router: router, Hello: func() wire.HostHelloParams {
			return wire.HostHelloParams{Capabilities: []string{"session.github"}, Codex: &wire.ToolVersion{Version: "1"}}
		}, Logf: t.Logf}
	}
	a, local := makeHost("source")
	b, remote := makeHost("remote")
	a.must(a.cmd("", "session.start", map[string]any{"sessionId": "chat", "harness": "codex", "cwd": source, "mode": ModeFullAccess, "prompt": "/handoff remote"}))
	rt := a.untilCalls(1)
	rt.events <- AdapterEvent{Kind: EventTurnStarted}
	a.until("chat", "running", func(s *Session) bool { return s.Status == StatusRunning })
	tools := mcptools.New(handoffMachines{source: local, remote: remote}, "https://example.com", "test", mcptools.LocalName)
	tools.LocalTarget = func() (string, string, bool) { return "source", "chat", true }
	tools.Handoff = func(ctx context.Context, send func(wire.Session, func() error) error) error {
		return a.svc.Handoff(ctx, "chat", send)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := tools.Server(mcptools.Device, nil).Connect(a.ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(a.ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func() *mcp.CallToolResult {
		res, err := cs.CallTool(a.ctx, &mcp.CallToolParams{Name: "session_handoff", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	dirty := filepath.Join(source, "untracked")
	if err := os.WriteFile(dirty, []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := call(); !res.IsError || b.fake.last() != nil {
		t.Fatal("dirty source handed off")
	}
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	if scenario == "branch advanced" {
		res := call()
		if !res.IsError || b.fake.last() != nil || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "expected branch") {
			t.Fatalf("expected commit mismatch, got %+v", res)
		}
		return
	}
	result := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, err := cs.CallTool(a.ctx, &mcp.CallToolParams{Name: "session_handoff", Arguments: args})
		if err != nil {
			t.Error(err)
		}
		result <- res
	}()
	target := b.untilCalls(1)
	if !wire.IsOpaqueSessionID(target.session.ID) || target.session.Mode != ModeFullAccess || target.session.Cwd == dest || git("-C", target.session.Cwd, "rev-parse", "HEAD") != head || !strings.Contains(target.Calls()[0], "Run the remaining tests.") {
		t.Fatalf("destination %v %v", target.session, target.Calls())
	}
	target.events <- AdapterEvent{Kind: EventTurnStarted}
	res := <-result
	if res == nil || res.IsError {
		t.Fatalf("handoff: %+v", res)
	}
	data, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(data), "/machines/remote/sessions/"+target.session.ID) {
		t.Fatalf("missing link: %s", data)
	}
	rt.events <- AdapterEvent{Kind: EventTurnEnded, Status: TurnCompleted}
	a.until("chat", "source completion", func(s *Session) bool { return s.ArchivedAt != nil })
}
