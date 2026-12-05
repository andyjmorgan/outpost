// Package gitops answers git.*, with the hardening Claude Code Desktop's host server applies: no
// hooks, no credential helpers, no network transports, no fsmonitor, no prompts. A worktree
// explicitly based on a published branch fetches in a separate bare repository.
package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/fence"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Limits.
const (
	Timeout         = 60 * time.Second
	DefaultMaxBytes = 1024 * 1024
	// MaxDiffBytes is the most of a diff git.diff answers, whatever maxBytes asks for.
	MaxDiffBytes = 8 << 20
	// MaxOutput is the most any git command may print and have kept in memory: more is an
	// error. A caller that shows only so much (git.diff) asks for less and gets what fits.
	MaxOutput = 16 << 20
	// maxErrors is how much of what git says on standard error is kept.
	maxErrors = 64 << 10
)

var hardening = []string{
	"core.hooksPath=" + os.DevNull, "protocol.allow=never",
	"core.fsmonitor=false", "help.autocorrect=0", "core.pager=cat",
}

// Service runs git with Env (the login environment) inside the fence.
type Service struct {
	Fence fence.Fence
	Env   func() []string
	// GitHubToken asks Outpost for the account's GitHub token (github.token); nil when the
	// machine has no control-plane connection. GitHubBase replaces https://github.com in tests.
	GitHubToken func(ctx context.Context, repo string) (string, error)
	GitHubBase  string
	// Set on a private copy for one cancellable preparation.
	job *preparationRun
}

// Register adds the git.* methods to r.
func (s *Service) Register(r *rpc.Router) {
	r.Handle(wire.MethodGitInfo, rpc.Typed(s.Info), false)
	r.Handle(wire.MethodGitStatus, rpc.Typed(s.Status), false)
	r.Handle(wire.MethodGitDiff, rpc.Typed(s.Diff), false)
	r.Handle(wire.MethodGitRevs, rpc.Typed(s.Revs), false)
	r.Handle(wire.MethodGitBranches, rpc.Typed(s.Branches), false)
	r.Handle(wire.MethodGitWorktreeCreate, rpc.Typed(s.WorktreeCreate), false)
	r.Handle(wire.MethodGitWorktreeRemove, rpc.Typed(s.WorktreeRemove), false)
}

func (s *Service) git(ctx context.Context, dir string, timeout time.Duration, args ...string) (int, string, string, error) {
	return s.gitWith(ctx, dir, timeout, nil, args...)
}

// gitWith runs git with extra configuration (key=value pairs) on top of the hardening.
func (s *Service) gitWith(ctx context.Context, dir string, timeout time.Duration, config []string, args ...string) (int, string, string, error) {
	return s.runGit(ctx, dir, timeout, append([]string{"credential.helper="}, config...), nil, args...)
}

func (s *Service) runGit(ctx context.Context, dir string, timeout time.Duration, config, extraEnv []string, args ...string) (int, string, string, error) {
	return s.runGitUpTo(ctx, dir, timeout, 0, config, extraEnv, args...)
}

// errOverflow is what a head answers once it is full, which ends the copy from git's pipe.
var errOverflow = errors.New("more output than is kept")

// head keeps the first max bytes written to it. The write that brings more calls over, once,
// and fails: nothing git prints is ever held beyond the cap, however much it has to say.
type head struct {
	buf  bytes.Buffer
	max  int
	over func()
	full bool
}

func (h *head) Write(p []byte) (int, error) {
	space := h.max - h.buf.Len()
	if len(p) <= space {
		return h.buf.Write(p)
	}
	h.buf.Write(p[:max(space, 0)])
	if !h.full {
		h.full = true
		if h.over != nil {
			h.over()
		}
	}
	return max(space, 0), errOverflow
}

