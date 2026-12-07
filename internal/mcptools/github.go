package mcptools

import (
	"context"
	"errors"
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

func (s *Tools) githubReposList(ctx context.Context, req *mcp.CallToolRequest, in GitHubReposInput) (*mcp.CallToolResult, GitHubRepos, error) {
	var out GitHubRepos
	in.Query = strings.TrimSpace(in.Query)
	if len(in.Query) > 100 {
		return nil, out, errors.New("query must be at most 100 bytes")
	}
	err := s.githubGet(ctx, req, "/api/v1/github/repos?q="+url.QueryEscape(in.Query), &out)
	return nil, out, err
}

func (s *Tools) githubBranchesList(ctx context.Context, req *mcp.CallToolRequest, in GitHubBranchesInput) (*mcp.CallToolResult, GitHubBranches, error) {
	var out GitHubBranches
	in.Repo = strings.TrimSpace(in.Repo)
	if !gitops.ValidGitHubRepo(in.Repo) {
		return nil, out, errors.New("repo must be owner/name, from github_repos_list")
	}
	err := s.githubGet(ctx, req, "/api/v1/github/branches?repo="+url.QueryEscape(in.Repo), &out)
	return nil, out, err
}

// githubGet reads a GitHub discovery endpoint through the backend, once the account's setting
// allows MCP.
func (s *Tools) githubGet(ctx context.Context, req *mcp.CallToolRequest, path string, out any) error {
	u, err := s.b.Caller(req)
	if err != nil {
		return err
	}
	if _, err := s.Gate(ctx, u, false); err != nil {
		return err
	}
	return s.b.GitHubGet(ctx, u, path, out)
}
