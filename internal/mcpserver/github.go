package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type GitHubReposInput struct {
	Query string `json:"query,omitempty" jsonschema:"filter accessible repository names, optionally owner/name; at most 100 bytes; empty lists recently pushed repositories"`
}

type GitHubBranchesInput struct {
	Repo string `json:"repo" jsonschema:"GitHub repository as owner/name, from github_repos_list"`
}

type GitHubRepo struct {
	FullName      string    `json:"fullName" jsonschema:"owner/name to pass as session_start's github"`
	DefaultBranch string    `json:"defaultBranch" jsonschema:"default source branch to pass as session_start's from"`
	Private       bool      `json:"private"`
	Description   string    `json:"description,omitempty"`
	PushedAt      time.Time `json:"pushedAt"`
}

type GitHubRepos struct {
	Repos []GitHubRepo `json:"repos"`
}

type GitHubBranches struct {
	Repo     GitHubRepo `json:"repo"`
	Branches []string   `json:"branches" jsonschema:"existing source branches, default first; use one as session_start's from"`
}

func (s *Server) githubReposList(ctx context.Context, req *mcp.CallToolRequest, in GitHubReposInput) (*mcp.CallToolResult, GitHubRepos, error) {
	var out GitHubRepos
	in.Query = strings.TrimSpace(in.Query)
	if len(in.Query) > 100 {
		return nil, out, errors.New("query must be at most 100 bytes")
	}
	err := s.githubGet(ctx, req, "/api/v1/github/repos?q="+url.QueryEscape(in.Query), &out)
	return nil, out, err
}

func (s *Server) githubBranchesList(ctx context.Context, req *mcp.CallToolRequest, in GitHubBranchesInput) (*mcp.CallToolResult, GitHubBranches, error) {
	var out GitHubBranches
	in.Repo = strings.TrimSpace(in.Repo)
	if !gitops.ValidGitHubRepo(in.Repo) {
		return nil, out, errors.New("repo must be owner/name, from github_repos_list")
	}
	err := s.githubGet(ctx, req, "/api/v1/github/branches?repo="+url.QueryEscape(in.Repo), &out)
	return nil, out, err
}

// Discovery uses the web console's authenticated endpoints. The GitHub token stays with
// the control plane; only the host requests it when preparing a session's checkout.
func (s *Server) githubGet(ctx context.Context, req *mcp.CallToolRequest, path string, out any) error {
	u, err := userOf(req)
	if err != nil {
		return err
	}
	if _, err := s.gate(ctx, u, false); err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Outpost+path, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+u.Token)
	resp, err := s.http.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusConflict {
			return errors.New("connect GitHub in Outpost Preferences → Integrations, then try again")
		}
		return fmt.Errorf("outpost answered %d listing GitHub repositories or branches", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}
