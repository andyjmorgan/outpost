package mcpserver

import (
	"context"
	"encoding/json"
	"github.com/andyjmorgan/outpost/internal/mcptools"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGitHubDiscoveryThroughMCP(t *testing.T) {
	ctx := context.Background()
	enabled, status, calls := true, http.StatusOK, 0
	repo := `{"fullName":"acme/widget","defaultBranch":"main","private":true,"pushedAt":"2026-12-01T00:00:00Z"}`
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer caller-token" {
			t.Error("did not forward the caller's Outpost token")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/v1/mcp-access" {
			json.NewEncoder(w).Encode(mcptools.Access{Enabled: enabled}) // read-only is sufficient
			return
		}
		calls++
		if status != http.StatusOK {
			http.Error(w, "private upstream detail", status)
			return
		}
		switch r.URL.Path {
		case "/api/v1/github/repos":
			if r.URL.Query().Get("q") != "acme/wid & more" {
				t.Errorf("query was not preserved: %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"repos":[` + repo + `]}`))
		case "/api/v1/github/branches":
			if r.URL.Query().Get("repo") != "acme/widget" {
				t.Errorf("repo was not preserved: %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"repo":` + repo + `,"branches":["main","release/next"]}`))
		default:
			t.Errorf("unexpected endpoint: %s", r.URL)
		}
	}))
	defer cp.Close()
	s, err := New(ctx, Config{Outpost: cp.URL, Verify: func(context.Context, string) (Identity, error) {
		return Identity{Subject: "alice", Client: "client", Expiry: time.Now().Add(time.Hour)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: hs.URL + Path,
		HTTPClient: &http.Client{Transport: githubBearer{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, tc := range []struct {
		name string
		args any
		want string
	}{
		{"github_repos_list", mcptools.GitHubReposInput{Query: " acme/wid & more "}, `"fullName":"acme/widget"`},
		{"github_branches_list", mcptools.GitHubBranchesInput{Repo: " acme/widget "}, `"branches":["main","release/next"]`},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", tc.name, err, res)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		if !strings.Contains(string(raw), tc.want) {
			t.Fatalf("%s: %s", tc.name, raw)
		}
	}
	for _, tc := range []struct {
		name string
		args any
	}{
		{"github_repos_list", mcptools.GitHubReposInput{Query: strings.Repeat("q", 101)}},
		{"github_branches_list", mcptools.GitHubBranchesInput{Repo: "../etc"}},
		{"github_branches_list", mcptools.GitHubBranchesInput{}},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err == nil && !res.IsError {
			t.Fatalf("accepted invalid %s: %+v", tc.name, tc.args)
		}
	}
	if calls != 2 {
		t.Fatalf("invalid input reached the server: %d calls", calls)
	}
	enabled = false
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "github_repos_list", Arguments: mcptools.GitHubReposInput{}})
	if err != nil || !res.IsError || calls != 2 {
		t.Fatalf("MCP-off gate: %v %+v (%d calls)", err, res, calls)
	}
	enabled = true
	for _, code := range []int{409, 401, 403, 404, 502} {
		status = code
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "github_branches_list", Arguments: mcptools.GitHubBranchesInput{Repo: "acme/widget"}})
		if err != nil || !res.IsError {
			t.Fatalf("upstream %d: %v %+v", code, err, res)
		}
		text, _ := json.Marshal(res.Content)
		if strings.Contains(string(text), "private upstream detail") || code == 409 && !strings.Contains(string(text), "Preferences") ||
			code == 403 && !strings.Contains(string(text), "Allow MCP") {
			t.Fatalf("upstream error: %s", text)
		}
	}
}

type githubBearer struct{}

func (githubBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer caller-token")
	return http.DefaultTransport.RoundTrip(r)
}
