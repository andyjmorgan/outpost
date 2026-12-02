package gitops

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GitHubReposDir is where the machine keeps its own clones of GitHub repositories that sessions
// start from, under the user's home: <home>/outpost/repos/<owner>/<name>. A session's worktree
// goes inside its clone, as for any repository (WorktreesDir).
const GitHubReposDir = "outpost/repos"

var gitHubRepoName = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)

// ValidGitHubRepo says whether repo is an owner/name GitHub would accept, and one safe to use
// as two path elements.
func ValidGitHubRepo(repo string) bool {
	if !gitHubRepoName.MatchString(repo) {
		return false
	}
	// GitHub allows names like .github; never ones that mean something to a path or to Git.
	_, name, _ := strings.Cut(repo, "/")
	return name != "." && name != ".." && !strings.EqualFold(name, ".git")
}

// GitHubFolder is the machine's own clone of repo (owner/name).
func (s *Service) GitHubFolder(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return filepath.Join(s.Fence.Home, GitHubReposDir, strings.ToLower(owner), strings.ToLower(name))
}

func (s *Service) gitHubURL(repo string) string {
	return strings.TrimRight(cmpOr(s.GitHubBase, "https://github.com"), "/") + "/" + repo + ".git"
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// gitHubAuth is the environment that gives Git the token for this one command, as an HTTP
// header for the GitHub host only. Environment, not -c: a command line is visible to every
// user on the machine. Nothing is written to the clone's configuration. The user's and the
// system's Git configuration are left out of the command: a url.insteadOf there could send
// the address (and the header) over another transport, or to another host.
func (s *Service) gitHubAuth(token string) []string {
	base := strings.TrimRight(cmpOr(s.GitHubBase, "https://github.com"), "/") + "/"
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http." + base + ".extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + basic}
}

func (s *Service) gitHubProtocols() string {
	if s.GitHubBase != "" && strings.HasPrefix(s.GitHubBase, "file://") {
		return "file"
	}
	return "https"
}

// PrepareGitHub makes a session's worktree from a GitHub repository: it clones repo into the
// machine's own folder the first time (GitHubFolder), fetches base from GitHub and then
// prepares the worktree on a new branch off it, as PrepareWorktree does. It returns the clone
// and the worktree.
func (s *Service) PrepareGitHub(ctx context.Context, repo, base, branch, key string, report func(Progress) error) (string, string, error) {
	if !ValidGitHubRepo(repo) {
		return "", "", fmt.Errorf("%q is not a GitHub repository name", repo)
	}
	if strings.ContainsAny(key, "/\\") || !strings.HasPrefix(key, "prep_") {
		return "", "", errors.New("invalid preparation id")
	}
	if s.GitHubToken == nil {
		return "", "", errors.New("this machine is not connected to Outpost, which keeps the GitHub sign-in")
	}
	job := &preparationRun{report: report}
	worker := *s
	worker.job = job
	if rc, _, _, err := worker.git(ctx, s.Fence.Home, Timeout, "check-ref-format", "refs/heads/"+base); err != nil || rc != 0 || strings.HasPrefix(base, "-") {
		return "", "", fmt.Errorf("%q is not a branch name", base)
	}
	if err := job.phase("preparing", ""); err != nil {
		return "", "", err
	}
	token, err := s.GitHubToken(ctx, repo)
	if err != nil {
		return "", "", fmt.Errorf("could not get the GitHub sign-in from Outpost: %w", err)
	}
	auth := s.gitHubAuth(token)
	clone := s.GitHubFolder(repo)
	if _, err := s.Fence.Resolve(clone, false); err != nil {
		return "", "", err
	}
	if err := worker.ensureClone(ctx, repo, clone, key, auth); err != nil {
		return "", "", err
	}
	// A retry of a preparation that already published its worktree (the host stopped before
	// the session was saved) resumes it from the commit it was made from, not from wherever
	// the branch has moved since.
	// A retry asking for another branch to start from does not resume: the published worktree
	// is in the way, and its record is left as it is.
	record := filepath.Join(clone, ".git", "outpost-github-"+key)
	if from := s.preparedFrom(ctx, clone, branch, key); from != "" {
		if was, _ := os.ReadFile(record); string(was) == base {
			return s.PrepareWorktree(ctx, clone, branch, from, key, report)
		}
		return "", "", fmt.Errorf("this setup already made its worktree from another branch; choose another branch name")
	}
	if err := job.phase("fetch", ""); err != nil {
		return "", "", err
	}
	commit, err := worker.fetchVia(ctx, clone, s.gitHubURL(repo), s.gitHubProtocols(), "refs/heads/"+base, repo+" "+base, auth)
	if err != nil {
		return "", "", err
	}
	// Keep the clone's own view of the branch current, so the session (and git log) can see
	// what it was branched from. A tracking ref only; no work tree changes.
	_, _, _, _ = worker.git(ctx, clone, Timeout, "update-ref", "refs/remotes/origin/"+base, commit)
	if err := os.WriteFile(record, []byte(base), 0o600); err != nil {
		return "", "", err
	}
	// Kept after success: the host may stop before the session is saved, and the retry needs it.
	return s.PrepareWorktree(ctx, clone, branch, commit, key, report)
}

