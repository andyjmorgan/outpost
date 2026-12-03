package gitops

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Repository identifies an existing checkout using local Git metadata only.
func (s *Service) Repository(ctx context.Context, dir string) *wire.SessionRepository {
	if !filepath.IsAbs(dir) {
		return nil
	}
	dir, err := s.Fence.Resolve(dir, true)
	if err != nil {
		return nil
	}
	root, err := s.root(ctx, dir)
	if err != nil || root == "" {
		return nil
	}
	main, _ := s.mainWorktree(ctx, root)
	_, origin, _, _ := s.git(ctx, root, Timeout, "remote", "get-url", "origin")
	return &wire.SessionRepository{Root: &main, Github: opt(githubSlug(strings.TrimSpace(origin)))}
}

func githubSlug(remote string) string {
	var slug string
	if !strings.Contains(remote, "://") {
		host, path, ok := strings.Cut(remote, ":")
		if !ok || !(strings.EqualFold(host, "git@github.com") || strings.EqualFold(host, "github.com")) {
			return ""
		}
		slug = path
	} else {
		u, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return ""
		}
		switch u.Scheme {
		case "https", "http", "ssh", "git":
			slug = strings.TrimPrefix(u.Path, "/")
		default:
			return ""
		}
	}
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "/"), ".git")
	if !ValidGitHubRepo(slug) {
		return ""
	}
	return slug
}
