package grok

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/liveness"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

var _ session.Importer = (*Adapter)(nil)

func (a *Adapter) Importable(ctx context.Context, q session.ImportQuery) ([]session.Importable, error) {
	list, err := a.sessions().Importable(ctx, q)
	return list, explain(err)
}

func (a *Adapter) ImportLookup(ctx context.Context, nativeID string) (*session.Importable, error) {
	one, err := a.sessions().ImportLookup(ctx, nativeID)
	return one, explain(err)
}

func (a *Adapter) ImportHistory(ctx context.Context, imp session.Importable, limit int) ([]session.ImportedMessage, error) {
	msgs, err := a.sessions().ImportHistory(ctx, imp, limit)
	return msgs, explain(err)
}

// sessions reads Grok's conversations with a process of its own. Grok lists every folder's,
// each with the branch it was on. A title Grok has not made yet is left empty. Its replay of a
// conversation has the reasoning in it too, which is left out.
func (a *Adapter) sessions() *acp.Sessions {
	return &acp.Sessions{
		CLI: "Grok CLI",
		Command: func(ctx context.Context) (*exec.Cmd, error) {
			cmd, err := a.command(ctx, "agent", "stdio")
			if err != nil {
				return nil, err
			}
			// Not in anybody's project: Grok keeps notes of the folders it is started in.
			cmd.Dir = os.TempDir()
			return cmd, nil
		},
		Hello: func(raw json.RawMessage) error {
			var h struct {
				hello
				AgentCapabilities struct {
					SessionCapabilities map[string]json.RawMessage
				}
			}
			if err := json.Unmarshal(raw, &h); err != nil {
				return err
			}
			if err := h.check(); err != nil {
				return err
			}
			if h.AgentCapabilities.SessionCapabilities["list"] == nil {
				return errors.New("this Grok CLI cannot list its conversations; update it")
			}
			return nil
		},
		Entry: func(imp *session.Importable, raw json.RawMessage) bool {
			var e struct {
				Meta struct {
					Session struct {
						Facets struct{ Branch string }
					} `json:"x.ai/session"`
				} `json:"_meta"`
			}
			if json.Unmarshal(raw, &e) == nil {
				imp.Branch = e.Meta.Session.Facets.Branch
			}
			return true
		},
		Live: a.live,
	}
}

// live: a Grok process holds a lock on the conversation's lease while it has it open; the file
// stays once it is closed. Where locks cannot be seen the conversation is listed as closed:
// Grok itself refuses to open one another process holds.
func (a *Adapter) live(id string) bool {
	home := grokHome(a.env())
	if home == "" {
		return false
	}
	held, err := liveness.Locked(filepath.Join(home, "agent-host", "session-leases", id+".lock"))
	return held && err == nil
}

// grokHome is where Grok keeps its state: GROK_HOME, else ~/.grok.
func grokHome(env []string) string {
	if home := hostenv.Get(env, "GROK_HOME"); home != "" {
		return home
	}
	if dir := hostenv.HomeOf(env); dir != "" {
		return filepath.Join(dir, ".grok")
	}
	return ""
}