// runGitUpTo runs git and keeps at most keep bytes of what it prints. Git is stopped as soon as
// it prints more, and the answer is those first keep bytes with exit code 0: a caller that
// shows only so much asks for one byte more than it shows, and knows by that byte that there
// was more. With keep 0 the cap is MaxOutput and going over it is an error. Either way the
// output is never buffered whole first: a diff of any size costs the cap, not the diff.
func (s *Service) runGitUpTo(ctx context.Context, dir string, timeout time.Duration, keep int, config, extraEnv []string, args ...string) (int, string, string, error) {
	if s.job == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	full := make([]string, 0, (len(hardening)+len(config))*2+len(args))
	for _, kv := range append(slices.Clone(hardening), config...) {
		full = append(full, "-c", kv)
	}
	full = append(full, args...)
	// Stopping git over its output is not the caller's context ending, so it has its own.
	running, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(running, "git", full...)
	if s.job != nil {
		procgroup.Own(cmd)
		procgroup.CancelWith(cmd, procgroup.Kill)
		cmd.WaitDelay = 2 * time.Second
	}
	cmd.Dir = dir
	env := os.Environ()
	if s.Env != nil {
		env = s.Env()
	}
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
	cmd.Env = append(cmd.Env, extraEnv...)
	out := &head{max: MaxOutput, over: stop}
	if keep > 0 {
		out.max = min(keep, MaxOutput)
	}
	var errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &limitedError{buf: &errb, max: maxErrors}
	if s.job != nil {
		cmd.Stderr = io.MultiWriter(&limitedError{buf: &errb}, s.job)
	}
	run := cmd.Run
	if s.job != nil {
		run = func() error { return procgroup.Run(cmd) }
	}
	err := run()
	if ctx.Err() == context.Canceled {
		return -1, "", "", ctx.Err()
	}
	if ctx.Err() == context.DeadlineExceeded {
		return -1, "", "", wire.Errorf(wire.CodeAgentError, "git %s timed out after %s", args[0], timeout)
	}
	if out.full {
		if keep > 0 {
			return 0, out.buf.String(), errb.String(), nil
		}
		return -1, "", "", wire.Errorf(wire.CodeAgentError, "git %s printed more than %d MiB, which is more than is read", args[0], MaxOutput>>20)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), out.buf.String(), errb.String(), nil
	}
	if err != nil {
		return -1, "", "", wire.Errorf(wire.CodeAgentError, "git failed: %v", err)
	}
	return 0, out.buf.String(), errb.String(), nil
}

// read runs a git command that reads the work tree (status, diff) for a view call, which must
// stay a read. Git runs a content filter's clean command (or its long-running process) when it
// reads a work-tree file to compare or diff it, and the filter is a program the repository's
// configuration chose, so every filter driver configured anywhere is switched off for the call.
// The caller also passes --ignore-submodules=dirty, so git does not start a status inside a
// submodule, whose own configuration names filters this list does not know.
func (s *Service) read(ctx context.Context, root string, args ...string) (int, string, string, error) {
	return s.readUpTo(ctx, root, 0, args...)
}

// readUpTo is read, keeping at most keep bytes of the output (runGitUpTo).
func (s *Service) readUpTo(ctx context.Context, root string, keep int, args ...string) (int, string, string, error) {
	_, out, _, err := s.git(ctx, root, Timeout, "config", "--name-only", "-z", "--get-regexp", `^filter\.`)
	if err != nil {
		return -1, "", "", err
	}
	var config []string
	seen := map[string]bool{}
	for _, key := range strings.Split(out, "\x00") {
		// filter.<driver>.<key>, where the driver name may itself hold dots.
		i := strings.LastIndexByte(key, '.')
		if !strings.HasPrefix(key, "filter.") || i <= len("filter.") {
			continue
		}
		driver := key[len("filter."):i]
		if seen[driver] || strings.ContainsAny(driver, "=\n\x00") {
			continue
		}
		seen[driver] = true
		for _, k := range []string{"clean=", "smudge=", "process=", "required=false"} {
			config = append(config, "filter."+driver+"."+k)
		}
	}
	return s.runGitUpTo(ctx, root, Timeout, keep, append([]string{"credential.helper="}, config...), nil, args...)
}

// root returns the repository root containing path, or "" outside one.
func (s *Service) root(ctx context.Context, path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", nil
	}
	dir := path
	if !st.IsDir() {
		dir = filepath.Dir(path)
	}
	rc, out, _, err := s.git(ctx, dir, Timeout, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	if rc != 0 {
		return "", nil
	}
	return strings.TrimSpace(out), nil
}

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

