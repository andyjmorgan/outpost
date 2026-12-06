//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"net/url"
	"strings"
	"testing"
)

// Signing a tool server in returns the link and enables its callback without adding chat items.
func TestSigningAToolServerInReturnsItsLinkOnly(t *testing.T) {
	r := newRig(t, false)
	id := r.start("first")
	rt := r.untilCalls(1)
	var announced *url.URL
	r.svc.AnnounceSignIn = func(u *url.URL) {
		announced = u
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
	if announced == nil || announced.String() != in.URL {
		t.Fatalf("announced = %v", announced)
	}
	items, err := r.store.Items(r.ctx, id, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Type == "link" {
			t.Fatal("sign-in added a link to the conversation")
		}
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
