package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// The group tools reach the groups API with the caller's own token, and put its refusals in
// plain words.
func TestGroupsThroughMCP(t *testing.T) {
	ctx := context.Background()
	const canary = "CANARY-grp-90ab3e"
	group := `{"id":"grp_1","name":"` + canary + `","revision":"rev_1","createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}`
	var mu sync.Mutex
	var seen []string
	off, stale, steer := false, false, true
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer caller-token" {
			t.Error("did not forward the caller's Outpost token")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/mcp-access":
			json.NewEncoder(w).Encode(mcptools.Access{Enabled: true, Steer: true})
			return
		case "/api/v1/hosts":
			w.Write([]byte(`{"hosts":[{"hostId":"m1","name":"box"}]}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.EscapedPath()+" "+string(body))
		mu.Unlock()
		switch {
		case off:
			http.NotFound(w, r)
		case r.Method != http.MethodGet && !steer:
			http.Error(w, "Outpost MCP may only read for this account", http.StatusForbidden)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/groups":
			w.Write([]byte(`{"groups":[` + group + `],"members":[{"groupId":"grp_1","hostId":"m1","sessionId":"ses_1"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/groups":
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"grp_2","name":"New","revision":"rev_x","createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/groups/grp_1":
			if stale {
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(group))
				return
			}
			w.Write([]byte(strings.Replace(group, canary, "Renamed", 1)))
		case r.URL.Path == "/api/v1/groups/members/m1/ses_1" && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected call: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer cp.Close()
	s, err := New(ctx, Config{Outpost: cp.URL, Verify: func(context.Context, string) (Identity, error) {
		return Identity{Subject: "alice", Client: "client", Expiry: time.Now().Add(time.Hour)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(s.Handler())
	defer hs.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: hs.URL + Path,
		HTTPClient: &http.Client{Transport: githubBearer{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name string, args any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			text, _ := json.Marshal(res.Content)
			return string(text), false
		}
		raw, _ := json.Marshal(res.StructuredContent)
		return string(raw), true
	}

	if out, ok := call("groups_list", map[string]any{}); !ok || !strings.Contains(out, `"sessions":[{"machine":"box","machineId":"m1","sessionId":"ses_1"}]`) {
		t.Fatalf("list: %s", out)
	}
	if out, ok := call("group_create", mcptools.GroupCreateInput{Name: "New"}); !ok || out != `{"id":"grp_2","name":"New"}` {
		t.Fatalf("create: %s", out)
	}
	if out, ok := call("group_rename", mcptools.GroupRenameInput{ID: "grp_1", Name: "Renamed"}); !ok || out != `{"id":"grp_1","name":"Renamed"}` {
		t.Fatalf("rename: %s", out)
	}
	if out, ok := call("session_group", mcptools.SessionGroupInput{Machine: "m1", Session: "ses_1"}); !ok {
		t.Fatalf("take out: %s", out)
	}
	mu.Lock()
	for i, want := range []string{
		`GET /api/v1/groups `,
		`POST /api/v1/groups {"requestKey":"`,
		`GET /api/v1/groups `,
		`PATCH /api/v1/groups/grp_1 {"name":"Renamed","revision":"rev_1"}`,
		`DELETE /api/v1/groups/members/m1/ses_1 `,
	} {
		if i >= len(seen) || !strings.HasPrefix(seen[i], want) {
			t.Fatalf("calls: %q", seen)
		}
	}
	mu.Unlock()

	// A stale rename, a server that no longer lets MCP steer, and a server that keeps no groups.
	stale = true
	if out, ok := call("group_rename", mcptools.GroupRenameInput{ID: "grp_1", Name: "Again"}); ok || !strings.Contains(out, "changed") || strings.Contains(out, canary) {
		t.Fatalf("stale: %s", out)
	}
	steer = false
	if out, ok := call("group_create", mcptools.GroupCreateInput{Name: "x"}); ok || !strings.Contains(out, "Allow steering") {
		t.Fatalf("read-only: %s", out)
	}
	off = true
	for name, args := range map[string]any{"groups_list": map[string]any{}, "group_create": mcptools.GroupCreateInput{Name: "x"}} {
		if out, ok := call(name, args); ok || !strings.Contains(out, "This server does not keep groups.") {
			t.Fatalf("%s, off: %s", name, out)
		}
	}
}
