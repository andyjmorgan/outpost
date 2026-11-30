package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const firstPrompt = `{"type":"user","cwd":"/w","message":{"role":"user","content":"make it compile"}}`

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "11111111-2222-3333-4444-555555555555.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTranscriptTitlePrecedence(t *testing.T) {
	summary := `{"type":"summary","summary":"Old summary"}`
	ai := func(s string) string { return `{"type":"ai-title","aiTitle":"` + s + `","sessionId":"x"}` }
	custom := func(s string) string { return `{"type":"custom-title","customTitle":"` + s + `","sessionId":"x"}` }
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"custom beats ai and summary", []string{summary, firstPrompt, ai("AI one"), custom("Mine"), ai("AI two")}, "Mine"},
		{"latest custom", []string{firstPrompt, custom("First"), custom("Second")}, "Second"},
		{"ai beats summary", []string{summary, firstPrompt, ai("Project drift from spec")}, "Project drift from spec"},
		{"latest ai", []string{firstPrompt, ai("Early"), ai("Late")}, "Late"},
		{"summary", []string{summary, firstPrompt}, "Old summary"},
		{"preview", []string{firstPrompt}, "make it compile"},
		{"blank titles skipped", []string{firstPrompt, ai("  "), custom("")}, "make it compile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TranscriptTitle(TranscriptInfo(writeTranscript(t, tc.lines...))); got != tc.want {
				t.Fatalf("title = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTranscriptTitleInTailBeyondHead(t *testing.T) {
	filler := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + strings.Repeat("x", 4000) + `"}]}}`
	lines := []string{firstPrompt, `{"type":"ai-title","aiTitle":"Early title"}`}
	for range 2 * headBytes / len(filler) {
		lines = append(lines, filler)
	}
	lines = append(lines, `{"type":"ai-title","aiTitle":"Current title"}`)
	path := writeTranscript(t, lines...)
	if st, _ := os.Stat(path); st.Size() <= headBytes+tailBytes/2 {
		t.Fatalf("transcript of %d bytes does not reach past the head", st.Size())
	}
	info := TranscriptInfo(path)
	if got := TranscriptTitle(info); got != "Current title" {
		t.Fatalf("title = %q, want the tail's", got)
	}
	if wire.Val(info.Preview, "") != "make it compile" || wire.Val(info.Cwd, "") != "/w" {
		t.Fatalf("head fields lost: %+v", info)
	}
}

// A background task's end wakes the CLI with an injected <task-notification> user message: the
// turn it starts is the agent's own, so history shows it without a prompt.
func TestTaskNotificationIsNotAPrompt(t *testing.T) {
	line := `{"type":"user","message":{"role":"user","content":"<task-notification>\n<task-id>b0qkx3tr3</task-id>\n<status>completed</status>\n</task-notification>"},"origin":{"kind":"task-notification"},"promptSource":"system","turnOrigin":"task_notification"}`
	v, ok := decode([]byte(line))
	if !ok {
		t.Fatal("decode failed")
	}
	if m := Message(v); m != nil {
		t.Fatalf("task notification became a history message: %+v", m)
	}
}

func TestTranscriptPreviewSkipsTaggedMessages(t *testing.T) {
	path := writeTranscript(t,
		`{"type":"user","message":{"role":"user","content":"<command-name>/clear</command-name>"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"meta caveat"}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"out"}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>"},{"type":"text","text":"fix the drift"}]}}`,
		`{"type":"user","message":{"role":"user","content":"later prompt"}}`)
	if got := wire.Val(TranscriptInfo(path).Preview, ""); got != "fix the drift" {
		t.Fatalf("preview = %q", got)
	}
	path = writeTranscript(t,
		`{"type":"user","message":{"role":"user","content":"<local-command-stdout>ok</local-command-stdout>"}}`,
		`{"type":"user","message":{"role":"user","content":"the real ask"}}`)
	if got := wire.Val(TranscriptInfo(path).Preview, ""); got != "the real ask" {
		t.Fatalf("preview = %q", got)
	}
}

func TestTranscriptInfoCacheFollowsChanges(t *testing.T) {
	path := writeTranscript(t, firstPrompt, `{"type":"ai-title","aiTitle":"One"}`)
	if got := TranscriptTitle(TranscriptInfo(path)); got != "One" {
		t.Fatalf("title = %q", got)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"custom-title","customTitle":"Renamed"}` + "\n")
	f.Close()
	later := time.Now().Add(time.Second)
	_ = os.Chtimes(path, later, later)
	if got := TranscriptTitle(TranscriptInfo(path)); got != "Renamed" {
		t.Fatalf("after append, title = %q", got)
	}
}

func TestViewNamesFromTranscript(t *testing.T) {
	home := t.TempDir()
	id := "f39319a2-0c61-43d9-9d35-e3d273db8970"
	dir := filepath.Join(home, "projects", "-w")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(firstPrompt+"\n"+`{"type":"ai-title","aiTitle":"Project drift from spec"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Registry{ClaudeHome: home, records: map[string]*Record{}, live: map[string]string{}, ran: map[string]bool{}}
	r.records[id] = &Record{SessionID: id}
	r.records["named"] = &Record{SessionID: "named", Name: wire.Ptr("Given")}
	names := map[string]string{}
	for _, s := range r.List() {
		names[s.SessionID] = wire.Val(s.Name, "")
	}
	if names[id] != "Project drift from spec" || names["named"] != "Given" {
		t.Fatalf("names = %v", names)
	}
}