// ensureClone clones repo into dir if it is not there yet: into a private staging folder beside
// it first, so an interrupted clone never leaves a half-made repository where the next session
// would find it. A folder already there must be a clone of the same repository.
func (s *Service) ensureClone(ctx context.Context, repo, dir, key string, auth []string) error {
	if st, err := os.Lstat(dir); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("%s is in the way of the clone", dir)
		}
		rc, out, _, err := s.git(ctx, dir, Timeout, "config", "--get", "remote.origin.url")
		if err != nil {
			return err
		}
		if rc != 0 || !strings.EqualFold(strings.TrimSpace(out), s.gitHubURL(repo)) {
			return fmt.Errorf("%s is not Outpost's clone of %s", dir, repo)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := s.job.phase("clone", ""); err != nil {
		return err
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	stage := s.cloneStage(dir, key)
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	env := append([]string{"GIT_ALLOW_PROTOCOL=" + s.gitHubProtocols(), "GIT_ASKPASS=" + os.DevNull, "GCM_INTERACTIVE=never"}, auth...)
	rc, _, msg, err := s.runGit(ctx, parent, Timeout, []string{"credential.helper="}, env,
		"clone", "--progress", "--no-recurse-submodules", "--template=", "--", s.gitHubURL(repo), stage)
	if err != nil {
		os.RemoveAll(stage)
		return err
	}
	if rc != 0 {
		os.RemoveAll(stage)
		switch {
		case strings.Contains(msg, "not found") || strings.Contains(msg, "Repository not found"):
			return fmt.Errorf("GitHub did not find %s, or the connected account cannot read it", repo)
		case strings.Contains(msg, "denied") || strings.Contains(msg, "Authentication failed"):
			return errors.New("GitHub refused the sign-in. Connect GitHub again under Preferences → Integrations")
		default:
			return fmt.Errorf("Git could not clone %s. Check the machine's connection", repo)
		}
	}
	if err := os.Rename(stage, dir); err != nil {
		os.RemoveAll(stage)
		// Another session cloned it first.
		if _, statErr := os.Lstat(dir); statErr == nil {
			return s.ensureClone(ctx, repo, dir, key, auth)
		}
		return err
	}
	return nil
}

// preparedFrom is the commit a worktree published by this preparation (key) was made from, or ""
// when there is none.
func (s *Service) preparedFrom(ctx context.Context, clone, branch, key string) string {
	_, path, err := s.worktreeTarget(ctx, clone, branch)
	if err != nil {
		return ""
	}
	if st, err := os.Lstat(path); err != nil || !st.IsDir() {
		return ""
	}
	rc, admin, _, err := s.git(ctx, path, Timeout, "rev-parse", "--absolute-git-dir")
	if err != nil || rc != 0 {
		return ""
	}
	mark, err := os.ReadFile(filepath.Join(strings.TrimSpace(admin), "outpost-preparation"))
	if err != nil {
		return ""
	}
	parts := strings.Split(string(mark), "\x00")
	if len(parts) != 4 || parts[0] != key || parts[1] != branch {
		return ""
	}
	return parts[2]
}

func (s *Service) cloneStage(dir, key string) string {
	return filepath.Join(filepath.Dir(dir), "."+filepath.Base(dir)+"."+key)
}

// DiscardGitHub removes what an interrupted PrepareGitHub left: a staging clone, and the
// private checkout inside the clone.
func (s *Service) DiscardGitHub(ctx context.Context, repo, branch, key string) error {
	if !ValidGitHubRepo(repo) || strings.ContainsAny(key, "/\\") || !strings.HasPrefix(key, "prep_") {
		return errors.New("invalid preparation")
	}
	dir := s.GitHubFolder(repo)
	if err := os.RemoveAll(s.cloneStage(dir, key)); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	return s.DiscardPreparation(ctx, dir, branch, key)
}