var slugRE = regexp.MustCompile(`[:/]([^/:]+)/([^/]+?)(?:\.git)?/?$`)

func repoSlug(url string) string {
	m := slugRE.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return ""
	}
	return m[1] + "/" + m[2]
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Info answers git.info.
func (s *Service) Info(c *rpc.Call, p *wire.GitPathParams) (wire.GitInfoResult, error) {
	path, err := s.Fence.Resolve(p.Path, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.GitInfoResult{}, err
	}
	root, err := s.root(c.Ctx, path)
	if err != nil || root == "" {
		return wire.GitInfoResult{IsRepo: false}, err
	}
	_, branch, _, _ := s.git(c.Ctx, root, Timeout, "branch", "--show-current")
	_, url, _, _ := s.git(c.Ctx, root, Timeout, "remote", "get-url", "origin")
	rc, head, _, _ := s.git(c.Ctx, root, Timeout, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	var def string
	if rc == 0 {
		def = strings.TrimPrefix(strings.TrimSpace(head), "origin/")
	}
	slug := repoSlug(url)
	repo := filepath.Base(root)
	if slug != "" {
		repo = slug[strings.LastIndex(slug, "/")+1:]
	}
	res := wire.GitInfoResult{IsRepo: true, Repo: opt(repo), Branch: opt(strings.TrimSpace(branch)), Root: opt(root),
		RepoSlug: opt(slug), DefaultBranch: opt(def), MainWorktree: opt(root)}
	if main, linked := s.mainWorktree(c.Ctx, root); linked {
		res.MainWorktree, res.Worktree = opt(main), opt(root)
	}
	return res, nil
}

func (s *Service) mainWorktree(ctx context.Context, root string) (string, bool) {
	rc, out, _, _ := s.git(ctx, root, Timeout, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	dirs := strings.Split(strings.TrimSpace(out), "\n")
	if rc != 0 || len(dirs) != 2 || dirs[0] == dirs[1] {
		return root, false
	}
	common := filepath.Clean(dirs[1])
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common), true
	}
	return common, true
}

// Status answers git.status.
func (s *Service) Status(c *rpc.Call, p *wire.GitCwdParams) (wire.GitStatusResult, error) {
	path, err := s.Fence.Resolve(p.Cwd, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.GitStatusResult{}, err
	}
	root, err := s.root(c.Ctx, path)
	if err != nil || root == "" {
		return wire.GitStatusResult{IsRepo: false}, err
	}
	rc, out, errOut, err := s.read(c.Ctx, root, "status", "--porcelain=v1", "-z", "--branch", "--untracked-files=all", "--ignore-submodules=dirty")
	if err != nil {
		return wire.GitStatusResult{}, err
	}
	if rc != 0 {
		return wire.GitStatusResult{}, wire.Errorf(wire.CodeAgentError, "git status failed: %s", cut(errOut, 300))
	}
	branch, files, text := parseStatus(out)
	return wire.GitStatusResult{IsRepo: true, Root: opt(root), Branch: opt(branch), Clean: wire.Ptr(len(files) == 0),
		Files: files, Status: wire.Ptr(text)}, nil
}

// parseStatus reads `git status --porcelain=v1 -z --branch`: the branch, the files, and the
// same entries as porcelain text lines.
func parseStatus(out string) (string, []wire.GitFile, string) {
	records := strings.Split(out, "\x00")
	var branch string
	files := []wire.GitFile{}
	var text strings.Builder
	for i := 0; i < len(records); i++ {
		entry := records[i]
		if entry == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(entry, "## "); ok {
			branch, _, _ = strings.Cut(rest, "...")
			if strings.HasPrefix(branch, "No commits yet on ") {
				branch = strings.TrimPrefix(branch, "No commits yet on ")
			}
			continue
		}
		if len(entry) < 4 {
			continue
		}
		code, name := entry[:2], entry[3:]
		f := wire.GitFile{Path: name, Index: code[:1], Worktree: code[1:]}
		line := code + " " + name
		if (code[0] == 'R' || code[0] == 'C') && i+1 < len(records) {
			i++
			f.OldPath = wire.Ptr(records[i])
			line = code + " " + records[i] + " -> " + name
		}
		files = append(files, f)
		text.WriteString(line + "\n")
	}
	return branch, files, text.String()
}

