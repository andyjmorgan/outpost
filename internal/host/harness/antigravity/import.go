package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/liveness"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

var _ session.Importer = (*Adapter)(nil)

func (a *Adapter) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	return a.sessions().Importable(ctx, q)
}

func (a *Adapter) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	return a.sessions().ImportLookup(ctx, nativeID)
}

func (a *Adapter) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	return a.sessions().ImportHistory(ctx, imp, limit)
}

// sessions reads Antigravity's conversations with a process of its own. Antigravity lists
// every folder's in one page, with no branch or model, and leaves out the empty ones.
func (a *Adapter) sessions() *acp.Sessions {
	return &acp.Sessions{
		CLI: "Antigravity",
		Command: func(ctx context.Context) (*exec.Cmd, error) {
			cmd, err := a.command(ctx, "acp")
			if err != nil {
				return nil, err
			}
			cmd.Dir = os.TempDir()
			return cmd, nil
		},
		Hello: func(raw json.RawMessage) error {
			var h struct {
				ProtocolVersion   int
				AgentInfo         struct{ Version string }
				AgentCapabilities struct {
					SessionCapabilities map[string]json.RawMessage
				}
			}
			if json.Unmarshal(raw, &h) != nil || h.ProtocolVersion != 1 || !SupportsACP(h.AgentInfo.Version) {
				return errors.New("Gemini requires Antigravity CLI 1.5.1 or later with ACP v1")
			}
			if h.AgentCapabilities.SessionCapabilities["list"] == nil {
				return errors.New("this Antigravity CLI cannot list its conversations; update it")
			}
			return nil
		},
		BeforeLoad: func(ctx context.Context, p *acp.Probe) error {
			return p.Call("authenticate", object{"methodId": "oauth-personal"}, nil, nil)
		},
		Entry: func(imp *session.Importable, _ json.RawMessage) bool {
			// Throwaway runs (Outpost's own tests among them) are left out.
			return !temporary(imp.Cwd)
		},
		Live: a.live,
	}
}

// live: Antigravity takes no lock, but a process with the conversation open keeps its
// database open. Where that cannot be seen, the conversation is taken to be open: Antigravity
// would not stop a second process writing to it.
func (a *Adapter) live(id string) bool {
	home := hostenv.HomeOf(a.env())
	if home == "" {
		return true
	}
	open, err := liveness.Open(filepath.Join(home, ".gemini", "antigravity-cli", "conversations", id+".db"))
	return open || err != nil
}

func (a *Adapter) env() []string {
	if a.Env != nil {
		return a.Env()
	}
	return os.Environ()
}

// temporary reports whether dir is in a temporary folder.
func temporary(dir string) bool {
	if dir == "" {
		return false
	}
	for _, tmp := range []string{os.TempDir(), "/tmp"} {
		if tmp = filepath.Clean(tmp); tmp == "" || tmp == "/" || tmp == "." {
			continue
		}
		if rel, err := filepath.Rel(tmp, filepath.Clean(dir)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
