package session

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// MethodSessionsFolders answers where sessions have worked on this machine, most recent first:
// the New session dialog's recent folders.
const MethodSessionsFolders = wire.MethodSessionsFolders

const (
	foldersDefault = 10
	foldersMax     = 50
	// worktreesDir is where a session's own worktree is made inside its repository
	// (gitops.WorktreesDir); such a folder is listed as its repository.
	worktreesDir = "/.claude/worktrees/"
)

// FolderUse is one folder sessions have worked in, as sessions.folders lists it.
type FolderUse struct {
	Path     string    `json:"path"`
	LastUsed time.Time `json:"lastUsed"`
}

// Folders lists the folders sessions have worked in, most recently used first, each once, at
// most limit (10 by default, 50 at most). A session in a worktree of its own counts for its
// repository, since that is the folder a new session would be started from. Named agents
// keep their permanent chat in the home folder, which is not a choice of folder, so they are
// left out. Older sessions the machine only knows from its legacy list (MoreFolders) count too.
func (s *Service) Folders(ctx context.Context, limit int) ([]FolderUse, error) {
	if limit <= 0 {
		limit = foldersDefault
	}
	limit = min(limit, foldersMax)
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	var uses []FolderUse
	for _, sess := range sessions {
		if sess.Agent != nil {
			continue
		}
		path := sess.Cwd
		if sess.Git != nil && sess.Git.Worktree != nil && sess.Git.Repo != "" {
			path = sess.Git.Repo
		}
		uses = append(uses, FolderUse{Path: path, LastUsed: sess.UpdatedAt})
	}
	if s.MoreFolders != nil {
		uses = append(uses, s.MoreFolders()...)
	}
	slices.SortStableFunc(uses, func(a, b FolderUse) int { return b.LastUsed.Compare(a.LastUsed) })
	out := []FolderUse{}
	seen := map[string]bool{}
	for _, u := range uses {
		if !strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path+"/", worktreesDir) || seen[u.Path] {
			continue
		}
		seen[u.Path] = true
		out = append(out, u)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s *Service) registerFolders(r *rpc.Router) {
	r.Handle(MethodSessionsFolders, rpc.Typed(func(c *rpc.Call, p *struct {
		Limit int `json:"limit"`
	}) (any, error) {
		folders, err := s.Folders(c.Ctx, p.Limit)
		if err != nil {
			return nil, WireError(err)
		}
		return map[string]any{"folders": folders}, nil
	}), false)
}