// Diff answers git.diff, cut at maxBytes (MaxDiffBytes at most), renames detected. Without base or head: the working
// tree against HEAD (the index in a repository without commits). Head alone: that commit against
// its parent (the empty tree for a root commit). Base alone: the working tree against base. Both:
// base against head. With stat, files carries per-file counts (--numstat).
func (s *Service) Diff(c *rpc.Call, p *wire.GitDiffParams) (wire.GitDiffResult, error) {
	path, err := s.Fence.Resolve(p.Cwd, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.GitDiffResult{}, err
	}
	limit := wire.Val(p.MaxBytes, DefaultMaxBytes)
	if limit < 1 {
		return wire.GitDiffResult{}, wire.Errorf(wire.CodeBadParams, "maxBytes must be a positive integer")
	}
	// What is asked for bounds what is read, so it is bounded too: a larger diff is cut here.
	limit = min(limit, MaxDiffBytes)
	base, head := strings.TrimSpace(wire.Val(p.Base, "")), strings.TrimSpace(wire.Val(p.Head, ""))
	if err := checkRev("base", base); err != nil {
		return wire.GitDiffResult{}, err
	}
	if err := checkRev("head", head); err != nil {
		return wire.GitDiffResult{}, err
	}
	root, err := s.root(c.Ctx, path)
	if err != nil || root == "" {
		return wire.GitDiffResult{IsRepo: false}, err
	}
	res := wire.GitDiffResult{IsRepo: true, Root: opt(root)}
	var revs []string
	switch {
	case head != "":
		if base == "" {
			if base, err = s.parentOf(c.Ctx, root, head); err != nil {
				return wire.GitDiffResult{}, err
			}
		}
		res.Base = opt(base)
		revs = []string{base, head}
	case base != "":
		revs = []string{base}
	default:
		if rc, _, _, _ := s.git(c.Ctx, root, Timeout, "rev-parse", "--verify", "--quiet", "HEAD"); rc == 0 {
			revs = []string{"HEAD"}
		}
	}
	var pathspec []string
	if file := wire.Val(p.Path, ""); file != "" {
		pathspec = []string{file}
	}
	diffArgs := func(extra ...string) []string {
		// --no-ext-diff and --no-textconv: an external diff and a text conversion are programs
		// the repository's configuration names, and git.diff is a view call.
		args := append([]string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "-M"}, extra...)
		args = append(args, revs...)
		return append(append(args, "--"), pathspec...)
	}
	// One byte more than is shown: git is stopped there, and that byte says the diff was cut.
	rc, out, errOut, err := s.readUpTo(c.Ctx, root, int(limit)+1, diffArgs()...)
	if err != nil {
		return wire.GitDiffResult{}, err
	}
	if rc != 0 {
		return wire.GitDiffResult{}, wire.Errorf(wire.CodeAgentError, "git diff failed: %s", cut(errOut, 300))
	}
	if int64(len(out)) > limit {
		out = strings.ToValidUTF8(out[:limit], "")
		res.Truncated = wire.Ptr(true)
	}
	res.Diff = wire.Ptr(out)
	if wire.Val(p.Stat, false) {
		rc, numstat, errOut, err := s.read(c.Ctx, root, diffArgs("--numstat", "-z")...)
		if err != nil {
			return wire.GitDiffResult{}, err
		}
		if rc != 0 {
			return wire.GitDiffResult{}, wire.Errorf(wire.CodeAgentError, "git diff --numstat failed: %s", cut(errOut, 300))
		}
		res.Files = parseNumstat(numstat)
	}
	return res, nil
}

// checkRev refuses a revision git would read as an option.
func checkRev(name, rev string) error {
	if strings.HasPrefix(rev, "-") || strings.ContainsAny(rev, "\x00\n") {
		return wire.Errorf(wire.CodeBadParams, "%s is not a revision: %q", name, rev)
	}
	return nil
}

