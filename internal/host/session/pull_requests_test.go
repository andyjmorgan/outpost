//go:build unix

// Sessions here run in Unix folders such as /work, which are not absolute paths on Windows.

package session

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func pullCommand(command, output string) Item {
	return Item{Type: "command", Status: ItemCompleted, Body: body(map[string]any{"command": command, "output": output})}
}

func TestPullRequestDiscovery(t *testing.T) {
	const url = "https://github.com/acme/widget/pull/5"
	const view = `{"isDraft":false,"mergedAt":null,"number":5,"state":"OPEN","url":"` + url + `","title":"Readme"}`
	for _, tc := range []struct {
		command, output string
		state           wire.PullRequestState
	}{
		{"gh pr create --draft --title 'README update'", url + "\n", "draft"},
		{"/bin/bash -lc 'cd /work && gh pr create --title updated'", url, "open"},
		{"gh -R acme/widget pr view --json url,title,number,state,isDraft", view, "open"},
		{"gh pr view --json url", `{"url":"` + url + `"}`, "unknown"},
		{"echo 'gh pr create'", url, ""},
		{"gh pr create || echo fallback", url, ""},
		{"gh pr create; echo later", url, ""},
		{"gh pr create --dry-run", url, ""},
		{"gh pr create", "See " + url, ""},
		{"gh pr view --json body --jq .body", view, ""},
		{"gh pr view --json body '-q.body'", view, ""},
		{"gh pr view", view, ""},
		{"gh pr view --json body", `{"body":"` + url + `"}`, ""},
		{"gh pr view --json url,number", `{"url":"` + url + `","number":17}`, ""},
	} {
		var sess Session
		item := pullCommand(tc.command, tc.output)
		got := sess.recordPullCommand(&item)
		if got != (tc.state != "") || (got && sess.PullRequests[0].State != tc.state) {
			t.Errorf("%s: %+v", tc.command, sess.PullRequests)
		}
	}
	for _, item := range []Item{
		{Type: "command", Status: ItemFailed, Body: pullCommand("gh pr create", url).Body},
		{Type: "command", Status: ItemCompleted, Body: body(map[string]any{"command": "gh pr create", "output": url, "exitCode": 1})},
		{Type: "command", Status: ItemCompleted, Body: body(map[string]any{"command": "gh pr create", "output": url, "outputTruncated": true})},
	} {
		var sess Session
		if sess.recordPullCommand(&item) {
			t.Fatalf("accepted unsuccessful or incomplete result: %s", item.Body)
		}
	}
}

