package claudecode

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Inspect asks the CLI what it is running with: `get_context_usage` (what fills the window) and
// `mcp_status` (the tool servers). Both are control requests; neither reaches the model.
func (rt *runtime) Inspect(_ context.Context) (*session.Details, error) {
	d := &session.Details{}
	if res, err := rt.control(map[string]any{"subtype": "get_context_usage"}, 20*time.Second); err == nil {
		d.Context = contextDetail(res.Body)
	} else {
		rt.a.logf("claude: get_context_usage: %v", err)
	}
	if res, err := rt.control(map[string]any{"subtype": "mcp_status"}, 20*time.Second); err == nil {
		d.MCPServers = mcpServers(res.Body)
	} else {
		rt.a.logf("claude: mcp_status: %v", err)
	}
	return d, nil
}

// measure passes on how full the context is, for the session to keep: Claude Code's figure
// for the session itself, which its details read live.
func (rt *runtime) measure() {
	res, err := rt.control(map[string]any{"subtype": "get_context_usage"}, 20*time.Second)
	if err != nil {
		rt.a.logf("claude: get_context_usage: %v", err)
		return
	}
	if c := contextDetail(res.Body); c != nil {
		rt.out.Send(session.AdapterEvent{Kind: session.EventMeta, ContextUsage: &session.ContextUsage{Used: c.Used, Window: c.Window}})
	}
}

// contextDetail reads a `get_context_usage` answer. Free space is the absence of the rest, so
// it is not a part.
func contextDetail(raw json.RawMessage) *session.ContextDetail {
	var b struct {
		Categories []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Tokens int64  `json:"tokens"`
			Kind   string `json:"kind"`
		} `json:"categories"`
		Total       int64 `json:"totalTokens"`
		Max         int64 `json:"maxTokens"`
		AutoCompact int64 `json:"autoCompactThreshold"`
		AutoOn      bool  `json:"isAutoCompactEnabled"`
		MemoryFiles []struct {
			Path   string `json:"path"`
			Tokens int64  `json:"tokens"`
		} `json:"memoryFiles"`
		MCPTools []json.RawMessage `json:"mcpTools"`
		Skills   struct {
			Total int `json:"totalSkills"`
		} `json:"skills"`
		Commands struct {
			Total int `json:"totalCommands"`
		} `json:"slashCommands"`
		Messages map[string]json.RawMessage `json:"messageBreakdown"`
	}
	if json.Unmarshal(raw, &b) != nil || b.Max <= 0 {
		return nil
	}
	c := &session.ContextDetail{Used: b.Total, Window: b.Max, MCPTools: len(b.MCPTools), Skills: b.Skills.Total, Commands: b.Commands.Total}
	if b.AutoOn {
		c.AutoCompactAt = b.AutoCompact
	}
	var attributed int64
	for _, cat := range b.Categories {
		kind := map[string]string{"used": "used", "deferred": "deferred", "buffer": "reserved"}[cat.Kind]
		if kind == "" || cat.Tokens <= 0 {
			continue // free space, or a kind this code has not met
		}
		name := strings.TrimSuffix(cat.Name, " (deferred)")
		c.Parts = append(c.Parts, session.ContextPart{Name: name, Tokens: cat.Tokens, Kind: kind})
		if kind == "used" {
			attributed += cat.Tokens
		}
	}
	// The conversation itself is whatever the named parts do not account for.
	if rest := b.Total - attributed; rest > 0 {
		c.Parts = append(c.Parts, session.ContextPart{Name: "Messages", Tokens: rest, Kind: "used"})
	}
	for _, f := range b.MemoryFiles {
		c.MemoryFiles = append(c.MemoryFiles, session.ContextFile{Path: f.Path, Tokens: f.Tokens})
	}
	return c
}

// mcpServers reads an `mcp_status` answer. Only a server's name, state and size are kept: its
// address and configuration stay on the machine.
func mcpServers(raw json.RawMessage) []session.MCPServer {
	var b struct {
		Servers []struct {
			Name   string            `json:"name"`
			Status string            `json:"status"`
			Scope  string            `json:"scope"`
			Error  string            `json:"error"`
			Tools  []json.RawMessage `json:"tools"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	out := make([]session.MCPServer, 0, len(b.Servers))
	for _, s := range b.Servers {
		status := strings.ReplaceAll(s.Status, "-", "_")
		if status == "pending" {
			status = "connecting"
		}
		out = append(out, session.MCPServer{Name: s.Name, Status: status, Tools: len(s.Tools), Scope: s.Scope, Error: s.Error})
	}
	return out
}
