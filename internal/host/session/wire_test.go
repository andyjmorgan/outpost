package session

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// sameJSON fails unless the wire type writes exactly what the record type did, which is what
// the host sent before it served the generated types.
func sameJSON(t *testing.T, what string, record, wireType any) {
	t.Helper()
	want, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(wireType)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s:\nrecord %s\nwire   %s", what, want, got)
	}
}

// Every field set, with times in and out of UTC and with and without fractions.
func fullSession() *Session {
	at := time.Date(2026, 12, 2, 10, 11, 12, 345678900, time.UTC)
	local := time.Date(2026, 12, 2, 11, 0, 0, 0, time.FixedZone("", 3600))
	return &Session{
		Preparation: &Preparation{Progress: gitops.Progress{Phase: "fetch", Operation: "Receiving objects", Done: 3, Total: 9, Commit: "abc"},
			Key: "k", Attempt: "a1", Branch: "b", From: "main", StartedAt: at, ReportedAt: local, Error: "boom", FetchFailed: true},
		ID: "ses_1", Agent: &AgentProfile{Job: "j", IconURL: "https://x/i.png", Revision: "r"}, Harness: "claude",
		NativeID: ptr("n"), Title: ptr("T"), TitleBy: "user", Cwd: "/w", Git: &Git{Repo: "r", Branch: ptr("main"), Worktree: ptr("/w/t")},
		Model: ptr("m"), Effort: ptr("high"), Mode: ModeAuto, Plan: true, Status: StatusWaiting, ActiveTurnID: ptr("trn_1"),
		PendingRequest: &PendingRef{ID: "req_1", Kind: "command", CreatedAt: local},
		BackgroundTasks: []BackgroundTask{
			{ID: "t1", Kind: "agent", Title: "Explore", ItemID: "itm_1", StartedAt: &at, AgentType: "general", Tools: 3, LastTool: "Read", Output: "x", Key: "hidden", OutputFile: "/tmp/hidden"},
			{ID: "t2", Kind: "command", Title: "sleep"},
		},
		LastError:    &Failure{Class: "usage_limit", Message: "m", ResetAt: &local},
		ContextUsage: &ContextUsage{Used: 1, Window: 2}, External: true, CreatedAt: at, UpdatedAt: local, ArchivedAt: &at,
		ForkedFrom: &ForkedFrom{SessionID: "ses_0", Title: "src", ItemID: "itm_0", TurnID: "trn_0", NativeID: "n0", NativeTurnID: "nt", Inexact: true},
		MCPURL:     "hidden", Instructions: "hidden",
	}
}

func TestSessionsWriteWhatTheyDid(t *testing.T) {
	full := fullSession()
	sameJSON(t, "every field", full, full.Wire())
	bare := &Session{ID: "ses_2", Harness: "codex", Cwd: "/w", Mode: ModeAsk, Status: StatusIdle}
	sameJSON(t, "no optional field", bare, bare.Wire())
	bare.BackgroundTasks = []BackgroundTask{}
	sameJSON(t, "no background tasks", bare, bare.Wire())
	bare.ForkedFrom = &ForkedFrom{SessionID: "s", TurnID: "t", NativeID: "n"}
	bare.Preparation = &Preparation{}
	bare.LastError = &Failure{}
	sameJSON(t, "empty parts", bare, bare.Wire())
}

