// Package mcpapp finds an MCP App's view in what a tool returned.
//
// Under the MCP Apps extension a tool's view is an HTML resource with a ui:// address. The host
// does not hold the MCP connection (the CLI does). A view that came back inside the result is
// passed on whole. A view the tool only names (_meta.ui.resourceUri in tools/list, the usual
// way) is passed on as its address, and read from the server through the CLI when a client asks
// (catalog.go; Claude Code only). The web client draws it, behind a Labs switch, in its
// sandboxed preview frame (web/src/session/McpAppView.tsx). Nothing here trusts the HTML: it is
// carried, never read.
package mcpapp

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// App is a view as the tool body carries it, under "app". Without HTML it is a view the tool
// names: the client reads it with session.mcpAppResource.
type App struct {
	URI  string `json:"uri"`
	HTML string `json:"html,omitempty"`
	// Structured is the result's structuredContent, which the view is handed with the result.
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	// PrefersBorder is the resource's _meta.ui.prefersBorder, when it says.
	PrefersBorder *bool `json:"prefersBorder,omitempty"`
}

// A tool body with its view must still be storable, with room to spare for the status and
// keys an item update adds around it.
const maxBody = session.MaxItemBody - 4<<10

// FromBlocks finds a view among MCP content blocks as a client that keeps them passes them on
// (Codex): the first embedded resource with a ui:// address holding HTML, as text or base64.
func FromBlocks(blocks []json.RawMessage) (App, bool) {
	for _, raw := range blocks {
		var b struct {
			Type     string `json:"type"`
			Resource struct {
				URI      string  `json:"uri"`
				MimeType string  `json:"mimeType"`
				Text     *string `json:"text"`
				Blob     *string `json:"blob"`
				Meta     struct {
					UI struct {
						PrefersBorder *bool `json:"prefersBorder"`
					} `json:"ui"`
				} `json:"_meta"`
			} `json:"resource"`
		}
		if json.Unmarshal(raw, &b) != nil || b.Type != "resource" || !isView(b.Resource.URI) || !isHTML(b.Resource.MimeType) {
			continue
		}
		var html string
		switch {
		case b.Resource.Text != nil:
			html = *b.Resource.Text
		case b.Resource.Blob != nil:
			d, err := base64.StdEncoding.DecodeString(*b.Resource.Blob)
			if err != nil {
				continue
			}
			html = string(d)
		}
		if strings.TrimSpace(html) == "" {
			continue
		}
		return App{URI: b.Resource.URI, HTML: html, PrefersBorder: b.Resource.Meta.UI.PrefersBorder}, true
	}
	return App{}, false
}

// Claude Code turns an embedded text resource into a text block of its own, dropping its type:
// "[Resource from <server> at <uri>] <text>" (2.1.347).
var claudeResource = regexp.MustCompile(`^\[Resource from (.+?) at (ui://\S+)\] `)

// FromClaudeText finds a view in a tool result's content as Claude Code passes it on. Only a
// resource the call's own server returned counts.
func FromClaudeText(content json.RawMessage, server string) (App, bool) {
	if server == "" {
		return App{}, false
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return App{}, false
	}
	for _, b := range blocks {
		if b.Type != "text" {
			continue
		}
		m := claudeResource.FindStringSubmatchIndex(b.Text)
		if m == nil || b.Text[m[2]:m[3]] != server || !isView(b.Text[m[4]:m[5]]) {
			continue
		}
		html := b.Text[m[1]:]
		if strings.TrimSpace(html) == "" {
			continue
		}
		return App{URI: b.Text[m[4]:m[5]], HTML: html}, true
	}
	return App{}, false
}

// Attach puts the view on a tool's body, with the result's structuredContent, unless the body
// would then be too large to store: a view is passed on whole or not at all.
func Attach(body map[string]any, app App, structured json.RawMessage) {
	if s := strings.TrimSpace(string(structured)); s != "" && s != "null" && json.Valid(structured) {
		app.Structured = structured
	}
	body["app"] = app
	if b, err := json.Marshal(body); err == nil && len(b) <= maxBody {
		return
	}
	if app.Structured != nil {
		// The view without its data is still worth showing; it is told the text result.
		app.Structured = nil
		body["app"] = app
		if b, err := json.Marshal(body); err == nil && len(b) <= maxBody {
			return
		}
	}
	delete(body, "app")
}

func isView(uri string) bool {
	return strings.HasPrefix(uri, "ui://") && len(uri) > len("ui://") && len(uri) <= 2048
}

// isHTML accepts text/html with or without the MCP Apps profile (text/html;profile=mcp-app),
// and a resource that names no type.
func isHTML(mime string) bool {
	t, _, _ := strings.Cut(mime, ";")
	t = strings.ToLower(strings.TrimSpace(t))
	return t == "" || t == "text/html"
}
