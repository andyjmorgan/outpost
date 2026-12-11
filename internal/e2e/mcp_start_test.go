package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcpserver"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	"github.com/andyjmorgan/outpost/internal/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func startMCP(t *testing.T, r *rig) *mcp.ClientSession {
	t.Helper()
	keys, err := mcpserver.NewKeys(make([]byte, 32))
	must(t, err)
	svc, err := mcpserver.New(r.ctx, mcpserver.Config{Outpost: r.url, Keys: keys, Verify: func(context.Context, string) (mcpserver.Identity, error) {
		return mcpserver.Identity{Subject: "alice", Client: "mcp-test", Expiry: time.Now().Add(time.Hour)}, nil
	}})
	must(t, err)
	hs := httptest.NewServer(svc.Handler())
	t.Cleanup(hs.Close)
	r.table.MCPURL = hs.URL + mcpserver.Path
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(r.ctx,
		&mcp.StreamableClientTransport{Endpoint: r.table.MCPURL, HTTPClient: &http.Client{Transport: bearer{"mcp-token"}}}, nil)
	must(t, err)
	t.Cleanup(func() { cs.Close() })
	req, _ := http.NewRequestWithContext(r.ctx, http.MethodPut, r.url+"/api/v1/preferences", strings.NewReader(`{"mcp":true,"mcpSteer":true}`))
	req.Header.Set("Authorization", "Bearer web")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preferences: %d", resp.StatusCode)
	}
	b, err := r.dial(r.signIn(), "KK")
	must(t, err)
	defer b.Close()
	must(t, b.Call(r.ctx, wire.MethodMcpSet, peer.MCPSetting{Enabled: true, Steer: true}, nil))
	return cs
}

