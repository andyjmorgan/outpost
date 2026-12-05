package gitops

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Progress contains only measurements from Git, never transport diagnostics or URLs.
type Progress struct {
	Phase     string `json:"phase"`
	Operation string `json:"operation,omitempty"`
	Done      int64  `json:"done,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Commit    string `json:"commit,omitempty"`
}

type preparationRun struct {
	report  func(Progress) error
	current Progress
	line    []byte
	last    time.Time
}

func (r *preparationRun) phase(phase, commit string) error {
	r.current = Progress{Phase: phase, Commit: commit}
	r.line = nil
	r.last = time.Time{}
	return r.report(r.current)
}

// limitedError keeps the first max bytes (8192 when unset) of what git says on standard error
// and drops the rest.
type limitedError struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedError) Write(p []byte) (int, error) {
	n := len(p)
	if space := cmp.Or(w.max, 8192) - w.buf.Len(); space > 0 {
		w.buf.Write(p[:min(space, n)])
	}
	return n, nil
}

var gitCounter = regexp.MustCompile(`^(Receiving objects|Resolving deltas|Updating files|Filtering content):\s*\d+%\s*\((\d+)/(\d+)\)`)

func (r *preparationRun) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != '\r' && b != '\n' {
			if len(r.line) < 256 {
				r.line = append(r.line, b)
			}
			continue
		}
		m := gitCounter.FindSubmatch(r.line)
		r.line = r.line[:0]
		if m == nil {
			continue
		}
		done, _ := strconv.ParseInt(string(m[2]), 10, 64)
		total, _ := strconv.ParseInt(string(m[3]), 10, 64)
		op := string(m[1])
		if total <= 0 || done > total || (op == r.current.Operation && done != total && time.Since(r.last) < time.Second) {
			continue
		}
		r.current.Operation, r.current.Done, r.current.Total = op, done, total
		r.last = time.Now()
		if err := r.report(r.current); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Only the target check and publication need serialization. A queued job remains cancellable.
var publishWorktree = make(chan struct{}, 1)

var ErrCleanup = errors.New("could not clean up the private checkout")

// PrepareWorktree does the expensive checkout detached in a private staging directory.
// The final branch and path become visible only after checkout and the cancellation barrier.
func (s *Service) PrepareWorktree(ctx context.Context, folder, branch, from, key string, report func(Progress) error) (resultRepo, resultPath string, resultErr error) {
	job := &preparationRun{report: report}
	worker := *s
	worker.job = job
	repo, path, err := worker.worktreeTarget(ctx, folder, branch)
	if err != nil {
		return "", "", err
	}
	if strings.ContainsAny(key, "/\\") || !strings.HasPrefix(key, "prep_") {
		return "", "", errors.New("invalid preparation id")
	}
	run := func(dir string, args ...string) (string, error) {
		rc, out, msg, err := worker.git(ctx, dir, Timeout, args...)
		if err != nil {
			return "", err
		}
		if rc != 0 {
			return "", fmt.Errorf("git %s: %s", args[0], cut(msg, 400))
		}
		return strings.TrimSpace(out), nil
	}
	// Only resume publication of this exact request. Never reset a checkout someone
	// has since moved to another commit or branch.
	if st, err := os.Lstat(path); err == nil {
		if st.IsDir() {
			root, _ := worker.root(ctx, path)
			admin, _ := run(path, "rev-parse", "--absolute-git-dir")
			head, _ := run(path, "rev-parse", "--verify", "HEAD")
			ref, _ := run(path, "symbolic-ref", "-q", "HEAD")
			if root == path && admin != "" && head != "" {
				mark, _ := os.ReadFile(filepath.Join(admin, "outpost-preparation"))
				if string(mark) == marker(key, branch, from, head) && (ref == "" || ref == "refs/heads/"+branch) {
					if err := job.phase("finalizing", head); err != nil {
						return "", "", err
					}
					if ref == "" {
						if _, err := run(path, "switch", "--no-track", "-c", branch); err != nil {
							return "", "", err
						}
					}
					return repo, path, nil
				}
			}
		}
		return "", "", fmt.Errorf("there is already a worktree at %s; choose another branch name", path)
	} else if !os.IsNotExist(err) {
		return "", "", err
	}
	if rc, _, _, _ := worker.git(ctx, repo, Timeout, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); rc == 0 {
		return "", "", fmt.Errorf("branch %s already exists", branch)
	}
	base := from
	if strings.HasPrefix(from, publishedPrefix) {
		if err := job.phase("fetch", ""); err != nil {
			return "", "", err
		}
		base, err = worker.fetchPublished(ctx, repo, strings.TrimPrefix(from, publishedPrefix), true)
	} else {
		if base == "" {
			base = "HEAD"
		}
		base, err = run(repo, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	}
	if err != nil {
		return "", "", err
	}
	if err := job.phase("checkout", base); err != nil {
		return "", "", err
	}
	parent := filepath.Dir(path)
	if _, err := s.Fence.Resolve(parent, true); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", "", err
	}
	// Stable private name lets a retry remove its own interrupted staging checkout.
	stage := filepath.Join(parent, "."+key)
	if err := os.Mkdir(stage, 0700); err != nil {
		if !os.IsExist(err) {
			return "", "", err
		}
		if err := s.removeStage(repo, stage, key); err != nil {
			return "", "", err
		}
		if err := os.Mkdir(stage, 0700); err != nil {
			return "", "", err
		}
	}
	if err := os.WriteFile(filepath.Join(stage, "owner"), []byte(key), 0600); err != nil {
		return "", "", err
	}
	defer func() {
		if err := s.removeStage(repo, stage, key); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("%w: %w", ErrCleanup, err))
		}
	}()
	tree := filepath.Join(stage, "tree")
	if _, err := run(repo, "worktree", "add", "--detach", "--no-checkout", "--", tree, base); err != nil {
		return "", "", err
	}
	if _, err := run(tree, "checkout", "--progress", "--force", "--detach", base); err != nil {
		return "", "", err
	}
	admin, err := run(tree, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(admin, "outpost-preparation"), []byte(marker(key, branch, from, base)), 0600); err != nil {
		return "", "", err
	}
	select {
	case publishWorktree <- struct{}{}:
		defer func() { <-publishWorktree }()
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	if err := job.phase("finalizing", base); err != nil {
		return "", "", err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return "", "", errors.New("the target path is already in use")
	}
	// Rename the detached worktree first, so cancellation or a failed checkout never
	// leaves a new branch. Creating the branch is an atomic Git ref operation.
	if _, err := run(repo, "worktree", "move", "--", tree, path); err != nil {
		return "", "", err
	}
	if _, err := run(path, "switch", "--no-track", "-c", branch); err != nil {
		// Once visible, leave this checkout intact. Its marker allows a retry.
		return "", "", err
	}
	return repo, path, nil
}

func marker(key, branch, from, commit string) string {
	return strings.Join([]string{key, branch, from, commit}, "\x00")
}

// DiscardPreparation removes the private checkout left by this job after a host restart.
func (s *Service) DiscardPreparation(ctx context.Context, folder, branch, key string) error {
	if strings.ContainsAny(key, "/\\") || !strings.HasPrefix(key, "prep_") {
		return errors.New("invalid preparation id")
	}
	repo, path, err := s.worktreeTarget(ctx, folder, branch)
	if err != nil {
		return err
	}
	return s.removeStage(repo, filepath.Join(filepath.Dir(path), "."+key), key)
}

func (s *Service) removeStage(repo, stage, key string) error {
	st, err := os.Lstat(stage)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid private staging directory")
	}
	if _, err := s.Fence.Resolve(stage, true); err != nil {
		return err
	}
	if err := s.Fence.Encloses(stage); err != nil {
		return err
	}
	mark, err := os.ReadFile(filepath.Join(stage, "owner"))
	if err != nil || string(mark) != key {
		return errors.New("the private staging directory is already in use")
	}
	tree := filepath.Join(stage, "tree")
	// Git may have created only part of its private checkout before cancellation.
	if st, err := os.Lstat(tree); err == nil && !st.IsDir() {
		return errors.New("unexpected file in private checkout")
	}
	cleaner := *s
	cleaner.job = &preparationRun{report: func(Progress) error { return nil }}
	ctx := context.Background()
	rc, _, msg, err := cleaner.git(ctx, repo, Timeout, "worktree", "remove", "--force", "--", tree)
	if err != nil {
		return err
	}
	if rc != 0 {
		// An interruption before registration or a successful move leaves nothing
		// for Git to unregister. Preserve a still-registered checkout for a retry.
		rc, list, _, err := cleaner.git(ctx, repo, Timeout, "worktree", "list", "--porcelain", "-z")
		if err != nil {
			return err
		}
		if rc != 0 || strings.Contains(list, "worktree "+tree+"\x00") {
			return fmt.Errorf("git worktree remove: %s", cut(msg, 400))
		}
	}
	return os.RemoveAll(stage)
}
