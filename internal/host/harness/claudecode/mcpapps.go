package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/mcpapp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// MCP Apps (SEP-1865). The CLI holds the connections to the tool servers, so everything a host
// of a view does goes through its control requests: `mcp_status` says which view each tool names
// and who may call it, `mcp_read_resource` reads a view (ui:// addresses only), and `mcp_call`
// runs a tool for a view on the server's one connection, so the view and the model see the same
// server state. None of them reaches the model.

// initCapabilities keeps what the CLI said it can do.
func (rt *runtime) initCapabilities(init json.RawMessage) {
	var b struct {
		Capabilities []string `json:"capabilities"`
	}
	_ = json.Unmarshal(init, &b)
	caps := make(map[string]bool, len(b.Capabilities))
	for _, c := range b.Capabilities {
		caps[c] = true
	}
	rt.mu.Lock()
	rt.capabilities = caps
	rt.mu.Unlock()
}

// readViews reads the tool servers' tools and the views they name, and passes on the view of
// any finished call that was waiting for the reading. One reading at a time.
func (rt *runtime) readViews() mcpapp.Catalog {
	rt.mu.Lock()
	if rt.viewsReading {
		c := rt.tr.Views()
		rt.mu.Unlock()
		return c
	}
	rt.viewsReading = true
	rt.mu.Unlock()
	res, err := rt.control(map[string]any{"subtype": "mcp_status"}, 20*time.Second)
	rt.mu.Lock()
	rt.viewsReading = false
	if err != nil {
		c := rt.tr.Views()
		rt.mu.Unlock()
		rt.a.logf("claude: mcp_status (views): %v", err)
		return c
	}
	c := mcpapp.FromStatus(res.Body)
	events := rt.tr.SetViews(c)
	rt.mu.Unlock()
	for _, e := range events {
		rt.out.Send(e)
	}
	return c
}

// listed finds a tool of a server, reading the servers again if the last reading lacks it.
func (rt *runtime) listed(server, tool string) (mcpapp.Server, mcpapp.Tool, bool) {
	rt.mu.Lock()
	c := rt.tr.Views()
	rt.mu.Unlock()
	if s, t, ok := c.Find(server, tool); ok {
		return s, t, true
	}
	return rt.readViews().Find(server, tool)
}

// MCPAppView reads a view from its server. Only a view one of the server's tools names is
// read: a client cannot use this to read the server's other resources.
func (rt *runtime) MCPAppView(_ context.Context, server, uri string) (*session.MCPAppView, error) {
	if !mcpapp.IsView(uri) {
		return nil, errors.New("not a view's address")
	}
	rt.mu.Lock()
	srv, ok := rt.tr.Views()[server]
	rt.mu.Unlock()
	if !ok || !srv.Serves(uri) {
		if srv, ok = rt.readViews()[server]; !ok {
			return nil, fmt.Errorf("the tool server %s is not connected", server)
		}
		if !srv.Serves(uri) {
			return nil, fmt.Errorf("no tool of %s names that view", server)
		}
	}
	res, err := rt.control(map[string]any{"subtype": "mcp_read_resource", "serverName": srv.Name, "uri": uri}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	r, err := mcpapp.FromRead(res.Body, uri)
	if err != nil {
		return nil, err
	}
	return &session.MCPAppView{URI: r.URI, HTML: r.HTML, CSP: r.CSP, Permissions: r.Permissions, PrefersBorder: r.PrefersBorder}, nil
}

// MCPAppCall runs a tool for a view, on the view's own server. The tool must be one the server
// lets a view call (its visibility includes "app"). One only a view can call, or one that says
// it changes nothing, runs at once. Any other is a tool the model could call too, so it is
// decided as the model's own call would be: by the session's permission mode and rules, which
// may ask the person. The result goes to the view and not to the model.
func (rt *runtime) MCPAppCall(_ context.Context, server, tool string, arguments json.RawMessage) (*session.MCPAppResult, error) {
	_, listed, ok := rt.listed(server, mcpapp.Normalize(tool))
	if !ok {
		return nil, fmt.Errorf("%s has no tool named %s", server, tool)
	}
	if !listed.App {
		return nil, fmt.Errorf("%s does not let a view call %s", server, tool)
	}
	var args map[string]any
	if len(arguments) > 0 && string(arguments) != "null" {
		if err := json.Unmarshal(arguments, &args); err != nil {
			return nil, errors.New("the arguments must be an object")
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	rt.mu.Lock()
	caps := rt.capabilities
	rt.mu.Unlock()
	req := map[string]any{"subtype": "mcp_call", "tool": mcpapp.CallName(server, tool), "arguments": args}
	if caps["mcp_call_result_not_for_model_v1"] {
		req["result_not_for_model"] = true
	}
	wait := 2 * time.Minute
	if listed.Model && !listed.ReadOnly {
		if !caps["mcp_call_check_permissions_v1"] {
			return nil, fmt.Errorf("this version of Claude Code cannot ask before a view calls %s", tool)
		}
		req["check_permissions"] = true
		wait = 10 * time.Minute // the person may be asked
	}
	res, err := rt.control(req, wait)
	if err != nil {
		if res != nil {
			// The tool ran and said no: that is a result for the view, not a failure to reach it.
			return &session.MCPAppResult{Content: textContent(err.Error()), IsError: true}, nil
		}
		return nil, err
	}
	return mcpAppResult(res.Body), nil
}

// mcpAppResult reads an `mcp_call` answer as a tools/call result. With result_not_for_model
// the content is the server's own blocks; an older CLI flattens it to text.
func mcpAppResult(raw json.RawMessage) *session.MCPAppResult {
	var b struct {
		Content    json.RawMessage `json:"content"`
		Structured json.RawMessage `json:"structuredContent"`
		IsError    bool            `json:"isError"`
	}
	_ = json.Unmarshal(raw, &b)
	out := &session.MCPAppResult{Content: b.Content, IsError: b.IsError}
	var text string
	if json.Unmarshal(b.Content, &text) == nil {
		out.Content = textContent(text)
	} else if len(b.Content) == 0 || b.Content[0] != '[' {
		out.Content = json.RawMessage(`[]`)
	}
	if len(b.Structured) > 0 && b.Structured[0] == '{' {
		out.Structured = b.Structured
	}
	return out
}

func textContent(text string) json.RawMessage {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return b
}
