package mcptools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A session as a machine sends it reads into session_read's answer field by field: the fields
// the hand-written decoding read before the generated types, and nothing else.
func TestReadOfTakesWhatTheMachineSent(t *testing.T) {
	host := `{
		"session": {"preparation": {"phase": "fetch", "operation": "x", "done": 1, "key": "k", "attempt": "a", "branch": "feature", "from": "main",
			"startedAt": "2026-12-02T10:00:00Z", "reportedAt": "2026-12-02T10:00:01Z", "error": "slow"},
			"id": "ses_1", "agent": {"job": "j", "iconUrl": "", "revision": "r"}, "harness": "claude", "nativeId": "n", "title": "T", "titleBy": "user",
			"repositories": [{"root":"/w","github":"acme/widget"},{"root":"/elsewhere"}],
			"pullRequests":[{"repo":"acme/widget","number":8,"state":"merged","title":"README"}],
			"cwd": "/w", "git": {"repo": "/w", "branch": "main", "worktree": null}, "model": "m", "effort": null, "mode": "ask", "plan": false,
			"status": "waiting", "activeTurnId": "trn", "pendingRequest": {"id": "req", "kind": "plan", "createdAt": "2026-12-02T10:00:02Z"},
			"backgroundTasks": [{"id": "t1", "kind": "agent", "title": "x"}, {"id": "t2", "kind": "command", "title": "y", "tools": 2}],
			"lastError": {"class": "provider", "message": "overloaded"}, "contextUsage": {"used": 1, "window": 2}, "external": false,
			"createdAt": "2026-12-02T09:00:00Z", "updatedAt": "2026-12-02T10:00:03.5+01:00", "archivedAt": "2026-12-02T11:00:00-05:00"},
		"waitingOn": {"id": "req", "kind": "plan", "title": "Approve", "plan": "do it", "paths": ["a"], "answerBy": "live",
			"options": [{"decision": "accept", "label": "Yes", "warning": "w"}], "questions": [{"id": "q", "text": "?", "options": null, "multi": false, "freeText": true, "default": []}],
			"createdAt": "2026-12-02T10:00:02Z"},
		"entries": [{"kind": "user", "at": "2026-12-02T10:00:00Z", "text": "hi"},
			{"kind": "step", "at": "2026-12-02T10:00:01.25Z", "text": "Ran ls", "status": "completed", "detail": "a.txt", "clipped": true}],
		"hasMore": true}`
	var res wire.SessionRecent
	if err := json.Unmarshal([]byte(host), &res); err != nil {
		t.Fatal(err)
	}
	got, err := readOf(relayHost{ID: "h1", Name: "box"}, res, "full")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	want := `{"session":{"setupPhase":"fetch","machine":"box","machineId":"h1","id":"ses_1","harness":"claude","title":"T","cwd":"/w","branch":"feature",` +
		`"model":"m","status":"waiting","needsYou":"plan","lastError":"overloaded","updatedAt":"2026-12-02T10:00:03.5+01:00",` +
		`"archivedAt":"2026-12-02T11:00:00-05:00","backgroundTasks":2,"pullRequests":[{"repo":"acme/widget","number":8,"state":"merged","title":"README"}],"githubRepositories":["acme/widget"]},` +
		`"waitingOn":{"id":"req","kind":"plan","title":"Approve","paths":["a"],"plan":"do it","answerBy":"live",` +
		`"options":[{"decision":"accept","label":"Yes","warning":"w"}],"questions":[{"id":"q","text":"?","options":null,"multi":false,"freeText":true,"default":[]}],` +
		`"createdAt":"2026-12-02T10:00:02Z"},` +
		`"entries":[{"kind":"user","at":"2026-12-02T10:00:00Z","text":"hi"},{"kind":"step","at":"2026-12-02T10:00:01.25Z","text":"Ran ls","status":"completed","detail":"a.txt","clipped":true}],` +
		`"hasMore":true,"detailLevel":"full"}`
	if string(raw) != want {
		t.Fatalf("got\n%s\nwant\n%s", raw, want)
	}

	bad := res
	bad.Session.UpdatedAt = "yesterday"
	if _, err := readOf(relayHost{}, bad, "full"); err == nil {
		t.Fatal("a session with a time that is not one was read")
	}
}

