package mcpapp

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

const page = "<!doctype html><html><body><h1>Hello from an MCP App</h1></body></html>"

func blocks(t *testing.T, s string) []json.RawMessage {
	t.Helper()
	var b []json.RawMessage
	if err := json.Unmarshal([]byte(s), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// As codex-cli 0.177.4 passes an MCP App's result on.
func TestFromBlocks(t *testing.T) {
	app, ok := FromBlocks(blocks(t, `[{"type":"text","text":"Chart shown."},{"type":"resource","resource":{"uri":"ui://probe/chart","mimeType":"text/html;profile=mcp-app","text":"`+strings.ReplaceAll(page, `"`, `\"`)+`","_meta":{"ui":{"prefersBorder":true}}}}]`))
	if !ok || app.URI != "ui://probe/chart" || app.HTML != page || app.PrefersBorder == nil || !*app.PrefersBorder {
		t.Fatalf("text resource: %+v %v", app, ok)
	}
	blob := base64.StdEncoding.EncodeToString([]byte(page))
	if app, ok := FromBlocks(blocks(t, `[{"type":"resource","resource":{"uri":"ui://x/y","mimeType":"text/html","blob":"`+blob+`"}}]`)); !ok || app.HTML != page || app.PrefersBorder != nil {
		t.Fatalf("blob resource: %+v %v", app, ok)
	}
	for _, s := range []string{
		`[{"type":"resource","resource":{"uri":"file:///etc/x.html","mimeType":"text/html","text":"<p>"}}]`, // not a view
		`[{"type":"resource","resource":{"uri":"ui://x/y","mimeType":"application/json","text":"{}"}}]`,     // not HTML
		`[{"type":"resource","resource":{"uri":"ui://x/y","mimeType":"text/html","text":"  "}}]`,            // empty
		`[{"type":"resource","resource":{"uri":"ui://x/y","mimeType":"text/html","blob":"not base64!"}}]`,   // unreadable
		`[{"type":"resource_link","uri":"ui://x/y","mimeType":"text/html"}]`,                                // named, not carried
		`[{"type":"text","text":"[Resource from x at ui://x/y] <p>hi</p>"}]`,                                // Claude Code's form
		`[{"type":"resource","resource":{"uri":"ui://","mimeType":"text/html","text":"<p>"}}]`,              // no address
	} {
		if app, ok := FromBlocks(blocks(t, s)); ok {
			t.Errorf("%s: found %+v", s, app)
		}
	}
}

// As Claude Code 2.1.347 passes an MCP App's result on: the resource flattened to text.
func TestFromClaudeText(t *testing.T) {
	content := json.RawMessage(`[{"type":"text","text":"[Resource from probe at ui://probe/chart] ` + strings.ReplaceAll(page, `"`, `\"`) + `"},{"type":"text","text":"{\"points\":[1,2,3]}"}]`)
	app, ok := FromClaudeText(content, "probe")
	if !ok || app.URI != "ui://probe/chart" || app.HTML != page {
		t.Fatalf("flattened: %+v %v", app, ok)
	}
	if _, ok := FromClaudeText(content, "other"); ok {
		t.Fatal("a view named as another server's was taken")
	}
	if _, ok := FromClaudeText(content, ""); ok {
		t.Fatal("a view on a call with no server was taken")
	}
	for _, s := range []string{
		`"[Resource from probe at ui://probe/chart] <p>"`,                              // a string, not blocks
		`[{"type":"text","text":"[Resource from probe at file:///x] <p>"}]`,            // not a view
		`[{"type":"text","text":"see [Resource from probe at ui://probe/chart] <p>"}]`, // not at the start
		`[{"type":"text","text":"[Resource from probe at ui://probe/chart]  "}]`,       // empty
	} {
		if app, ok := FromClaudeText(json.RawMessage(s), "probe"); ok {
			t.Errorf("%s: found %+v", s, app)
		}
	}
}

func TestAttachKeepsTheBodyStorable(t *testing.T) {
	body := map[string]any{"name": "mcp__probe__show_chart", "output": "ok"}
	Attach(body, App{URI: "ui://probe/chart", HTML: page}, json.RawMessage(`{"points":[1,2,3]}`))
	app, ok := body["app"].(App)
	if !ok || string(app.Structured) != `{"points":[1,2,3]}` {
		t.Fatalf("attached: %+v", body["app"])
	}
	body = map[string]any{"output": "ok"}
	Attach(body, App{URI: "ui://x/y", HTML: page}, json.RawMessage(`null`))
	if app := body["app"].(App); app.Structured != nil {
		t.Fatalf("null structuredContent kept: %s", app.Structured)
	}
	// Too much data with it: the view goes without the data.
	body = map[string]any{"output": "ok"}
	Attach(body, App{URI: "ui://x/y", HTML: page}, json.RawMessage(`"`+strings.Repeat("d", maxBody)+`"`))
	if app, ok := body["app"].(App); !ok || app.Structured != nil {
		t.Fatalf("large data: %+v", body["app"])
	}
	// A view too large to store is left out, never cut short.
	body = map[string]any{"output": "ok"}
	Attach(body, App{URI: "ui://x/y", HTML: strings.Repeat("<b>", maxBody/3)}, nil)
	if _, ok := body["app"]; ok {
		t.Fatal("an oversized view was attached")
	}
	if b, _ := json.Marshal(body); len(b) > maxBody {
		t.Fatalf("body is %d bytes", len(b))
	}
}
