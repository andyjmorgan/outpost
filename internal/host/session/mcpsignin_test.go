//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"encoding/json"
	"strings"
	"testing"
)

// Signing a tool server in asks the running harness, and leaves the sign-in link in the
// conversation for any device to open.
func TestSigningAToolServerInLeavesItsLinkInTheConversation(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	var opened map[string]any
	r.svc.OpenLink = func(sessionID string, link map[string]any) error {
		opened = link
		return r.svc.AddItem(r.ctx, sessionID, "link", link)
	}
	in, err := r.svc.SignInMCP(r.ctx, id, "github")
	if err != nil {
		t.Fatal(err)
	}
	if !in.Callback || !strings.HasPrefix(in.URL, "https://auth.example/") {
		t.Fatalf("sign-in = %+v", in)
	}
	if r.fake.last() != rt {
		t.Fatal("signing in replaced the session's process")
	}
	if opened["server"] != "github" || opened["url"] != in.URL {
		t.Fatalf("link = %v", opened)
	}
	items, err := r.store.Items(r.ctx, id, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range items {
		if it.Type == "link" {
			var b map[string]any
			_ = json.Unmarshal(it.Body, &b)
			found = b["server"] == "github"
		}
	}
	if !found {
		t.Fatal("no sign-in link in the conversation")
	}
	if _, err := r.svc.SignInMCP(r.ctx, id, " "); err == nil {
		t.Fatal("a sign-in for no server was started")
	}
	if err := r.svc.ReconnectMCP(r.ctx, id, "github"); err != nil {
		t.Fatal(err)
	}
	if calls := strings.Join(rt.Calls(), ","); !strings.Contains(calls, "mcp-auth:github") || !strings.Contains(calls, "mcp-reconnect:github") {
		t.Fatalf("calls: %s", calls)
	}
}
