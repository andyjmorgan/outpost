//go:build unix

package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

const (
	thrCLI    = "01a00000-0000-7000-8000-000000000001"
	thrOwn    = "01a00000-0000-7000-8000-000000000002"
	thrChild  = "01a00000-0000-7000-8000-000000000003"
	thrPrompt = "01a00000-0000-7000-8000-000000000004"
	thrOld    = "01a00000-0000-7000-8000-000000000005"
)

type importRig struct {
	a    *Adapter
	home string
	log  string
}

func newImportRig(t *testing.T) *importRig {
	t.Helper()
	dir := t.TempDir()
	fake, _ := filepath.Abs("testdata/fakeimport")
	home := filepath.Join(dir, "codex-home")
	if err := os.MkdirAll(filepath.Join(home, "thread-writer-locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	var turns []map[string]any
	for i := range 12 {
		start := int64(1700000000 + i*60)
		turns = append(turns, map[string]any{"id": fmt.Sprintf("turn-%d", i), "startedAt": start, "completedAt": start + 30, "items": []map[string]any{
			{"type": "userMessage", "id": "u", "content": []map[string]any{{"type": "text", "text": fmt.Sprintf("ask %d", i)}, {"type": "localImage", "path": "/x.png"}}},
			{"type": "reasoning", "id": "r", "summary": []string{"thinking"}},
			{"type": "commandExecution", "id": "c", "command": "ls"},
			{"type": "agentMessage", "id": "a", "text": fmt.Sprintf("reply %d", i)},
		}})
	}
	threads := map[string]any{
		"threads": []map[string]any{
			{"id": thrCLI, "name": "Fix the build", "preview": "the build is red", "cwd": "/work/app", "model": "gpt-5", "updatedAt": 1700000500,
				"originator": "codex_cli_rs", "gitInfo": map[string]any{"branch": "main"}},
			{"id": thrOwn, "name": "Outpost's own", "preview": "x", "cwd": "/work", "updatedAt": 1700000400, "originator": "outpost"},
			{"id": thrChild, "name": "A sub-agent", "preview": "x", "cwd": "/work", "updatedAt": 1700000300, "originator": "codex_cli_rs", "parentThreadId": thrCLI},
			{"id": thrPrompt, "name": nil, "preview": "  Add a login page\nwith a form", "cwd": "/work/web", "updatedAt": 1700000200, "originator": "codex_vscode"},
			{"id": "not-a-uuid", "name": "Odd", "preview": "x", "cwd": "/work", "updatedAt": 1700000150},
			{"id": thrOld, "name": "Archived", "preview": "x", "cwd": "/work", "updatedAt": 1700000100, "archived": true},
		},
		"turns": map[string]any{thrCLI: turns},
	}
	raw, _ := json.Marshal(threads)
	file := filepath.Join(dir, "threads.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "cli.log")
	env := []string{"HOME=" + dir, "PATH=" + fake + ":/usr/bin:/bin", "CODEX_HOME=" + home, "FAKE_CODEX_LOG=" + log, "FAKE_CODEX_THREADS=" + file}
	return &importRig{a: &Adapter{Env: func() []string { return env }, Logf: t.Logf}, home: home, log: log}
}

func (r *importRig) sent(t *testing.T, method string) []map[string]any {
	t.Helper()
	data, _ := os.ReadFile(r.log)
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &m) == nil && m.Method == method {
			out = append(out, m.Params)
		}
	}
	return out
}

func importCtx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestImportableListsOnlyTheUsersOwnTopLevelThreads(t *testing.T) {
	r := newImportRig(t)
	list, err := r.a.Importable(importCtx(t), session.ImportQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("listed: %+v", list)
	}
	want := session.Importable{NativeID: thrCLI, Title: "Fix the build", Cwd: "/work/app", Branch: "main", Model: "gpt-5", UpdatedAt: time.Unix(1700000500, 0).UTC()}
	if list[0] != want {
		t.Fatalf("first: %+v", list[0])
	}
	if list[1].NativeID != thrPrompt || list[1].Title != "Add a login page" || list[1].Live {
		t.Fatalf("an untitled thread is named by its first prompt: %+v", list[1])
	}
	p := r.sent(t, "thread/list")[0]
	if mp, ok := p["modelProviders"].([]any); !ok || len(mp) != 0 || p["archived"] != false || p["sortKey"] != "updated_at" || p["sourceKinds"] != nil {
		t.Fatalf("thread/list params: %v", p)
	}
	if len(r.sent(t, "thread/start")) != 0 || len(r.sent(t, "thread/resume")) != 0 {
		t.Fatal("listing opened a thread")
	}

	list, err = r.a.Importable(importCtx(t), session.ImportQuery{Search: "login", Limit: 10})
	if err != nil || len(list) != 1 || list[0].NativeID != thrPrompt {
		t.Fatalf("search: %+v %v", list, err)
	}
	if got := r.sent(t, "thread/list"); got[len(got)-1]["searchTerm"] != "login" {
		t.Fatalf("search not passed on: %v", got[len(got)-1])
	}
	if list, _ = r.a.Importable(importCtx(t), session.ImportQuery{Limit: 1}); len(list) != 1 || list[0].NativeID != thrCLI {
		t.Fatalf("limit: %+v", list)
	}
}

func TestImportLookup(t *testing.T) {
	r := newImportRig(t)
	found, err := r.a.ImportLookup(importCtx(t), " "+thrPrompt+" ")
	if err != nil || found == nil || found.NativeID != thrPrompt || found.Title != "Add a login page" || found.Cwd != "/work/web" {
		t.Fatalf("lookup: %+v %v", found, err)
	}
	if got := r.sent(t, "thread/list"); len(got) != 1 || fmt.Sprint(got[0]["includedThreadIds"]) != "["+thrPrompt+"]" {
		t.Fatalf("thread/list: %v", got)
	}
	// Outpost's own is found by id (the service knows which it still has); a sub-agent is not.
	if found, err = r.a.ImportLookup(importCtx(t), thrOwn); err != nil || found == nil {
		t.Fatalf("own: %+v %v", found, err)
	}
	for _, id := range []string{thrChild, thrOld, "01a00000-0000-7000-8000-0000000000ff"} {
		if found, err = r.a.ImportLookup(importCtx(t), id); err != nil || found != nil {
			t.Fatalf("%s: %+v %v", id, found, err)
		}
	}
	calls := len(r.sent(t, "thread/list"))
	for _, id := range []string{"../../etc/passwd", "not-a-uuid", ""} {
		if found, err = r.a.ImportLookup(importCtx(t), id); err != nil || found != nil {
			t.Fatalf("%q: %+v %v", id, found, err)
		}
	}
	if len(r.sent(t, "thread/list")) != calls {
		t.Fatal("a malformed id was looked up")
	}
}

func TestImportHistory(t *testing.T) {
	r := newImportRig(t)
	imp := session.Importable{NativeID: thrCLI}
	msgs, err := r.a.ImportHistory(importCtx(t), imp, 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range msgs {
		got = append(got, m.Role+":"+m.Text)
	}
	if strings.Join(got, ",") != "assistant:reply 9,user:ask 10,assistant:reply 10,user:ask 11,assistant:reply 11" {
		t.Fatalf("last five, oldest first: %v", got)
	}
	if !msgs[1].At.Equal(time.Unix(1700000600, 0)) {
		t.Fatalf("at: %v", msgs[1].At)
	}
	turnCalls := r.sent(t, "thread/turns/list")
	if len(turnCalls) != 1 || turnCalls[0]["sortDirection"] != "desc" || turnCalls[0]["itemsView"] != "full" {
		t.Fatalf("a few messages need one page, newest first: %v", turnCalls)
	}

	all, err := r.a.ImportHistory(importCtx(t), imp, 100)
	if err != nil || len(all) != 24 || all[0].Text != "ask 0" || all[1].Text != "reply 0" || all[23].Text != "reply 11" {
		t.Fatalf("all: %d %+v %v", len(all), all, err)
	}
	if _, err := r.a.ImportHistory(importCtx(t), session.Importable{NativeID: "../x"}, 5); err == nil {
		t.Fatal("a malformed id was read")
	}
}
