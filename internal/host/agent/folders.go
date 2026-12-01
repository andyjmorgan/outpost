package agent

import (
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// legacyFolders gives sessions.folders the folders of sessions the machine knows only from
// its legacy list (claude.sessions.list), which the session store never held.
func legacyFolders(list []wire.ClaudeSession) []session.FolderUse {
	out := make([]session.FolderUse, 0, len(list))
	for _, s := range list {
		if s.Cwd == nil || *s.Cwd == "" {
			continue
		}
		var at time.Time
		if s.UpdatedAt != nil {
			at, _ = time.Parse(time.RFC3339Nano, *s.UpdatedAt)
		}
		out = append(out, session.FolderUse{Path: *s.Cwd, LastUsed: at})
	}
	return out
}
