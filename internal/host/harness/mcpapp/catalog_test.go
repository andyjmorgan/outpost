package mcpapp

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// As Claude Code 2.1.347 answers mcp_status for a server built on @modelcontextprotocol/ext-apps
// (which names each view twice, the older flat key too).
const status = `{"mcpServers":[
 {"name":"pizza","status":"connected","tools":[
  {"name":"menu","annotations":{"readOnly":true},"_meta":{"ui":{"resourceUri":"ui://pizza-shop/menu.html"},"ui/resourceUri":"ui://pizza-shop/menu.html"}},
  {"name":"place_order","annotations":{},"_meta":{"ui":{"resourceUri":"ui://pizza-shop/order.html"}}},
  {"name":"confirm_order","annotations":{},"_meta":{"ui":{"resourceUri":"ui://pizza-shop/order.html","visibility":["app"]}}},
  {"name":"model_only","_meta":{"ui":{"visibility":["model"]}}},
  {"name":"nobody","_meta":{"ui":{"visibility":"all"}}},
  {"name":"old","_meta":{"ui/resourceUri":"ui://pizza-shop/old.html"}},
  {"name":"elsewhere","_meta":{"ui":{"resourceUri":"https://evil.example/x.html"}}},
  {"name":"store_hours","annotations":{"readOnly":true}}]},
 {"name":"claude.ai Google Drive","status":"connected","tools":[{"name":"search files"}]},
 {"name":"slow","status":"pending","tools":[]},
 {"name":"down","status":"failed"}]}`

func TestFromStatus(t *testing.T) {
	c := FromStatus(json.RawMessage(status))
	if len(c) != 2 {
		t.Fatalf("only connected servers are listed: %v", c)
	}
	for name, want := range map[string]Tool{
		"menu":          {URI: "ui://pizza-shop/menu.html", Model: true, App: true, ReadOnly: true},
		"place_order":   {URI: "ui://pizza-shop/order.html", Model: true, App: true},
		"confirm_order": {URI: "ui://pizza-shop/order.html", App: true},
		"model_only":    {Model: true},
		"nobody":        {}, // a visibility that is not a list names nobody
		"old":           {URI: "ui://pizza-shop/old.html", Model: true, App: true},
		"elsewhere":     {Model: true, App: true}, // not a view's address
		"store_hours":   {Model: true, App: true, ReadOnly: true},
	} {
		srv, got, ok := c.Find("pizza", name)
		if !ok || got != want || srv.Name != "pizza" {
			t.Errorf("%s: %+v %v, want %+v", name, got, ok, want)
		}
	}
	// A call spells names its own way; the CLI's requests take the server's as it lists it.
	srv, _, ok := c.Find("claude_ai_Google_Drive", "search_files")
	if !ok || srv.Name != "claude.ai Google Drive" || CallName(srv.Name, "search files") != "mcp__claude_ai_Google_Drive__search_files" {
		t.Errorf("a name with other characters: %+v %v", srv, ok)
	}
	if _, _, ok := c.Find("pizza", "nope"); ok {
		t.Error("found a tool the server does not list")
	}
	if _, _, ok := c.Find("slow", "x"); ok {
		t.Error("found a server that is not connected")
	}
	pizza := c["pizza"]
	if !pizza.Serves("ui://pizza-shop/order.html") || pizza.Serves("ui://pizza-shop/other.html") || pizza.Serves("") {
		t.Error("a server serves the views its tools name, and no other")
	}
	if FromStatus(json.RawMessage(`nonsense`)) != nil {
		t.Error("an unreadable answer lists something")
	}
}

func TestSplitName(t *testing.T) {
	if s, tool, ok := SplitName("mcp__pizza__place__order"); !ok || s != "pizza" || tool != "place__order" {
		t.Errorf("%q %q %v", s, tool, ok)
	}
	for _, name := range []string{"Bash", "mcp__pizza", "mcp____x", "mcp__pizza__", "other__a__b"} {
		if _, _, ok := SplitName(name); ok {
			t.Errorf("%s is no MCP tool's name", name)
		}
	}
}

func TestFromRead(t *testing.T) {
	const uri = "ui://pizza-shop/menu.html"
	read := func(content string) (*Resource, error) {
		return FromRead(json.RawMessage(`{"contents":[`+content+`]}`), uri)
	}
	r, err := read(`{"uri":"ui://pizza-shop/other.html","mimeType":"text/html","text":"<p>other</p>"},
		{"uri":"` + uri + `","mimeType":"text/html;profile=mcp-app","text":"<p>menu</p>","_meta":{"ui":{"csp":{"resourceDomains":["https://cdn.example"]},"permissions":{"camera":{}},"prefersBorder":true}}}`)
	if err != nil || r.HTML != "<p>menu</p>" || r.URI != uri || string(r.CSP) != `{"resourceDomains":["https://cdn.example"]}` ||
		string(r.Permissions) != `{"camera":{}}` || r.PrefersBorder == nil || !*r.PrefersBorder {
		t.Fatalf("%+v %v", r, err)
	}
	blob := base64.StdEncoding.EncodeToString([]byte("<p>blob</p>"))
	if r, err := read(`{"uri":"` + uri + `","blob":"` + blob + `","_meta":{"ui":{"csp":"anything"}}}`); err != nil || r.HTML != "<p>blob</p>" || r.CSP != nil {
		t.Fatalf("blob: %+v %v", r, err)
	}
	for _, content := range []string{
		``,
		`{"uri":"ui://pizza-shop/other.html","mimeType":"text/html","text":"<p>"}`, // another address
		`{"uri":"` + uri + `","mimeType":"application/json","text":"{}"}`,          // not HTML
		`{"uri":"` + uri + `","mimeType":"text/html","text":"  "}`,                 // empty
		`{"uri":"` + uri + `","mimeType":"text/html","blob":"not base64!"}`,        // unreadable
		`{"uri":"` + uri + `","mimeType":"text/html","text":"` + strings.Repeat("x", MaxHTML+1) + `"}`,
	} {
		if r, err := read(content); err == nil {
			t.Errorf("%.80s: read %d bytes", content, len(r.HTML))
		}
	}
	if _, err := FromRead(json.RawMessage(`nonsense`), uri); err == nil {
		t.Error("an unreadable answer was read")
	}
}