// A session waiting on a question, or on a command approval with options, comes back through the
// MCP SDK, which checks every answer against the tool's output schema: what is asked arrives whole.
func TestSessionReadPassesWhatIsAskedThroughItsSchema(t *testing.T) {
	session := `{"id": "ses_1", "harness": "claude", "cwd": "/w", "status": "waiting", "external": false,
		"createdAt": "2026-12-02T09:00:00Z", "updatedAt": "2026-12-02T10:00:00Z"}`
	cases := []struct{ name, waiting, want string }{
		{"question",
			`{"id": "req_q", "kind": "question", "title": "Which one?", "answerBy": "live", "createdAt": "2026-12-02T10:00:00Z", "questions": [
				{"id": "q1", "text": "Pick colours", "header": "Colours", "options": [{"label": "Red", "description": "warm"}, {"label": "Blue"}],
					"multi": true, "freeText": false, "default": []},
				{"id": "q2", "text": "How many?", "options": null, "multi": false, "freeText": true, "optional": true, "default": ["3"], "input": "integer"}]}`,
			`{"id":"req_q","kind":"question","title":"Which one?","answerBy":"live","questions":[` +
				`{"id":"q1","text":"Pick colours","header":"Colours","options":[{"label":"Red","description":"warm"},{"label":"Blue"}],"multi":true,"freeText":false,"default":[]},` +
				`{"id":"q2","text":"How many?","options":null,"multi":false,"freeText":true,"optional":true,"default":["3"],"input":"integer"}],` +
				`"createdAt":"2026-12-02T10:00:00Z"}`},
		{"command approval",
			`{"id": "req_c", "kind": "command", "title": "Run a command", "tool": "Bash", "command": "rm -rf build", "answerBy": "live",
				"createdAt": "2026-12-02T10:00:00Z", "options": [{"decision": "accept", "label": "Allow"},
				{"decision": "accept_session", "label": "Allow for the session", "warning": "every command"}, {"decision": "decline", "label": "Deny"}]}`,
			`{"id":"req_c","kind":"command","title":"Run a command","tool":"Bash","command":"rm -rf build","answerBy":"live",` +
				`"options":[{"decision":"accept","label":"Allow"},{"decision":"accept_session","label":"Allow for the session","warning":"every command"},{"decision":"decline","label":"Deny"}],` +
				`"createdAt":"2026-12-02T10:00:00Z"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var res wire.SessionRecent
			if err := json.Unmarshal([]byte(`{"session": `+session+`, "waitingOn": `+c.waiting+`, "entries": [], "hasMore": false}`), &res); err != nil {
				t.Fatal(err)
			}
			srv := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
			mcp.AddTool(srv, &mcp.Tool{Name: "session_read"}, func(context.Context, *mcp.CallToolRequest, SessionReadInput) (*mcp.CallToolResult, SessionRead, error) {
				out, err := readOf(relayHost{ID: "h1", Name: "box"}, res, "full")
				return nil, out, err
			})
			st, ct := mcp.NewInMemoryTransports()
			ctx := context.Background()
			ss, err := srv.Connect(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "client"}, nil).Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			got, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "session_read", Arguments: map[string]any{"machine": "h1", "session": "ses_1"}})
			if err != nil {
				t.Fatal(err)
			}
			if got.IsError {
				t.Fatalf("session_read failed: %v", got.Content)
			}
			var read SessionRead
			raw, _ := json.Marshal(got.StructuredContent)
			if err := json.Unmarshal(raw, &read); err != nil {
				t.Fatal(err)
			}
			waiting, _ := json.Marshal(read.WaitingOn)
			if string(waiting) != c.want {
				t.Fatalf("got\n%s\nwant\n%s", waiting, c.want)
			}
		})
	}
}