func TestRecoverPullRequestsInTranscriptOrder(t *testing.T) {
	r := newRig(t, false)
	r.svc.Repository = func(_ context.Context, dir string) *wire.SessionRepository {
		return &wire.SessionRepository{Root: ptr(dir), Github: ptr("org/" + strings.TrimPrefix(dir, "/"))}
	}
	now := time.Now().UTC()
	sess := &Session{ID: "legacy", Harness: "claude", Status: StatusIdle, Cwd: "/first", CreatedAt: now, UpdatedAt: now}
	w := Write{Changes: []any{sess}}
	for i, item := range []Item{
		pullCommand("gh pr create --draft", "https://github.com/Org/second/pull/5"),
		{Type: "file_change", Status: ItemCompleted, Body: body(map[string]any{"changes": []any{map[string]string{"path": "/third/README.md"}}})},
		pullCommand("gh pr create", "https://github.com/org/third/pull/1"),
		pullCommand("gh pr view --json url,state", `{"url":"https://github.com/org/second/pull/5","state":"MERGED"}`),
	} {
		item.ID, item.SessionID, item.TurnID, item.Ordinal = newID("itm"), sess.ID, "turn", i+1
		if i == 2 {
			item.ParentItemID = ptr("native-child")
		}
		w.Changes = append(w.Changes, &item)
	}
	if _, err := r.store.Commit(r.ctx, w); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	got, err := r.store.Session(r.ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []wire.SessionPullRequest{
		{Repo: "Org/second", Number: 5, State: "merged"},
		{Repo: "org/third", Number: 1, State: "open"},
	}
	if !slices.Equal(got.PullRequests, want) || !slices.Equal(wire.GitHubRepositories(got.Repositories), []string{"org/first", "Org/second", "org/third"}) || !got.UpdatedAt.Equal(now) {
		t.Fatalf("recovered %+v", got)
	}
	head, _ := r.store.Head(r.ctx)
	if err := r.svc.Recover(r.ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := r.store.Head(r.ctx)
	if head != after {
		t.Fatalf("restart republished the tags: %d → %d", head, after)
	}
}

type pullTransport func(*http.Request) (*http.Response, error)

func (f pullTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestGitHubRefreshAcrossSessions(t *testing.T) {
	r := newRig(t, false)
	draft := wire.SessionPullRequest{Repo: "Org/Test", Number: 1, State: "draft"}
	denied := wire.SessionPullRequest{Repo: "Org/Private", Number: 2, State: "open"}
	save := func(id string, prs ...wire.SessionPullRequest) {
		t.Helper()
		sess := &Session{ID: id, Status: StatusIdle, Harness: "codex"}
		for _, p := range prs {
			sess.notePullRequest(p)
		}
		if _, err := r.store.Commit(r.ctx, Write{Changes: []any{sess}}); err != nil {
			t.Fatal(err)
		}
	}
	save("first", draft, denied)
	checks := map[pullKey]pullCheck{}
	calls := map[string]int{}
	client := &http.Client{Transport: pullTransport(func(req *http.Request) (*http.Response, error) {
		calls[req.URL.Path]++
		if req.URL.Host != "api.github.com" || req.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("unexpected GitHub request")
		}
		code, out := 200, `{"number":1,"title":"Updated","state":"closed","merged":true}`
		if strings.Contains(req.URL.Path, "private") {
			code, out = 403, "forbidden"
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(out))}, nil
	})}
	refresh := func() {
		t.Helper()
		pause := r.svc.refreshPulls(r.ctx, client, func(context.Context) (string, error) { return "test", nil }, checks)
		if !pause.IsZero() {
			t.Fatal("per-repo failure paused the account")
		}
	}
	refresh()
	save("second", draft)
	save("third", draft)
	refresh()
	refresh()
	if calls["/repos/org/test/pulls/1"] != 2 || calls["/repos/org/private/pulls/2"] != 1 {
		t.Fatalf("requests: %v", calls)
	}
	for _, id := range []string{"first", "second", "third"} {
		sess, _ := r.store.Session(r.ctx, id)
		if sess.PullRequests[0].State != "merged" || sess.PullRequests[0].Title != "Updated" {
			t.Fatal(sess.PullRequests)
		}
		if id == "first" && sess.PullRequests[1] != denied {
			t.Fatal("failure lost last state")
		}
	}
	// A response based on the old draft cannot overwrite a more recent state.
	if err := r.svc.applyPullRefresh(r.ctx, "first", draft, draft); err != nil {
		t.Fatal(err)
	}
	sess, _ := r.store.Session(r.ctx, "first")
	if sess.PullRequests[0].State != "merged" {
		t.Fatal(sess.PullRequests)
	}
	var raw []byte
	if err := r.store.db.QueryRowContext(r.ctx, "SELECT payload FROM events WHERE session_id='first' AND type=? ORDER BY seq DESC LIMIT 1", EventSessionTagsChanged).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var tags repositoryTags
	if err := json.Unmarshal(raw, &tags); err != nil || !slices.Equal(tags.PullRequests, sess.PullRequests) || !slices.Equal(tags.GitHubRepositories, []string{"Org/Test", "Org/Private"}) {
		t.Fatalf("tag snapshot: %s", raw)
	}
}
