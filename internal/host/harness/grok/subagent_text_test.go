//go:build unix

package grok

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// What a sub-agent writes can arrive in one frame too long for an item. All of it is kept, in
// items that each fit, under the sub-agent's item.
func TestSubagentLongTextIsKeptWhole(t *testing.T) {
	a := fixture(t)
	rt := connect(t, a, session.Session{Mode: session.ModeFullAccess})
	said := strings.Repeat("déjà vu, encore. ", 2*acp.TextLimit/18+100)
	update, _ := json.Marshal(object{"sessionUpdate": "agent_message_chunk", "content": object{"type": "text", "text": said}})
	f := newFlavour(a)
	child := &agent{key: "card", text: acp.Text{Parent: "card"}}
	f.children["child"] = child
	rt.(*acp.Runtime).Do(func(s *acp.State) {
		f.ForeignUpdate(s, "child", update)
		child.text.Finish(s)
		f.notice(s, "end", "info")
	})
	var got strings.Builder
	parts := 0
	for _, e := range through(t, rt, func(e session.AdapterEvent) bool { return e.Item != nil && e.Item.Type == "notice" }) {
		if e.Item == nil || e.Item.Type != "assistant_message" || e.Item.Status != session.ItemCompleted {
			continue
		}
		var body struct{ Text string }
		if err := json.Unmarshal(e.Item.Body, &body); err != nil {
			t.Fatal(err)
		}
		if e.Item.ParentKey != "card" || len(body.Text) > acp.TextLimit || !utf8.ValidString(body.Text) {
			t.Fatalf("part under %q of %d bytes", e.Item.ParentKey, len(body.Text))
		}
		got.WriteString(body.Text)
		parts++
	}
	if got.String() != said || parts != 3 {
		t.Fatalf("kept %d of %d bytes in %d items", got.Len(), len(said), parts)
	}
}
