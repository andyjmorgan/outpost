package mcpapp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// Tool is what a server's tools/list says of one tool, as far as MCP Apps goes (SEP-1865).
type Tool struct {
	// URI is the view the tool names (_meta.ui.resourceUri, or the older flat
	// _meta["ui/resourceUri"]); empty when it names none.
	URI string
	// Model and App are the tool's audiences (_meta.ui.visibility; both when it says nothing).
	// A view may only call a tool whose audience includes it.
	Model, App bool
	// ReadOnly is the tool's own word that it changes nothing (annotations.readOnlyHint).
	ReadOnly bool
}

// Server is one connected tool server.
type Server struct {
	// Name is the server's name as the CLI lists it, which is what its control requests take.
	Name  string
	Tools map[string]Tool // by the tool's name as a call spells it (Normalize)
}

// Catalog is the connected tool servers, by the name a tool call spells them with: the middle
// of mcp__<server>__<tool>.
type Catalog map[string]Server

// Normalize is how Claude Code spells a server's or tool's name inside mcp__<server>__<tool>.
func Normalize(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		}
		return '_'
	}, name)
}

// CallName is a tool's full name, as Claude Code's mcp_call takes it.
func CallName(server, tool string) string {
	return "mcp__" + Normalize(server) + "__" + Normalize(tool)
}

// FromStatus reads Claude Code's mcp_status answer. Only connected servers are listed: one
// still connecting has no tools to say anything of yet.
func FromStatus(raw json.RawMessage) Catalog {
	var b struct {
		Servers []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Tools  []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnly     bool `json:"readOnly"`
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
				Meta map[string]json.RawMessage `json:"_meta"`
			} `json:"tools"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &b) != nil {
		return nil
	}
	c := Catalog{}
	for _, s := range b.Servers {
		if s.Status != "connected" || s.Name == "" {
			continue
		}
		srv := Server{Name: s.Name, Tools: map[string]Tool{}}
		for _, t := range s.Tools {
			tool := Tool{Model: true, App: true, ReadOnly: t.Annotations.ReadOnly || t.Annotations.ReadOnlyHint}
			var ui struct {
				ResourceURI string           `json:"resourceUri"`
				Visibility  *json.RawMessage `json:"visibility"`
			}
			if raw, ok := t.Meta["ui"]; ok && json.Unmarshal(raw, &ui) == nil {
				tool.URI = ui.ResourceURI
				if ui.Visibility != nil && string(*ui.Visibility) != "null" {
					// What is listed, and nothing else: a list that cannot be read names nobody.
					var seen []string
					_ = json.Unmarshal(*ui.Visibility, &seen)
					tool.Model, tool.App = false, false
					for _, v := range seen {
						tool.Model = tool.Model || v == "model"
						tool.App = tool.App || v == "app"
					}
				}
			}
			if tool.URI == "" {
				var flat string
				if json.Unmarshal(t.Meta["ui/resourceUri"], &flat) == nil {
					tool.URI = flat
				}
			}
			if !isView(tool.URI) {
				tool.URI = ""
			}
			srv.Tools[Normalize(t.Name)] = tool
		}
		c[Normalize(s.Name)] = srv
	}
	return c
}

// Find is a tool of a server, both spelled as a tool call spells them.
func (c Catalog) Find(server, tool string) (Server, Tool, bool) {
	s, ok := c[server]
	if !ok {
		return Server{}, Tool{}, false
	}
	t, ok := s.Tools[tool]
	return s, t, ok
}

// Serves says whether any tool of the server names the view: only then is it read for a client.
func (s Server) Serves(uri string) bool {
	if uri == "" {
		return false
	}
	for _, t := range s.Tools {
		if t.URI == uri {
			return true
		}
	}
	return false
}

// SplitName takes mcp__<server>__<tool> apart.
func SplitName(name string) (server, tool string, ok bool) {
	parts := strings.SplitN(name, "__", 3)
	if len(parts) != 3 || parts[0] != "mcp" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// MaxHTML is the largest view passed on to a client.
const MaxHTML = 4 << 20

// Resource is a view as read from its server (resources/read).
type Resource struct {
	URI  string `json:"uri"`
	HTML string `json:"html"`
	// CSP and Permissions are the resource's _meta.ui.csp and _meta.ui.permissions, as the
	// server declared them: what the view asks to be let reach. Passed on, not acted on here.
	CSP           json.RawMessage `json:"csp,omitempty"`
	Permissions   json.RawMessage `json:"permissions,omitempty"`
	PrefersBorder *bool           `json:"prefersBorder,omitempty"`
}

// FromRead finds the view in a resources/read result: the content at that address holding HTML.
func FromRead(raw json.RawMessage, uri string) (*Resource, error) {
	var b struct {
		Contents []struct {
			URI      string  `json:"uri"`
			MimeType string  `json:"mimeType"`
			Text     *string `json:"text"`
			Blob     *string `json:"blob"`
			Meta     struct {
				UI struct {
					CSP           json.RawMessage `json:"csp"`
					Permissions   json.RawMessage `json:"permissions"`
					PrefersBorder *bool           `json:"prefersBorder"`
				} `json:"ui"`
			} `json:"_meta"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, errors.New("the server's answer could not be read")
	}
	for _, c := range b.Contents {
		if c.URI != uri || !isHTML(c.MimeType) {
			continue
		}
		var html string
		switch {
		case c.Text != nil:
			html = *c.Text
		case c.Blob != nil:
			d, err := base64.StdEncoding.DecodeString(*c.Blob)
			if err != nil {
				continue
			}
			html = string(d)
		}
		if strings.TrimSpace(html) == "" {
			continue
		}
		if len(html) > MaxHTML {
			return nil, errors.New("the view is too large to show")
		}
		r := &Resource{URI: uri, HTML: html, PrefersBorder: c.Meta.UI.PrefersBorder}
		if object(c.Meta.UI.CSP) {
			r.CSP = c.Meta.UI.CSP
		}
		if object(c.Meta.UI.Permissions) {
			r.Permissions = c.Meta.UI.Permissions
		}
		return r, nil
	}
	return nil, errors.New("the server returned no HTML view at that address")
}

func object(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return strings.HasPrefix(s, "{") && json.Valid(raw) && len(raw) <= 16<<10
}

// IsView says whether an address is a view's.
func IsView(uri string) bool { return isView(uri) }
