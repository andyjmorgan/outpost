package codex

import (
	"context"
	"encoding/json"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Inspect asks the app-server which tool servers this thread has (`mcpServerStatus/list`).
// Codex does not say what fills its context window beyond the totals the session already
// carries, so there is no breakdown to return.
func (rt *runtime) Inspect(_ context.Context) (*session.Details, error) {
	rt.mu.Lock()
	thread := rt.tr.ThreadID()
	rt.mu.Unlock()
	d := &session.Details{}
	cursor := any(nil)
	for page := 0; page < 10; page++ {
		res, err := rt.call("mcpServerStatus/list", map[string]any{"threadId": thread, "detail": "toolsAndAuthOnly", "cursor": cursor}, 20*time.Second)
		if err != nil {
			if rt.a.Logf != nil {
				rt.a.Logf("codex: mcpServerStatus/list: %v", err)
			}
			break
		}
		servers, next := mcpServers(res.Result)
		d.MCPServers = append(d.MCPServers, servers...)
		if next == "" {
			break
		}
		cursor = next
	}
	return d, nil
}

func mcpServers(raw json.RawMessage) ([]session.MCPServer, string) {
	var b struct {
		Data []struct {
			Name       string                     `json:"name"`
			Runtime    *string                    `json:"runtimeStatus"`
			Tools      map[string]json.RawMessage `json:"tools"`
			ToolsError *string                    `json:"toolsError"`
			Auth       string                     `json:"authStatus"`
		} `json:"data"`
		Next *string `json:"nextCursor"`
	}
	if json.Unmarshal(raw, &b) != nil {
		return nil, ""
	}
	out := make([]session.MCPServer, 0, len(b.Data))
	for _, s := range b.Data {
		status := "connected"
		if s.Runtime != nil {
			status = map[string]string{"connected": "connected", "starting": "connecting", "notStarted": "connecting",
				"authenticationRequired": "needs_auth", "failed": "failed", "cancelled": "disabled", "disabled": "disabled"}[*s.Runtime]
			if status == "" {
				status = *s.Runtime
			}
		}
		if s.Auth == "notLoggedIn" {
			status = "needs_auth"
		}
		srv := session.MCPServer{Name: s.Name, Status: status, Tools: len(s.Tools)}
		if s.ToolsError != nil && *s.ToolsError != "" {
			srv.Error = *s.ToolsError
			if status == "connected" {
				srv.Status = "failed"
			}
		}
		out = append(out, srv)
	}
	if b.Next != nil {
		return out, *b.Next
	}
	return out, ""
}