// Every checkout and harness is disposable. Only GitHub's git transport is replaced by a
// local bare repository: MCP HTTP, account gates, encrypted relay, session.start, the
// host's preparation and its authenticated github.token request all run for real.
func TestMCPSessionStartGitHubAndFolders(t *testing.T) {
	goldenBin(t)
	var git *gitops.Service
	var tokens atomic.Int32
	r := start(t, func(a *agent.Agent, c *conn.Client, srv *server.Server) {
		srv.Features = server.Features{server.FeatureGitHub: true}
		srv.GitHub = &server.GitHub{}
		must(t, srv.Devices.(server.GitHubStore).SetGitHubAccount(context.Background(), "dev", &server.GitHubAccount{Login: "fixture", Token: "fixture-token"}))
		home := a.Hello().Home
		git = &gitops.Service{Fence: fence.New(home), GitHubBase: "file://" + filepath.Join(home, "remote")}
		git.GitHubToken = func(ctx context.Context, repo string) (string, error) {
			tokens.Add(1)
			token, err := c.GitHubToken(ctx, repo)
			if err == nil && (token != "fixture-token" || repo != "acme/widget") {
				t.Errorf("unexpected token request for %q", repo)
			}
			return token, err
		}
		a.SetGitHubToken(c.GitHubToken)
		a.Sessions2.PrepareGitHub = git.PrepareGitHub
		a.Sessions2.GitHubFolder = git.GitHubFolder
		a.Sessions2.DiscardGitHub = git.DiscardGitHub
	})
	cs := startMCP(t, r)
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	work := filepath.Join(r.home, "work")
	remote := filepath.Join(r.home, "remote", "acme", "widget.git")
	runGit(r.home, "init", "-q", "--bare", "-b", "main", remote)
	runGit(work, "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(work, "fixture.txt"), []byte("base"), 0o600))
	runGit(work, "add", ".")
	runGit(work, "commit", "-qm", "base")
	base := runGit(work, "rev-parse", "HEAD")
	runGit(work, "remote", "add", "origin", remote)
	runGit(work, "push", "-qu", "origin", "main")
	runGit(work, "switch", "-qc", "release/selected")
	must(t, os.WriteFile(filepath.Join(work, "fixture.txt"), []byte("source branch"), 0o600))
	runGit(work, "commit", "-qam", "source")
	source := runGit(work, "rev-parse", "HEAD")
	runGit(work, "push", "-q", "origin", "release/selected")
	runGit(work, "switch", "-q", "main")

	for _, tc := range []struct{ name, folder, github, from, branch, commit string }{
		{"folder", work, "", "", "", base},
		{"worktree", work, "", "", "local-default", base},
		{"local revision", work, "", "release/selected", "local-source", source},
		{"published", work, "", "published main", "local-published", base},
		{"github", "", " acme/widget ", " release/selected ", " feature/mcp ", source},
		{"reuse clone", "", "acme/widget", "main", "feature/second", base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := mcptools.SessionStartInput{Machine: r.hostID, Agent: " CLAUDE ", Folder: tc.folder, GitHub: tc.github, From: tc.from, Branch: tc.branch, Prompt: "hello", Name: "Fixture"}
			got := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_start", in)
			deadline := time.Now().Add(10 * time.Second)
			for got.Session.SetupPhase != "" && time.Now().Before(deadline) {
				if got.Session.SetupPhase == "failed" {
					t.Fatalf("preparation failed: %+v", got)
				}
				time.Sleep(20 * time.Millisecond)
				got = callTool[mcptools.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": got.Session.ID})
			}
			if got.Session.SetupPhase != "" || got.Error != "" || got.Session.Title != "Fixture" {
				t.Fatalf("start: %+v", got)
			}
			cwd := work
			if tc.branch != "" {
				repo := work
				if tc.github != "" {
					repo = git.GitHubFolder("acme/widget")
				}
				cwd = filepath.Join(repo, gitops.WorktreesDir, filepath.Base(strings.TrimSpace(tc.branch)))
				if got.Session.Branch != strings.TrimSpace(tc.branch) {
					t.Fatalf("new branch: %q", got.Session.Branch)
				}
			}
			if got.Session.Cwd != cwd || runGit(cwd, "rev-parse", "HEAD") != tc.commit {
				t.Fatalf("wrong checkout: %+v", got.Session)
			}
			if runGit(work, "branch", "--show-current") != "main" || runGit(work, "rev-parse", "HEAD") != base {
				t.Fatal("changed the original checkout")
			}
			// Default Ask still applies after GitHub preparation, and the draft became a turn.
			b, err := r.dial(r.signIn(), "KK")
			must(t, err)
			defer b.Close()
			var state wire.SessionSubscribeResult
			must(t, b.Call(r.ctx, wire.MethodSessionSubscribe, map[string]string{"sessionId": got.Session.ID}, &state))
			if state.Snapshot == nil || state.Snapshot.Session.Mode != "ask" || len(state.Snapshot.Turns) != 1 {
				t.Fatalf("draft/permissions: %+v", state.Snapshot)
			}
		})
	}
	if tokens.Load() != 2 {
		t.Fatalf("authenticated token requests: %d", tokens.Load())
	}
	config, err := os.ReadFile(filepath.Join(git.GitHubFolder("acme/widget"), ".git", "config"))
	must(t, err)
	if strings.Contains(string(config), "fixture-token") || strings.Contains(string(config), "extraHeader") {
		t.Fatal("persisted a credential in the clone")
	}
	for _, tc := range []struct{ from, branch string }{
		{"missing-source", "missing-source"},
		{"published main", "published-is-not-a-github-branch"},
		{source, "commit-is-not-a-github-branch"},
		{"main", "invalid..branch"},
		{"main", "feature/mcp"}, // already created above
	} {
		failed := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_start", mcptools.SessionStartInput{Machine: r.hostID, Agent: "claude", GitHub: "acme/widget", From: tc.from, Branch: tc.branch, Prompt: "must not run"})
		for deadline := time.Now().Add(5 * time.Second); failed.Session.SetupPhase != "failed" && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
			failed = callTool[mcptools.SessionRead](t, r.ctx, cs, "session_read", map[string]string{"machine": r.hostID, "session": failed.Session.ID})
		}
		if failed.Session.SetupPhase != "failed" || len(failed.Entries) != 0 {
			t.Fatalf("invalid source/new branch started work: %+v", failed)
		}
	}
	// An absent sign-in remains a preparation failure, never an unauthenticated fallback.
	_, err = r.srv.Devices.(server.GitHubStore).RemoveGitHubAccount(r.ctx, "dev")
	must(t, err)
	failed := callTool[mcptools.SessionRead](t, r.ctx, cs, "session_start", mcptools.SessionStartInput{Machine: r.hostID, Agent: "claude", GitHub: "acme/widget", From: "main", Branch: "no-sign-in", Prompt: "hello"})
	if failed.Session.SetupPhase != "failed" || !strings.Contains(failed.Session.LastError, "GitHub") {
		t.Fatalf("missing sign-in: %+v", failed)
	}
}

