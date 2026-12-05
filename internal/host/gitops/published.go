package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// A space cannot occur in a Git ref. Older hosts therefore fail closed if an API client
// requests "published main". The picker sends the displayed upstream to detect config changes.
const publishedPrefix = "published "

type upstream struct{ name, ref, url string }

func (s *Service) mainUpstream(ctx context.Context, repo string) (upstream, error) {
	remote, ref := "origin", "refs/heads/main"
	// Use the configured remote and merge branch even if its tracking ref has never been fetched.
	if rc, out, _, err := s.git(ctx, repo, Timeout, "config", "--get", "branch.main.remote"); err != nil {
		return upstream{}, err
	} else if rc == 0 {
		remote = strings.TrimSpace(out)
		if rc, out, _, err := s.git(ctx, repo, Timeout, "config", "--get", "branch.main.merge"); err != nil {
			return upstream{}, err
		} else if rc == 0 {
			ref = strings.TrimSpace(out)
		}
	}
	if remote == "." || !strings.HasPrefix(ref, "refs/heads/") {
		return upstream{}, errors.New("main has no published upstream branch")
	}
	rc, out, _, err := s.git(ctx, repo, Timeout, "remote", "get-url", "--", remote)
	if err != nil {
		return upstream{}, err
	}
	if rc != 0 {
		return upstream{}, errors.New("the remote for main is not configured")
	}
	return upstream{remote + "/" + strings.TrimPrefix(ref, "refs/heads/"), ref, strings.TrimSpace(out)}, nil
}

// remoteAddress resolves Git's local path syntax before moving the fetch to its scratch
// directory. File remotes are subject to the same path fence as the worktree request.
func (s *Service) remoteAddress(repo, address string, allowOutside bool) (string, string, error) {
	if strings.HasPrefix(address, "file://") {
		u, err := url.Parse(address)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", "", errors.New("invalid local remote path")
		}
		// On Windows the path of file:///C:/work is /C:/work: the drive follows the slash.
		local := filepath.FromSlash(u.Path)
		if trimmed := strings.TrimPrefix(u.Path, "/"); filepath.VolumeName(trimmed) != "" {
			local = filepath.FromSlash(trimmed)
		}
		if !filepath.IsAbs(local) {
			return "", "", errors.New("invalid local remote path")
		}
		address = local
	} else if colon := strings.IndexByte(address, ':'); filepath.VolumeName(address) == "" && colon >= 0 && !strings.Contains(address[:colon], "/") {
		// A path with a drive (C:\work, on Windows) is a local one, as it is to Git.
		// Includes Git's user@host:path SSH syntax. Git enforces the transport allowlist.
		return address, "https:http:ssh", nil
	}
	if !filepath.IsAbs(address) {
		address = filepath.Join(repo, address)
	}
	path, err := s.Fence.Resolve(address, allowOutside)
	return path, "file", err
}

// Fetch in a private bare clone. It borrows the checkout's existing objects for negotiation
// without inheriting repository-local SSH commands, credential helpers or refspecs. Only the
// downloaded objects are imported. Concurrent fetches each have their own FETCH_HEAD.
func (s *Service) fetchPublished(ctx context.Context, repo, requested string, allowOutside bool) (string, error) {
	up, err := s.mainUpstream(ctx, repo)
	if err != nil {
		return "", err
	}
	if requested != "main" && requested != up.name {
		return "", errors.New("main’s upstream has changed. Reopen the session dialog to refresh it")
	}
	if rc, _, _, err := s.git(ctx, repo, Timeout, "check-ref-format", up.ref); err != nil || rc != 0 {
		return "", errors.New("the upstream branch name is invalid")
	}
	address, protocols, err := s.remoteAddress(repo, up.url, allowOutside)
	if err != nil {
		return "", err
	}
	return s.fetchVia(ctx, repo, address, protocols, up.ref, up.name, nil)
}

// fetchVia fetches ref from address in a scratch bare repository and imports only its objects
// into repo, returning the fetched commit. The fetch never reads repo's own configuration, so
// nothing a session wrote there (an insteadOf, an SSH command, a credential helper) applies to
// it. extraEnv is added to the fetch alone (GitHub's authorization header).
func (s *Service) fetchVia(ctx context.Context, repo, address, protocols, ref, name string, extraEnv []string) (string, error) {
	tmp, err := os.MkdirTemp("", "outpost-fetch-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)

	fileOnly := []string{"GIT_ALLOW_PROTOCOL=file"}
	if rc, _, _, err := s.runGit(ctx, tmp, Timeout, nil, fileOnly, "clone", "--bare", "--shared", "--local", "--template=", "--", repo, tmp); err != nil || rc != 0 {
		return "", errors.New("could not prepare a temporary Git repository for the fetch")
	}
	// A temporary remote name makes even a relative-looking URL unambiguous. Machine-level
	// credentials work here. No transport helper or repository-local program is needed.
	env := append([]string{"GIT_ALLOW_PROTOCOL=" + protocols, "GIT_ASKPASS=" + os.DevNull, "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never"}, extraEnv...)
	config := []string{"remote.outpost-source.url=" + address}
	args := []string{"fetch", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance"}
	if s.job != nil {
		args = append(args, "--progress")
	}
	args = append(args, "outpost-source", ref+":refs/outpost/published")
	rc, _, msg, err := s.runGit(ctx, tmp, Timeout, config, env, args...)
	if err != nil {
		return "", err
	}
	if rc != 0 {
		// Transport errors often contain the full URL, which can include a credential.
		switch {
		case strings.Contains(msg, "couldn't find remote ref"):
			return "", errors.New("the branch was not found on the remote")
		case strings.Contains(msg, "denied") || strings.Contains(msg, "Authentication failed") || strings.Contains(msg, "Username"):
			return "", errors.New("The remote denied access. Check the host’s Git credentials.")
		default:
			return "", errors.New("Git could not fetch the branch. Check the connection and remote address.")
		}
	}
	rc, out, _, err := s.git(ctx, tmp, Timeout, "rev-parse", "--verify", "refs/outpost/published^{commit}")
	if err != nil || rc != 0 {
		return "", errors.New("the remote did not return a usable commit")
	}
	// Explicit empty refmap, no destination ref and no FETCH_HEAD: this copies objects without
	// updating even a remote-tracking ref in the working repository.
	if s.job != nil {
		if err := s.job.phase("import", strings.TrimSpace(out)); err != nil {
			return "", err
		}
	}
	rc, _, _, err = s.runGit(ctx, repo, Timeout, []string{"credential.helper=", "fetch.writeCommitGraph=false"}, fileOnly,
		"fetch", "--no-tags", "--no-prune", "--no-write-fetch-head", "--refmap=", "--no-recurse-submodules", "--no-auto-maintenance", "--", tmp, "refs/outpost/published")
	if err != nil || rc != 0 {
		return "", fmt.Errorf("could not import the fetched commit from %s", name)
	}
	return strings.TrimSpace(out), nil
}
