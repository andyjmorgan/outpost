package pi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// The fixtures are Pi 1.9.1 session files, cut and scrubbed: a named conversation whose name
// and last answers are on a branch it left (/tree), one compacted, one with tool calls, and
// one with aborted runs and a steer.
const (
	impNamed   = "01a26457-71f6-7124-9b1c-997ed434ef3c"
	impCompact = "01a26458-d94b-778c-8cd4-236e6cca3bcf"
	impTools   = "01a263fe-64e5-7418-84a7-c4cbf21afa3c"
	impAborted = "01a26402-bf06-7431-a833-a638d7cbcf5d"
)

var impFiles = map[string]string{
	impNamed:   "2026-12-11T09-03-02-134Z_" + impNamed + ".jsonl",
	impCompact: "2026-12-11T09-04-34-123Z_" + impCompact + ".jsonl",
	impTools:   "2026-12-11T07-25-46-085Z_" + impTools + ".jsonl",
	impAborted: "2026-12-11T07-30-31-302Z_" + impAborted + ".jsonl",
}

// putSession copies a fixture into dir as Pi names it, last written age ago.
func putSession(t *testing.T, dir, id string, age time.Duration) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "import", impFiles[id]))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, impFiles[id])
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

// importAgent is a Pi agent dir holding the fixtures, in Pi's folder per working folder, the
// first in the list the newest, and an adapter whose Pi uses it.
func importAgent(t *testing.T) (*Adapter, string) {
	t.Helper()
	agent := t.TempDir()
	sessions := filepath.Join(agent, "sessions")
	for i, id := range []string{impNamed, impCompact, impTools, impAborted} {
		putSession(t, filepath.Join(sessions, fmt.Sprintf("--work-%d--", i)), id, time.Duration(i+1)*time.Hour)
	}
	// Not conversations: a file without a header, one with only a header, and not a session file.
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(sessions, "--work-0--", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("2026-12-11T10-00-00-000Z_aaaa.jsonl", `{"type":"message","id":"x","parentId":null,"message":{"role":"user","content":"hi"}}`+"\n")
	write("2026-12-11T10-00-00-000Z_bbbb.jsonl", `{"type":"session","version":3,"id":"bbbb","timestamp":"2026-12-11T10:00:00.000Z","cwd":"/work/b"}`+"\n")
	write("notes.txt", "not a session")
	return &Adapter{Env: func() []string { return []string{"HOME=" + t.TempDir(), "PI_CODING_AGENT_DIR=" + agent} }}, agent
}

func ids(list []session.Importable) []string {
	var out []string
	for _, x := range list {
		out = append(out, x.NativeID)
	}
	return out
}

func TestImportableLists(t *testing.T) {
	a, _ := importAgent(t)
	list, err := a.Importable(t.Context(), session.ImportQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(list), ","); got != strings.Join([]string{impNamed, impCompact, impTools, impAborted}, ",") {
		t.Fatalf("list = %v", ids(list))
	}
	named := list[0]
	// The name was given on a branch since left: Pi's own list still shows it, and so does this.
	// Updated is the last message's time, as Pi's list has it.
	if named.Title != "Colour chat" || named.Cwd != "/work/colours" || named.Model != "" || named.Live || named.Branch != "" ||
		!named.UpdatedAt.Equal(time.UnixMilli(1796979927111).UTC()) {
		t.Fatalf("named = %+v", named)
	}
	// Without a name, the first prompt. No model is named: Pi restores its own.
	if list[3].Title != "Run the shell command `sleep 30 && echo slept`, then say finished." || list[3].Model != "" {
		t.Fatalf("unnamed = %+v", list[3])
	}
	if two, err := a.Importable(t.Context(), session.ImportQuery{Limit: 2}); err != nil || len(two) != 2 {
		t.Fatalf("limit: %v %v", ids(two), err)
	}
}

// Search matches the name or the first prompt, as the other importers do.
func TestImportableSearch(t *testing.T) {
	a, _ := importAgent(t)
	for search, want := range map[string]string{
		"colour CHAT":     impNamed,
		"200 words":       impCompact,
		"one tool call":   impTools,
		"warm colour":     "", // a later prompt, not the first
		"nothing like it": "",
	} {
		list, err := a.Importable(t.Context(), session.ImportQuery{Search: search})
		if err != nil || strings.Join(ids(list), ",") != want {
			t.Fatalf("search %q = %v, %v; want %q", search, ids(list), err, want)
		}
	}
}

func TestImportLookup(t *testing.T) {
	a, _ := importAgent(t)
	one, err := a.ImportLookup(t.Context(), impTools)
	if err != nil || one == nil || one.NativeID != impTools || one.Cwd != "/work/tools" || !strings.HasPrefix(one.Title, "Do these in order") {
		t.Fatalf("lookup = %+v, %v", one, err)
	}
	for _, id := range []string{"bbbb", "aaaa", "01a26457", "../" + impNamed, "*", ""} {
		if one, err := a.ImportLookup(t.Context(), id); err != nil || one != nil {
			t.Fatalf("lookup %q = %+v, %v", id, one, err)
		}
	}
}

// A file the person named themselves (pi --session notes.jsonl) is listed, so it is found and
// read by the id in its header.
func TestImportLookupOwnFileName(t *testing.T) {
	home := t.TempDir()
	flat := filepath.Join(home, "flat")
	putSession(t, flat, impTools, time.Hour)
	if err := os.Rename(putSession(t, flat, impNamed, 2*time.Hour), filepath.Join(flat, "notes.jsonl")); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{Env: func() []string { return []string{"HOME=" + home, "PI_CODING_AGENT_SESSION_DIR=" + flat} }}
	list, err := a.Importable(t.Context(), session.ImportQuery{})
	if err != nil || strings.Join(ids(list), ",") != impTools+","+impNamed {
		t.Fatalf("list = %v, %v", ids(list), err)
	}
	one, err := a.ImportLookup(t.Context(), impNamed)
	if err != nil || one == nil || one.NativeID != impNamed {
		t.Fatalf("lookup = %+v, %v", one, err)
	}
	if got := history(t, a, impNamed, 10); len(got) == 0 {
		t.Fatal("no history")
	}
}

// A name given long after the start, with a great deal of output after it, is still the title
// and still found by a search.
func TestImportNameInALongFile(t *testing.T) {
	dir := t.TempDir()
	a := &Adapter{Env: func() []string { return []string{"HOME=" + dir, "PI_CODING_AGENT_SESSION_DIR=" + dir} }}
	var b strings.Builder
	filler := func(from, n int) {
		for i := from; i < from+n; i++ {
			fmt.Fprintf(&b, `{"type":"message","id":"f%d","parentId":"f%d","message":{"role":"toolResult","content":"%s"}}`+"\n", i, i-1, strings.Repeat("x", 1024))
		}
	}
	b.WriteString(`{"type":"session","version":3,"id":"long","timestamp":"2026-12-11T10:00:00.000Z","cwd":"/work/long"}` + "\n")
	b.WriteString(`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":"hello there"}}` + "\n")
	filler(0, 400)
	b.WriteString(`{"type":"session_info","id":"n1","parentId":"f399","name":"Quarterly numbers"}` + "\n")
	filler(400, 400)
	if err := os.WriteFile(filepath.Join(dir, "2026-12-11T10-00-00-000Z_long.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := a.Importable(t.Context(), session.ImportQuery{Search: "quarterly"})
	if err != nil || len(list) != 1 || list[0].Title != "Quarterly numbers" {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

// An id the person chose can be in use in two folders: a conversation is reopened by the file
// of its own folder, whichever was written last.
func TestReopenIsTheFoldersOwnFile(t *testing.T) {
	agent := t.TempDir()
	a := &Adapter{Env: func() []string { return []string{"HOME=" + t.TempDir(), "PI_CODING_AGENT_DIR=" + agent} }}
	put := func(folder, cwd string, age time.Duration) string {
		t.Helper()
		p := filepath.Join(agent, "sessions", folder, "2026-12-11T10-00-00-000Z_daily.jsonl")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		body := `{"type":"session","version":3,"id":"daily","timestamp":"2026-12-11T10:00:00.000Z","cwd":"` + cwd + `"}` + "\n" +
			`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":"hello"}}` + "\n"
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	one, two := put("--work-one--", "/work/one", 2*time.Hour), put("--work-two--", "/work/two", time.Hour)
	if got := a.reopen("daily", "/work/one"); got != one {
		t.Fatalf("reopen in /work/one = %s", got)
	}
	if got := a.reopen("daily", "/work/two"); got != two {
		t.Fatalf("reopen in /work/two = %s", got)
	}
	// No file for this folder: by id, as before, and Pi answers for it.
	if got := a.reopen("daily", "/work/three"); got != "daily" {
		t.Fatalf("reopen in /work/three = %s", got)
	}
	if got := a.reopen("never-saved", "/work/one"); got != "never-saved" {
		t.Fatalf("reopen of an unsaved conversation = %s", got)
	}
}

// PI_CODING_AGENT_SESSION_DIR and the sessionDir setting are flat folders, and win over the
// agent dir's.
func TestImportSessionDir(t *testing.T) {
	home := t.TempDir()
	agent := filepath.Join(home, ".pi", "agent")
	putSession(t, filepath.Join(agent, "sessions", "--work--"), impNamed, time.Hour)
	putSession(t, filepath.Join(home, "flat"), impTools, time.Hour)
	putSession(t, filepath.Join(home, "set"), impAborted, time.Hour)
	list := func(env ...string) string {
		t.Helper()
		a := &Adapter{Env: func() []string { return append([]string{"HOME=" + home}, env...) }}
		got, err := a.Importable(t.Context(), session.ImportQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(ids(got), ",")
	}
	if got := list(); got != impNamed {
		t.Fatalf("default: %s", got)
	}
	if got := list("PI_CODING_AGENT_SESSION_DIR=~/flat"); got != impTools {
		t.Fatalf("env: %s", got)
	}
	if err := os.WriteFile(filepath.Join(agent, "settings.json"), []byte(`{"sessionDir":"~/set"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := list(); got != impAborted {
		t.Fatalf("setting: %s", got)
	}
	if got := list("PI_CODING_AGENT_SESSION_DIR=" + filepath.Join(home, "flat")); got != impTools {
		t.Fatalf("env over setting: %s", got)
	}
	// A relative one is relative to wherever Pi starts: nothing to list.
	if got := list("PI_CODING_AGENT_SESSION_DIR=flat"); got != "" {
		t.Fatalf("relative: %s", got)
	}
}

func history(t *testing.T, a *Adapter, id string, limit int) []string {
	t.Helper()
	msgs, err := a.ImportHistory(context.Background(), session.Importable{NativeID: id}, limit)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range msgs {
		got = append(got, m.Role+": "+m.Text)
	}
	return got
}

// The current branch only: the answers on the branch left behind are not shown, and neither
// is the summary of it.
func TestImportHistoryFollowsTheBranch(t *testing.T) {
	a, _ := importAgent(t)
	want := []string{
		"user: Name three primary colours, one line.",
		"assistant: Red, yellow, and blue.",
		"user: Name one warm colour instead. One word.",
		"assistant: Red.",
	}
	if got := history(t, a, impNamed, 100); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("history =\n%q\nwant\n%q", got, want)
	}
	msgs, _ := a.ImportHistory(t.Context(), session.Importable{NativeID: impNamed}, 100)
	if !msgs[0].At.Equal(time.UnixMilli(1796979782213).UTC()) {
		t.Fatalf("first at = %v", msgs[0].At)
	}
	if got := history(t, a, impNamed, 2); strings.Join(got, "|") != strings.Join(want[2:], "|") {
		t.Fatalf("last 2 = %q", got)
	}
}

// What was compacted away is still shown: the person saw it. The summary is not a message.
func TestImportHistoryAcrossCompaction(t *testing.T) {
	a, _ := importAgent(t)
	got := history(t, a, impCompact, 100)
	if len(got) != 6 || got[0] != "user: Write about 200 words on the primary colours." || got[3] != "assistant: Orange" || got[5] != "assistant: Orange" {
		t.Fatalf("history = %q", got)
	}
}

// Tool calls, their results and reasoning are left out; a run of replies is joined into one.
// Aborted runs say nothing, and a message steered in is the person's.
func TestImportHistoryLeavesOutTools(t *testing.T) {
	a, _ := importAgent(t)
	got := history(t, a, impTools, 100)
	if len(got) != 4 || !strings.HasPrefix(got[1], "assistant: I'll do these one step at a time. Starting with step 1:\n\nStep 1 done:") ||
		got[2] != "user: Now use the edit tool to replace before with after in marker.txt, then say done." || got[3] != "assistant: done" {
		t.Fatalf("tools = %q", got)
	}
	want := []string{
		"user: Run the shell command `sleep 30 && echo slept`, then say finished.",
		"user: Run the shell command `sleep 20 && echo slept`, then say finished.",
		"user: Actually, when that finishes just reply with the single word STEERED.",
	}
	if got := history(t, a, impAborted, 100); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("aborted = %q", got)
	}
	if _, err := a.ImportHistory(t.Context(), session.Importable{NativeID: "missing"}, 10); err == nil {
		t.Fatal("unknown id: want an error")
	}
}

// A long file keeps only the last messages; a line too long to read whole still has its place
// in the tree, so what follows it is on the branch.
func TestImportHistoryLong(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"type":"session","version":3,"id":"long","timestamp":"2026-12-11T10:00:00.000Z","cwd":"/w"}` + "\n")
	parent := "null"
	entry := func(id, role, content string) {
		fmt.Fprintf(&b, `{"type":"message","id":"%s","parentId":%s,"timestamp":"2026-12-11T10:00:00.000Z","message":{"role":"%s","content":%s}}`+"\n", id, parent, role, content)
		parent = `"` + id + `"`
	}
	for i := range 5000 {
		entry(fmt.Sprintf("u%d", i), "user", fmt.Sprintf(`"q%d"`, i))
		entry(fmt.Sprintf("a%d", i), "assistant", fmt.Sprintf(`[{"type":"text","text":"a%d"}]`, i))
	}
	entry("big", "user", `[{"type":"image","data":"`+strings.Repeat("x", importMaxLine)+`","mimeType":"image/png"}]`)
	entry("end", "user", `"end"`)
	msgs, err := readHistory(context.Background(), strings.NewReader(b.String()), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || msgs[0].Text != "q4999" || msgs[1].Text != "a4999" || msgs[2].Text != "end" {
		t.Fatalf("got %+v", msgs)
	}
}

// A version 1 file has no tree: every message is shown.
func TestImportHistoryVersion1(t *testing.T) {
	v1 := `{"type":"session","id":"old","timestamp":"2025-01-01T10:00:00.000Z","cwd":"/w"}
{"type":"message","timestamp":"2025-01-01T10:00:01.000Z","message":{"role":"user","content":"hello"}}
{"type":"message","timestamp":"2025-01-01T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}
`
	msgs, err := readHistory(context.Background(), strings.NewReader(v1), 10)
	if err != nil || len(msgs) != 2 || msgs[0].Text != "hello" || msgs[1].Text != "hi" || !msgs[1].At.Equal(time.Date(2025, 1, 1, 10, 0, 2, 0, time.UTC)) {
		t.Fatalf("v1: %+v %v", msgs, err)
	}
}

// A file being written now is open.
func TestImportRecentWriteIsLive(t *testing.T) {
	a, agent := importAgent(t)
	p := filepath.Join(agent, "sessions", "--work-2--", impFiles[impTools])
	now := time.Now()
	if err := os.Chtimes(p, now, now); err != nil {
		t.Fatal(err)
	}
	one, err := a.ImportLookup(t.Context(), impTools)
	if err != nil || one == nil || !one.Live {
		t.Fatalf("just written: %+v %v", one, err)
	}
}

func TestIsPi(t *testing.T) {
	for cmdline, want := range map[string]bool{
		"pi\x00\x00\x00\x00": true, // after Pi renames itself
		"pi-rpc\x00\x00":     true, // Pi's RPC entry point
		"node\x00/home/u/.npm/bin/pi\x00--mode\x00rpc\x00":                               true,
		"node\x00/x/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js\x00": true,
		"/usr/bin/python3\x00/x/testdata/fakecli/pi\x00--mode\x00rpc\x00":                true,
		"node\x00/x/server.js\x00pi\x00":                                                 false,
		"pip\x00install\x00":                                                             false,
		"vim\x00pi\x00":                                                                  false,
		"":                                                                               false,
	} {
		if isPi([]byte(cmdline)) != want {
			t.Errorf("isPi(%q) = %v", cmdline, !want)
		}
	}
}

// TestImportRealSessions lists the conversations of the Pi profile PI_CODING_AGENT_DIR names,
// read only. Run with OUTPOST_IMPORT_REAL=1.
func TestImportRealSessions(t *testing.T) {
	if os.Getenv("OUTPOST_IMPORT_REAL") == "" {
		t.Skip("set OUTPOST_IMPORT_REAL=1")
	}
	a := &Adapter{}
	start := time.Now()
	list, err := a.Importable(context.Background(), session.ImportQuery{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d importable in %v", len(list), time.Since(start))
	for _, x := range list[:min(5, len(list))] {
		msgs, err := a.ImportHistory(context.Background(), x, 200)
		t.Logf("%s  %s  %q  %s  %s  live=%v  history %d, %v", x.NativeID, x.UpdatedAt.Format(time.RFC3339), x.Title, x.Cwd, x.Model, x.Live, len(msgs), err)
	}
}
