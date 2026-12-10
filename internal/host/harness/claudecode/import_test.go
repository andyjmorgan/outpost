//go:build unix

package claudecode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

const (
	impRenamed  = "11111111-1111-4111-8111-111111111111"
	impAITitle  = "22222222-2222-4222-8222-222222222222"
	impLast     = "33333333-3333-4333-8333-333333333333"
	impFirst    = "44444444-4444-4444-8444-444444444444"
	impNoCwd    = "55555555-5555-4555-8555-555555555555"
	impSideOnly = "66666666-6666-4666-8666-666666666666"
)

// importDir is a Claude config dir holding the testdata/import transcripts, the first in the
// list the newest, and an adapter whose profile uses it.
func importDir(t *testing.T) (*Adapter, string) {
	t.Helper()
	dir := t.TempDir()
	put := func(src, project, name string, age time.Duration) {
		data, err := os.ReadFile(filepath.Join("testdata", "import", src))
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "projects", project, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []string{impRenamed, impAITitle, impLast, impFirst, impNoCwd, impSideOnly} {
		project := "-home-u-alpha"
		if i%2 == 1 {
			project = "-home-u-other"
		}
		put(id+".jsonl", project, id+".jsonl", time.Duration(i+1)*time.Hour)
	}
	// A sub-agent's transcript, newest of all, is not a conversation of its own.
	put("subagent.jsonl", "-home-u-alpha", filepath.Join(impRenamed, "subagents", "agent-a.jsonl"), time.Minute)
	put("subagent.jsonl", "-home-u-alpha", filepath.Join(impRenamed, "subagents", "77777777-7777-4777-8777-777777777777.jsonl"), time.Minute)
	a := &Adapter{Env: func() []string { return []string{"CLAUDE_CONFIG_DIR=" + dir, "HOME=" + t.TempDir()} }}
	return a, dir
}

func ids(list []session.Importable) []string {
	var out []string
	for _, x := range list {
		out = append(out, x.NativeID)
	}
	return out
}

func TestImportableLists(t *testing.T) {
	a, _ := importDir(t)
	list, err := a.Importable(context.Background(), session.ImportQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(ids(list), ","), strings.Join([]string{impRenamed, impAITitle, impLast, impFirst}, ","); got != want {
		t.Fatalf("ids = %s, want %s", got, want)
	}
	first := list[0]
	if first.Title != "Renamed login work" || first.Cwd != "/home/u/beta" || first.Branch != "feature" || first.Model != "claude-opus-new" || first.Live {
		t.Fatalf("first = %+v", first)
	}
	if first.UpdatedAt.IsZero() || !list[0].UpdatedAt.After(list[1].UpdatedAt) {
		t.Fatalf("not newest first: %v, %v", list[0].UpdatedAt, list[1].UpdatedAt)
	}
	titles := map[string]string{}
	for _, x := range list {
		titles[x.NativeID] = x.Title
	}
	for id, want := range map[string]string{impAITitle: "Deploy script", impLast: "Latest question asked", impFirst: "Refactor the Parser module"} {
		if titles[id] != want {
			t.Errorf("title of %s = %q, want %q", id, titles[id], want)
		}
	}
	if list, _ := a.Importable(context.Background(), session.ImportQuery{Limit: 2}); len(list) != 2 || list[1].NativeID != impAITitle {
		t.Fatalf("limit 2 = %v", ids(list))
	}
}

func TestImportableSearch(t *testing.T) {
	a, _ := importDir(t)
	for search, want := range map[string]string{
		"LOGIN":   impRenamed, // title
		"deploy":  impAITitle,
		"first q": impLast, // first prompt, not the title
		"parser":  impFirst,
		"nothing": "",
	} {
		list, err := a.Importable(context.Background(), session.ImportQuery{Search: search, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(ids(list), ","); got != want {
			t.Errorf("search %q = %q, want %q", search, got, want)
		}
	}
}

func TestImportLookup(t *testing.T) {
	a, _ := importDir(t)
	ctx := context.Background()
	got, err := a.ImportLookup(ctx, impAITitle)
	if err != nil || got == nil || got.Title != "Deploy script" || got.Cwd != "/home/u/gamma" || got.Model != "claude-sonnet" {
		t.Fatalf("lookup = %+v, %v", got, err)
	}
	for _, id := range []string{impNoCwd, impSideOnly, "77777777-7777-4777-8777-777777777777", "../" + impRenamed, "*", "not-a-uuid", ""} {
		if got, err := a.ImportLookup(ctx, id); err != nil || got != nil {
			t.Errorf("lookup %q = %+v, %v; want nil", id, got, err)
		}
	}
}

func writeSessionFile(t *testing.T, dir string, pid int, id, procStart string) {
	t.Helper()
	p := filepath.Join(dir, "sessions", fmt.Sprintf("%d.json", pid))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"cwd":"/home/u/gamma","procStart":%q,"kind":"interactive"}`, pid, id, procStart)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func liveOf(t *testing.T, a *Adapter, id string) bool {
	t.Helper()
	got, err := a.ImportLookup(context.Background(), id)
	if err != nil || got == nil {
		t.Fatalf("lookup %s = %+v, %v", id, got, err)
	}
	list, _ := a.Importable(context.Background(), session.ImportQuery{Limit: 10})
	for _, x := range list {
		if x.NativeID == id && x.Live != got.Live {
			t.Fatalf("list and lookup disagree on live: %v, %v", x.Live, got.Live)
		}
	}
	return got.Live
}

func TestImportLive(t *testing.T) {
	a, dir := importDir(t)
	start, ok := procStartOf(os.Getpid())
	if goruntime.GOOS == "linux" && (!ok || start == "") {
		t.Fatalf("procStartOf(self) = %q, %v", start, ok)
	}
	writeSessionFile(t, dir, os.Getpid(), impAITitle, start)
	if !liveOf(t, a, impAITitle) {
		t.Fatal("open in a running process (matching start time): want live")
	}
	if liveOf(t, a, impLast) {
		t.Fatal("no session file: want not live")
	}

	// The pid is someone else's now: its start time differs.
	if goruntime.GOOS == "linux" {
		writeSessionFile(t, dir, os.Getpid(), impAITitle, start+"0")
		if liveOf(t, a, impAITitle) {
			t.Fatal("pid reused (start time differs): want not live")
		}
	}

	// A pid that is not running.
	_ = os.Remove(filepath.Join(dir, "sessions", fmt.Sprintf("%d.json", os.Getpid())))
	writeSessionFile(t, dir, 0x7ffffff0, impAITitle, "1")
	if liveOf(t, a, impAITitle) {
		t.Fatal("dead pid: want not live")
	}

	// Written to a moment ago: something has it open, whatever the session files say.
	p := filepath.Join(dir, "projects", "-home-u-other", impAITitle+".jsonl")
	now := time.Now()
	if err := os.Chtimes(p, now, now); err != nil {
		t.Fatal(err)
	}
	if !liveOf(t, a, impAITitle) {
		t.Fatal("just written: want live")
	}
}

func TestImportHistory(t *testing.T) {
	a, _ := importDir(t)
	ctx := context.Background()
	imp, _ := a.ImportLookup(ctx, impRenamed)
	msgs, err := a.ImportHistory(ctx, *imp, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range msgs {
		got = append(got, m.Role+": "+m.Text)
	}
	want := []string{
		"user: Fix the login bug",
		"assistant: Looking at it.\n\nFound it.",
		"user: Now add tests",
		"assistant: Tests added.",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("history =\n%q\nwant\n%q", got, want)
	}
	if !msgs[0].At.Equal(time.Date(2026, 12, 1, 10, 1, 0, 0, time.UTC)) {
		t.Fatalf("first at = %v", msgs[0].At)
	}

	last2, err := a.ImportHistory(ctx, *imp, 2)
	if err != nil || len(last2) != 2 || last2[0].Text != "Now add tests" || last2[1].Text != "Tests added." {
		t.Fatalf("last 2 = %+v, %v", last2, err)
	}
	if _, err := a.ImportHistory(ctx, session.Importable{NativeID: impNoCwd + "x"}, 10); err == nil {
		t.Fatal("unknown id: want an error")
	}
}

// A long transcript keeps only the last messages, and a line past the size limit is skipped.
func TestImportHistoryLong(t *testing.T) {
	var b strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&b, `{"type":"user","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"q%d"}}`+"\n", i)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":"2026-12-01T10:00:00Z","message":{"role":"assistant","model":"m","content":[{"type":"text","text":"a%d"}]}}`+"\n", i)
	}
	b.WriteString(`{"type":"user","message":{"role":"user","content":"` + strings.Repeat("x", importMaxLine) + `"}}` + "\n")
	b.WriteString(`{"type":"user","message":{"role":"user","content":"end"}}`)
	msgs, err := readHistory(context.Background(), strings.NewReader(b.String()), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || msgs[0].Text != "q4999" || msgs[1].Text != "a4999" || msgs[2].Text != "end" {
		t.Fatalf("got %+v", msgs)
	}
}

// TestImportRealSessions lists the machine's own Claude conversations, read only. Run with
// OUTPOST_IMPORT_REAL=1.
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
	live := 0
	for _, x := range list {
		if x.Live {
			live++
		}
	}
	t.Logf("%d importable (%d live) from %s in %v", len(list), live, a.configDir(), time.Since(start))
	for _, x := range list[:min(3, len(list))] {
		t.Logf("%s  %s  %q  %s  %s  live=%v", x.NativeID, x.UpdatedAt.Format(time.RFC3339), x.Title, x.Cwd, x.Model, x.Live)
	}
	closed := 0
	for _, x := range list {
		if !x.Live && closed < 3 {
			closed++
			start := time.Now()
			msgs, err := a.ImportHistory(context.Background(), x, 200)
			t.Logf("closed %s  %q  %s  history %d messages in %v, %v", x.NativeID, x.Title, x.Cwd, len(msgs), time.Since(start), err)
		}
	}
}

func TestImportFolderOutlivesItsWorktree(t *testing.T) {
	repo := t.TempDir()
	other := t.TempDir()
	tree := filepath.Join(repo, ".claude", "worktrees", "fix-x")
	gone := filepath.Join(t.TempDir(), "deleted")
	for _, c := range []struct {
		cwds []string
		want string
	}{
		{[]string{repo, other}, other},               // the last folder, while it is there
		{[]string{other, gone}, other},               // else the last one still there
		{[]string{tree}, repo},                       // a removed worktree: its repository
		{[]string{filepath.Join(tree, "web")}, repo}, // from a folder inside it too
		{[]string{gone}, gone},                       // nothing left: shown as gone
		{[]string{filepath.Join(gone, ".claude", "worktrees", "y")}, filepath.Join(gone, ".claude", "worktrees", "y")},
	} {
		i := &importInfo{cwds: c.cwds, cwd: c.cwds[len(c.cwds)-1]}
		if got := i.folder(); got != c.want {
			t.Errorf("%v: %q, want %q", c.cwds, got, c.want)
		}
	}
}
