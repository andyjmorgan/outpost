package mcptools

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestServerAndEveryToolCarryIcons(t *testing.T) {
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := (&Tools{}).Server(Both, nil).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	check := func(what string, icons []mcp.Icon) {
		t.Helper()
		themes := map[mcp.IconTheme]bool{}
		for _, ic := range icons {
			b64, ok := strings.CutPrefix(ic.Source, "data:image/svg+xml;base64,")
			svg, err := base64.StdEncoding.DecodeString(b64)
			if !ok || err != nil || !strings.HasPrefix(strings.TrimSpace(string(svg)), "<svg") || ic.MIMEType != "image/svg+xml" {
				t.Errorf("%s: icon is not an inline SVG: %.60q", what, ic.Source)
			}
			themes[ic.Theme] = true
		}
		if !themes[mcp.IconThemeLight] || !themes[mcp.IconThemeDark] {
			t.Errorf("%s: want a light and a dark icon, got %d icons", what, len(icons))
		}
	}
	check("server", cs.InitializeResult().ServerInfo.Icons)
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != len(toolGlyphs) {
		t.Errorf("%d tools but %d glyphs", len(tools.Tools), len(toolGlyphs))
	}
	for _, tool := range tools.Tools {
		check(tool.Name, tool.Icons)
		if tool.Title == "" || tool.Annotations == nil || tool.Annotations.Title != tool.Title {
			t.Errorf("%s: want the same friendly title on the tool and its annotations, got %q", tool.Name, tool.Title)
		}
	}
}