func TestMCPSessionStartInvalidOptions(t *testing.T) {
	r := start(t)
	cs := startMCP(t, r)
	base := mcptools.SessionStartInput{Machine: r.hostID, Agent: "codex", Folder: filepath.Join(r.home, "work"), Prompt: "hello"}
	for _, tc := range []struct {
		name string
		edit func(*mcptools.SessionStartInput)
		want string
	}{
		{"no source", func(i *mcptools.SessionStartInput) { i.Folder = "" }, "folder is a full path"},
		{"relative folder", func(i *mcptools.SessionStartInput) { i.Folder = "work" }, "folder is a full path"},
		{"both sources", func(i *mcptools.SessionStartInput) { i.GitHub = "acme/widget" }, "either folder or github"},
		{"bad repo", func(i *mcptools.SessionStartInput) { i.Folder, i.GitHub = "", "https://github.com/acme/widget" }, "owner/name"},
		{"path traversal", func(i *mcptools.SessionStartInput) { i.Folder, i.GitHub = "", "acme/.." }, "owner/name"},
		{"missing from", func(i *mcptools.SessionStartInput) { i.Folder, i.GitHub, i.Branch = "", "acme/widget", "topic" }, "github needs from"},
		{"missing branch", func(i *mcptools.SessionStartInput) { i.Folder, i.GitHub, i.From = "", "acme/widget", "main" }, "github needs from"},
		{"from alone", func(i *mcptools.SessionStartInput) { i.From = "main" }, "from needs branch"},
		{"empty prompt", func(i *mcptools.SessionStartInput) { i.Prompt = "  " }, "first prompt"},
		{"bad permissions", func(i *mcptools.SessionStartInput) { i.Permissions = "admin" }, "permissions is one of"},
		{"no such agent", func(i *mcptools.SessionStartInput) { i.Agent = "gemini" }, "claude, codex, antigravity, grok, opencode or pi"},
		// The optional harnesses are disabled.
		{"opencode switched off", func(i *mcptools.SessionStartInput) { i.Agent = "opencode" }, "OpenCode is not turned on"},
		{"pi switched off", func(i *mcptools.SessionStartInput) { i.Agent = "pi" }, "Pi is not turned on"},
		{"grok switched off", func(i *mcptools.SessionStartInput) { i.Agent = "grok" }, "Grok is not turned on"},
		{"unsupported host", func(i *mcptools.SessionStartInput) {
			i.Folder, i.GitHub, i.From, i.Branch = "", "acme/widget", "main", "topic"
		}, "update Outpost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.edit(&in)
			if msg := toolError(t, r.ctx, cs, "session_start", in); !strings.Contains(msg, tc.want) {
				t.Fatalf("got %q, want %q", msg, tc.want)
			}
		})
	}
	if msg := toolError(t, r.ctx, cs, "agent_create", mcptools.AgentCreateInput{Machine: r.hostID, Name: "Helper", Job: "Tests", Harness: "opencode", Prompt: "Test"}); !strings.Contains(msg, "OpenCode is not turned on") {
		t.Fatal(msg)
	}
	if msg := toolError(t, r.ctx, cs, "agent_create", mcptools.AgentCreateInput{Machine: r.hostID, Name: "Helper", Job: "Tests", Harness: "pi", Prompt: "Test"}); !strings.Contains(msg, "Pi is not turned on") {
		t.Fatal(msg)
	}
	if sessions := callTool[mcptools.Sessions](t, r.ctx, cs, "sessions_list", map[string]any{}); len(sessions.Sessions) != 0 {
		t.Fatal("invalid options started a session")
	}
}