func TestEntitiesWriteWhatTheyDid(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	turns := []*Turn{
		{ID: "trn_1", SessionID: "s", Ordinal: 1, Status: TurnCompleted, Trigger: "user", NativeID: ptr("n"), ContinuationOf: ptr("trn_0"),
			StartedAt: at, EndedAt: &at, Usage: &Usage{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, Reasoning: 5}, Failure: &Failure{Class: "provider", Message: "m"}},
		{ID: "trn_2", SessionID: "s", Status: TurnQueued, Trigger: "user", StartedAt: at},
	}
	items := []*Item{
		{ID: "itm_1", SessionID: "s", TurnID: "trn_1", ParentItemID: ptr("itm_0"), Ordinal: 4, Type: "command", Status: ItemCompleted,
			StartedAt: at, EndedAt: &at, NativeID: ptr("tool:1"), Body: json.RawMessage(`{"z":1,"a":[1.50,2e3],"command":"ls"}`)},
		{ID: "itm_2", SessionID: "s", TurnID: "trn_1", Type: "user_message", Status: ItemRunning, StartedAt: at},
	}
	resolution := &Resolution{Decision: "accept", Answers: map[string][]string{"q2": {"b"}, "q1": {}}, Feedback: "f", By: "delegate", Via: "MCP", At: at}
	requests := []*Request{
		{ID: "req_1", SessionID: "s", TurnID: "trn_1", ItemID: "itm_1", NativeID: "hidden", Kind: "question", Status: RequestResolved, Title: "Q",
			Detail:  json.RawMessage(`{"tool":"Ask","input":{"b":1,"a":2}}`),
			Options: []Option{{Decision: "accept", Label: "Allow", Warning: "w"}, {Decision: "decline", Label: "Deny"}},
			Questions: []Question{
				{ID: "q1", Text: "Which?", Header: "H", Options: []QuestionOption{{Label: "a", Description: "d"}, {Label: "b"}}, Multi: true, FreeText: true,
					Optional: true, Default: []string{}, Input: "integer"},
				{ID: "q2", Text: "Free", Default: []string{"x"}},
				{ID: "q3", Text: "None", Options: []QuestionOption{}},
			},
			Answer: AnswerLive, Resolution: resolution, CreatedAt: at},
		{ID: "req_2", SessionID: "s", Kind: "command", Status: RequestPending, CreatedAt: at},
		{ID: "req_3", SessionID: "s", Kind: "plan", Status: RequestExpired, Options: []Option{}, Questions: []Question{}, Resolution: &Resolution{By: "host", At: at}, CreatedAt: at},
	}
	sess := fullSession()
	for _, snap := range []*Snapshot{
		{Seq: 9, Session: sess, Turns: turns, Items: items, Requests: requests, HasMore: true},
		{Seq: 1, Session: &Session{ID: "s"}, Turns: []*Turn{}, Items: []*Item{}, Requests: []*Request{}},
	} {
		sameJSON(t, "snapshot", snap, snap.wire())
	}
	for _, page := range []*Page{
		{Items: items, Turns: turns, Requests: requests, HasMore: true},
		{Items: []*Item{}, Turns: []*Turn{}, Requests: []*Request{}},
	} {
		sameJSON(t, "page", page, page.wire())
	}
	sameJSON(t, "resolution", resolution, resolution.wire())

	events := []Event{
		{Seq: 3, At: at, CommandID: ptr("cmd"), Type: EventItemUpdated, SessionID: "s", Entity: json.RawMessage(`{"id":"itm_1","body":{"b":2,"a":1}}`)},
		{Seq: 4, At: at, Type: EventSessionRemoved, SessionID: "s", Entity: json.RawMessage(`{"id":"s"}`)},
	}
	sameJSON(t, "events", events, wire.Each(events, Event.wire))
}

func TestReadsWriteWhatTheyDid(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 600, time.FixedZone("", -5*3600))
	for _, r := range []*Recent{
		{Session: fullSession(), Waiting: &RecentRequest{ID: "req_1", Kind: "question", Title: "Q", Tool: "Ask", Command: "ls", Paths: []string{"a", "b"},
			Plan: "p", Detail: "d", AnswerBy: "session_answer", Options: []Option{{Decision: "accept", Label: "Allow"}},
			Questions: []Question{{ID: "q", Text: "?", Default: []string{}}}, CreatedAt: at},
			Entries: []RecentEntry{{Kind: "assistant", At: at, Text: "hi", Status: "completed", Detail: "d", Clipped: true}, {Kind: "user", At: at, Text: "x"}}, HasMore: true},
		{Session: &Session{ID: "s"}, Waiting: &RecentRequest{ID: "r", Paths: []string{}, Options: []Option{}, Questions: []Question{}, CreatedAt: at}, Entries: []RecentEntry{}},
		{Session: &Session{ID: "s"}, Entries: []RecentEntry{}},
	} {
		sameJSON(t, "recent", r, r.wire())
	}
	for _, d := range []*Details{
		{FetchedAt: at, Context: &ContextDetail{Used: 1, Window: 2, AutoCompactAt: 3, Parts: []ContextPart{{Name: "n", Tokens: 4, Kind: "used"}},
			MemoryFiles: []ContextFile{{Path: "/p", Tokens: 5}}, MCPTools: 6, Skills: 7, Commands: 8},
			MCPServers: []MCPServer{{Name: "gh", Status: "connected", Tools: 2, Scope: "user", Error: "e", SignIn: true}, {Name: "x", Status: "failed"}},
			Total:      &Usage{Input: 1}, LastTurn: &Usage{Output: 2}, Dormant: true},
		{FetchedAt: at, Context: &ContextDetail{Parts: []ContextPart{}, MemoryFiles: []ContextFile{}}, MCPServers: []MCPServer{}},
		{FetchedAt: at},
	} {
		sameJSON(t, "details", d, d.wire())
	}
	folders := []FolderUse{{Path: "/a", LastUsed: at}, {Path: "/b", LastUsed: at.UTC()}}
	sameJSON(t, "folders", folders, wire.Each(folders, FolderUse.wire))
	for _, d := range []*worktreeDraft{{SessionID: "s", Text: "t", Images: []string{"a"}, MessageID: "m"}, {SessionID: "s"}, {Images: []string{}}} {
		sameJSON(t, "worktree draft", d, d.wire())
	}
}
