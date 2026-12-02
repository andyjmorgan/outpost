package mcpserver

import (
	"encoding/json"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A session as a machine sends it reads into session_read's answer field by field: the fields
// the hand-written decoding read before the generated types, and nothing else.
func TestReadOfTakesWhatTheMachineSent(t *testing.T) {
	host := `{
		"session": {"preparation": {"phase": "fetch", "operation": "x", "done": 1, "key": "k", "attempt": "a", "branch": "feature", "from": "main",
			"startedAt": "2026-12-02T10:00:00Z", "reportedAt": "2026-12-02T10:00:01Z", "error": "slow"},
			"id": "ses_1", "agent": {"job": "j", "iconUrl": "", "revision": "r"}, "harness": "claude", "nativeId": "n", "title": "T", "titleBy": "user",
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
		`"archivedAt":"2026-12-02T11:00:00-05:00","backgroundTasks":2},` +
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