// parentOf returns head's first parent, or the empty tree when head is a root commit.
func (s *Service) parentOf(ctx context.Context, root, head string) (string, error) {
	rc, _, _, err := s.git(ctx, root, Timeout, "rev-parse", "--verify", "--quiet", head+"^{commit}")
	if err != nil {
		return "", err
	}
	if rc != 0 {
		return "", wire.Errorf(wire.CodeBadParams, "%s is not a commit here", head)
	}
	rc, out, _, err := s.git(ctx, root, Timeout, "rev-parse", "--verify", "--quiet", head+"^1")
	if err != nil {
		return "", err
	}
	if rc == 0 {
		return strings.TrimSpace(out), nil
	}
	// A root commit: diff from the empty tree of the repository's hash format.
	rc, out, errOut, err := s.git(ctx, root, Timeout, "hash-object", "--no-filters", "-t", "tree", os.DevNull)
	if err != nil {
		return "", err
	}
	if rc != 0 {
		return "", wire.Errorf(wire.CodeAgentError, "git hash-object failed: %s", cut(errOut, 300))
	}
	return strings.TrimSpace(out), nil
}

// parseNumstat reads `git diff --numstat -z -M`: "add\tdel\tpath\0", or for a rename or copy
// "add\tdel\t\0old\0new\0". A binary file counts "-" for both.
func parseNumstat(out string) []wire.GitDiffStat {
	files := []wire.GitDiffStat{}
	records := strings.Split(out, "\x00")
	for i := 0; i < len(records); i++ {
		parts := strings.SplitN(records[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		f := wire.GitDiffStat{Path: parts[2]}
		if parts[0] == "-" && parts[1] == "-" {
			f.Binary = wire.Ptr(true)
		} else {
			f.Additions, _ = strconv.ParseInt(parts[0], 10, 64)
			f.Deletions, _ = strconv.ParseInt(parts[1], 10, 64)
		}
		if f.Path == "" && i+2 < len(records) {
			f.OldPath = wire.Ptr(records[i+1])
			f.Path = records[i+2]
			i += 2
		}
		files = append(files, f)
	}
	return files
}

// Revs answers git.revs: HEAD, @{u}, the default branch and HEAD's merge-base with it, and the
// refs asked for, each resolved to a full SHA (null when it does not resolve).
func (s *Service) Revs(c *rpc.Call, p *wire.GitRevsParams) (wire.GitRevsResult, error) {
	path, err := s.Fence.Resolve(p.Cwd, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.GitRevsResult{}, err
	}
	if len(p.Refs) > 32 {
		return wire.GitRevsResult{}, wire.Errorf(wire.CodeBadParams, "at most 32 refs")
	}
	for _, ref := range p.Refs {
		if err := checkRev("ref", ref); err != nil {
			return wire.GitRevsResult{}, err
		}
	}
	root, err := s.root(c.Ctx, path)
	if err != nil || root == "" {
		return wire.GitRevsResult{IsRepo: false}, err
	}
	resolve := func(rev string) *string {
		rc, out, _, err := s.git(c.Ctx, root, Timeout, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
		if err != nil || rc != 0 {
			return nil
		}
		return opt(strings.TrimSpace(out))
	}
	res := wire.GitRevsResult{IsRepo: true, Root: opt(root), Head: resolve("HEAD"), Upstream: resolve("@{u}"), Refs: []wire.GitRev{}}
	if _, branch, _, _ := s.git(c.Ctx, root, Timeout, "branch", "--show-current"); strings.TrimSpace(branch) != "" {
		res.Branch = opt(strings.TrimSpace(branch))
	}
	if rc, name, _, _ := s.git(c.Ctx, root, Timeout, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); rc == 0 {
		res.UpstreamRef = opt(strings.TrimSpace(name))
	}
	if def, ref := s.defaultBranch(c.Ctx, root); def != "" {
		res.DefaultBranch = opt(def)
		if res.Head != nil {
			if rc, out, _, _ := s.git(c.Ctx, root, Timeout, "merge-base", "HEAD", ref); rc == 0 {
				res.MergeBase = opt(strings.TrimSpace(out))
			}
		}
	}
	for _, ref := range p.Refs {
		res.Refs = append(res.Refs, wire.GitRev{Ref: ref, SHA: resolve(ref)})
	}
	return res, nil
}

// defaultBranch names the repository's default branch and the ref to compare against: origin/HEAD's
// branch, else main or master (remote-tracking first, then local); "" when there is none.
func (s *Service) defaultBranch(ctx context.Context, root string) (string, string) {
	if rc, head, _, _ := s.git(ctx, root, Timeout, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); rc == 0 {
		ref := strings.TrimSpace(head)
		return strings.TrimPrefix(ref, "origin/"), ref
	}
	for _, name := range []string{"main", "master"} {
		for _, ref := range []string{"refs/remotes/origin/" + name, "refs/heads/" + name} {
			if rc, _, _, _ := s.git(ctx, root, Timeout, "rev-parse", "--verify", "--quiet", ref); rc == 0 {
				return name, ref
			}
		}
	}
	return "", ""
}

// Branches answers git.branches.
func (s *Service) Branches(c *rpc.Call, p *wire.GitCwdParams) (wire.GitBranchesResult, error) {
	path, err := s.Fence.Resolve(p.Cwd, wire.Val(p.AllowOutsideHome, false))
	if err != nil {
		return wire.GitBranchesResult{}, err
	}
	root, err := s.root(c.Ctx, path)
	if err != nil || root == "" {
		return wire.GitBranchesResult{IsRepo: false, Branches: []string{}}, err
	}
	_, out, _, err := s.git(c.Ctx, root, Timeout, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return wire.GitBranchesResult{}, err
	}
	branches := []string{}
	for _, b := range strings.Split(out, "\n") {
		if b = strings.TrimSpace(b); b != "" {
			branches = append(branches, b)
		}
	}
	_, current, _, _ := s.git(c.Ctx, root, Timeout, "branch", "--show-current")
	result := wire.GitBranchesResult{IsRepo: true, Branches: branches, Current: opt(strings.TrimSpace(current))}
	if slices.Contains(branches, "main") {
		if upstream, err := s.mainUpstream(c.Ctx, root); err == nil {
			result.PublishedMain = opt(upstream.name)
		}
	}
	return result, nil
}

// WorktreeCreate answers git.worktreeCreate. A git failure is success: false with its message.
func (s *Service) WorktreeCreate(c *rpc.Call, p *wire.GitWorktreeCreateParams) (wire.GitWorktreeResult, error) {
	if err := rpc.Require("repo", p.Repo, "branch", p.Branch, "path", p.Path); err != nil {
		return wire.GitWorktreeResult{}, err
	}
	allow := wire.Val(p.AllowOutsideHome, false)
	repo, err := s.Fence.Resolve(p.Repo, allow)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	target, err := s.Fence.Resolve(p.Path, allow)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	root, err := s.root(c.Ctx, repo)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	if root == "" {
		return wire.GitWorktreeResult{}, wire.Errorf(wire.CodeBadParams, "%s is not a git repository", repo)
	}
	source := wire.Val(p.Source, "HEAD")
	timeout := Timeout
	if p.TimeoutMS != nil && *p.TimeoutMS > 0 {
		timeout = time.Duration(*p.TimeoutMS) * time.Millisecond
	}
	return s.addWorktree(c.Ctx, root, p.Branch, target, source, allow, timeout)
}

func (s *Service) addWorktree(ctx context.Context, root, branch, target, source string, allowOutside bool, timeout time.Duration) (wire.GitWorktreeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := source
	if strings.HasPrefix(source, publishedPrefix) {
		var err error
		base, err = s.fetchPublished(ctx, root, strings.TrimPrefix(source, publishedPrefix), allowOutside)
		if err != nil {
			return wire.GitWorktreeResult{Error: opt(err.Error()), FetchFailed: wire.Ptr(true)}, nil
		}
	}
	rc, _, msg, err := s.git(ctx, root, timeout, "worktree", "add", "-b", branch, "--", target, base)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	if rc != 0 {
		return wire.GitWorktreeResult{Error: opt(cut(msg, 500))}, nil
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		real = target
	}
	return wire.GitWorktreeResult{Success: true, Path: opt(real), Branch: opt(branch), SourceBranch: opt(source)}, nil
}

// WorktreesDir is where a session's own worktree goes, under the repository's main folder.
const WorktreesDir = ".claude/worktrees"

// NewWorktree makes a worktree on a new branch for a session to work in, as the web app does
// before it starts one: under the repository's main folder, named for the branch's last part.
// folder is anywhere inside the repository and from is what to branch off (HEAD when empty).
// It returns the repository's main folder and the worktree's.
func (s *Service) NewWorktree(ctx context.Context, folder, branch, from string) (repo, path string, err error) {
	repo, path, err = s.worktreeTarget(ctx, folder, branch)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Lstat(path); err == nil {
		return "", "", fmt.Errorf("there is already a worktree at %s; choose another branch name", path)
	}
	if from == "" {
		from = "HEAD"
	} else if strings.HasPrefix(from, "-") {
		return "", "", fmt.Errorf("%q is not something to branch from", from)
	}
	result, err := s.addWorktree(ctx, repo, branch, path, from, true, 2*time.Minute)
	if err != nil {
		return "", "", err
	}
	if !result.Success {
		return "", "", fmt.Errorf("git could not make the worktree: %s", wire.Val(result.Error, "unknown error"))
	}
	return repo, *result.Path, nil
}

func (s *Service) worktreeTarget(ctx context.Context, folder, branch string) (repo, path string, err error) {
	dir, err := s.Fence.Resolve(folder, true)
	if err != nil {
		return "", "", err
	}
	root, err := s.root(ctx, dir)
	if err != nil {
		return "", "", err
	}
	if root == "" {
		return "", "", fmt.Errorf("%s is not in a git repository, so it cannot have a branch of its own", folder)
	}
	// From a linked worktree, the new one still goes beside the others under the main folder.
	repo = root
	if rc, out, _, _ := s.git(ctx, root, Timeout, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir"); rc == 0 {
		if dirs := strings.Split(strings.TrimSpace(out), "\n"); len(dirs) == 2 && filepath.Clean(dirs[0]) != filepath.Clean(dirs[1]) && filepath.Base(filepath.Clean(dirs[1])) == ".git" {
			repo = filepath.Dir(filepath.Clean(dirs[1]))
		}
	}
	if rc, out, _, _ := s.git(ctx, repo, Timeout, "check-ref-format", "--branch", branch); rc != 0 || strings.TrimSpace(out) != branch || strings.HasPrefix(branch, "-") {
		return "", "", fmt.Errorf("%q is not a name a branch can have", branch)
	}
	leaf := branch[strings.LastIndex(branch, "/")+1:]
	path = filepath.Join(repo, WorktreesDir, leaf)
	if _, err := s.Fence.Resolve(path, true); err != nil {
		return "", "", err
	}

	return repo, path, nil
}

// WorktreeRemove answers git.worktreeRemove. A git failure is success: false with its message.
func (s *Service) WorktreeRemove(c *rpc.Call, p *wire.GitWorktreeRemoveParams) (wire.GitWorktreeResult, error) {
	allow := wire.Val(p.AllowOutsideHome, false)
	target, err := s.Fence.Resolve(p.Path, allow)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	base := target
	if r := wire.Val(p.Repo, ""); r != "" {
		if base, err = s.Fence.Resolve(r, allow); err != nil {
			return wire.GitWorktreeResult{}, err
		}
	}
	root, err := s.root(c.Ctx, base)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	if root == "" {
		return wire.GitWorktreeResult{}, wire.Errorf(wire.CodeBadParams, "%s is not a git repository", base)
	}
	args := []string{"worktree", "remove"}
	if wire.Val(p.Force, false) {
		args = append(args, "--force")
	}
	args = append(args, target)
	// Run from the main repository's directory: a worktree cannot remove itself from inside.
	dir := root
	if base == target {
		if rc, common, _, _ := s.git(c.Ctx, root, Timeout, "rev-parse", "--path-format=absolute", "--git-common-dir"); rc == 0 {
			dir = filepath.Dir(strings.TrimSpace(common))
		}
	}
	rc, _, errOut, err := s.git(c.Ctx, dir, Timeout, args...)
	if err != nil {
		return wire.GitWorktreeResult{}, err
	}
	if rc != 0 {
		return wire.GitWorktreeResult{Success: false, Path: opt(target), Error: opt(cut(errOut, 500))}, nil
	}
	return wire.GitWorktreeResult{Success: true, Path: opt(target)}, nil
}
