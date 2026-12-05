//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestDefinitionUsesFreshServerPromptForEverySave(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.String() != "/api/v1/agents/stable-prompt" || r.ContentLength > 0 {
			t.Errorf("unexpected template request: %s %s, length %d", r.Method, r.URL, r.ContentLength)
		}
		switch calls.Add(1) {
		case 1:
			json.NewEncoder(w).Encode(map[string]string{"prompt": "First base."})
		case 2:
			json.NewEncoder(w).Encode(map[string]string{"prompt": "Revised base."})
		default:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	router := rpc.NewRouter()
	registerDefinitions(router, root, server.URL+"/api/v1/agents/stable-prompt", root, nil)
	save, _, _ := router.Lookup(wire.MethodAgentsSaveDefinition)
	read, _, _ := router.Lookup(wire.MethodAgentsReadDefinition)
	request := func(id, text string) *rpc.Call {
		data, err := json.Marshal(wire.AgentProfile{ID: &id, Prompt: text})
		if err != nil {
			t.Fatal(err)
		}
		return &rpc.Call{Ctx: context.Background(), Params: data, Caller: rpc.Caller{Scopes: []string{scopeAdmin}}}
	}
	saveText := func(text string) {
		t.Helper()
		if _, err := save(request("navi", text)); err != nil {
			t.Fatal(err)
		}
	}
	document := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, "agents", "navi", "AGENT.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	saveText("Original job.")
	if got := document(); got != "First base."+promptDivider+"Original job." {
		t.Fatalf("unexpected first document: %q", got)
	}
	// The user's own headings, leading/trailing whitespace and a long prompt round-trip.
	private := "  Revised job.\n" + promptDivider + strings.Repeat("Follow up.\n", 12000)
	saveText(private)
	want := "Revised base." + promptDivider + private
	if document() != want {
		t.Fatal("edit did not fully replace the old definition")
	}
	result, err := read(request("navi", ""))
	if err != nil || result.(wire.AgentProfile).Prompt != private {
		t.Fatal("read did not return the exact editable prompt", err)
	}
	// Without admin (the Outpost MCP key), a standalone definition is not there to read.
	steer := request("navi", "")
	steer.Caller = rpc.Caller{Scopes: []string{"view", "steer"}, Delegated: true}
	if _, err := read(steer); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("a caller without admin read a standalone definition: %v", err)
	}
	if _, err := save(request("navi", "Unavailable update.")); err == nil || document() != want {
		t.Fatal("a failed refresh must preserve the previous definition")
	}
	if _, err := save(request("../elsewhere", "Invalid id.")); err == nil || calls.Load() != 3 {
		t.Fatal("invalid id reached the filesystem or network")
	}
}
