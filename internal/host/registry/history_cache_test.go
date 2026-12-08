package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// cachedSession is a session on disk and the registry that keeps its history index between calls.
type cachedSession struct {
	t    *testing.T
	home string
	id   string
	path string // the session's own transcript
	r    *Registry
}

func registryAt(home string) *Registry {
	return &Registry{ClaudeHome: home, records: map[string]*Record{}, live: map[string]string{}, ran: map[string]bool{}}
}

func newCachedSession(t *testing.T, id string, lines ...string) *cachedSession {
	t.Helper()
	home := t.TempDir()
	c := &cachedSession{t: t, home: home, id: id, path: filepath.Join(home, "projects", "-w", id+".jsonl"), r: registryAt(home)}
	c.write(c.path, lines...)
	return c
}

func (c *cachedSession) write(path string, lines ...string) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		c.t.Fatal(err)
	}
	data := ""
	if len(lines) > 0 {
		data = strings.Join(lines, "\n") + "\n"
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

func (c *cachedSession) agent(name string) string {
	return filepath.Join(strings.TrimSuffix(c.path, ".jsonl"), "subagents", "agent-"+name+".jsonl")
}

func (c *cachedSession) meta(name, toolUseID string) {
	c.t.Helper()
	c.write(strings.TrimSuffix(c.agent(name), ".jsonl")+".meta.json", `{"agentType":"Explore","toolUseId":"`+toolUseID+`"}`)
}

func (c *cachedSession) raw(path, data string) {
	c.t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		c.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(data); err != nil {
		c.t.Fatal(err)
	}
}

// index is the cached index of one of the session's files, nil when none is kept.
func (c *cachedSession) index(path string) *fileIndex {
	c.r.transcripts.mu.Lock()
	s := c.r.transcripts.sessions[c.path]
	c.r.transcripts.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[path]
}

// answer is a history call's whole outcome, comparable between registries.
func answer(r *Registry, id string, limit int, before string) string {
	res, err := r.History(id, limit, before)
	var we *wire.Error
	if errors.As(err, &we) {
		return fmt.Sprintf("error %d: %s", we.Code, we.Message)
	}
	if err != nil {
		return "error: " + err.Error()
	}
	data, _ := json.Marshal(res)
	return string(data)
}

// same asks the registry that has the session's index what a registry that never read the session
// answers, for the newest page and the page before every message and before an unknown one, at a
// few limits; every answer must be the same. It returns the number of messages.
func (c *cachedSession) same(what string) int {
	c.t.Helper()
	whole, err := registryAt(c.home).History(c.id, HistoryMax, "")
	if err != nil {
		c.t.Fatalf("%s: %v", what, err)
	}
	cursors := []string{"", "no-such-uuid"}
	for _, m := range whole.Messages {
		cursors = append(cursors, m.UUID)
	}
	for _, limit := range []int{1, 3, HistoryLimit} {
		for _, before := range cursors {
			got, want := answer(c.r, c.id, limit, before), answer(registryAt(c.home), c.id, limit, before)
			if got != want {
				c.t.Fatalf("%s: limit %d before %q:\n cached %s\n fresh  %s", what, limit, before, got, want)
			}
		}
	}
	return len(whole.Messages)
}

func (c *cachedSession) resets(path string) int {
	c.t.Helper()
	x := c.index(path)
	if x == nil {
		c.t.Fatalf("no index is kept for %s", path)
	}
	return x.resets
}

func TestHistoryCacheReadsWhatWasAppended(t *testing.T) {
	c := newCachedSession(t, "grow", own("m1", 1), `{"type":"summary","summary":"A title"}`, own("m2", 5), own("", 6))
	c.write(c.agent("a"), sub("a1", 2), sub("a2", 7))
	c.meta("a", "toolu_a")
	if n := c.same("first read"); n != 5 {
		t.Fatalf("%d messages", n)
	}
	size := func(path string) int64 {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Size()
	}
	check := func(what string, want int) {
		t.Helper()
		if n := c.same(what); n != want {
			t.Fatalf("%s: %d messages, want %d", what, n, want)
		}
		for _, path := range []string{c.path, c.agent("a")} {
			if x := c.index(path); x.resets != 0 || x.end != size(path) {
				t.Fatalf("%s: %s was indexed again %d times, to %d of %d bytes", what, filepath.Base(path), x.resets, x.end, size(path))
			}
		}
	}
	// The session goes on: a queued prompt written late with the time it was typed, a line without
	// a time, a line without a uuid, lines that are not messages.
	appendLines(t, c.path, own("late", 0), own("m3", -1), `not json at all`, own("", 9), own("m4", 12))
	check("the session's transcript grew", 9)
	// The sub-agent goes on, with a line timed before its last and one without a time.
	appendLines(t, c.agent("a"), sub("a3", 3), sub("a4", -1), sub("a5", 10))
	check("the sub-agent's transcript grew", 12)
	appendLines(t, c.path, own("m5", 13))
	appendLines(t, c.agent("a"), sub("a6", 13), sub("a7", 11))
	check("both grew", 15)
	// Nothing new: nothing to read, the same answers.
	check("nothing grew", 15)
	if _, err := c.r.History(c.id, 5, ""); err != nil {
		t.Fatal(err)
	}
	// What is kept is an index, not messages: a few dozen bytes each.
	if kept := c.r.transcripts.bytes; kept <= 0 || kept > 16*1024 {
		t.Fatalf("the index of 15 messages takes %d bytes", kept)
	}
}

func TestHistoryCacheFollowsSubAgentFiles(t *testing.T) {
	c := newCachedSession(t, "subs", own("m1", 1), own("m2", 9))
	c.same("no sub-agents")
	// A sub-agent's transcript without a meta is not part of the history yet.
	c.write(c.agent("b"), sub("b1", 2), sub("b2", 3))
	if n := c.same("a transcript without a meta"); n != 2 {
		t.Fatalf("%d messages", n)
	}
	c.meta("b", "toolu_b")
	if n := c.same("its meta appeared"); n != 4 {
		t.Fatalf("%d messages", n)
	}
	// A second sub-agent whose name sorts first: ties and positions follow the files by name.
	c.write(c.agent("a"), sub("a1", 2), sub("a2", 3))
	c.meta("a", "toolu_a")
	if n := c.same("another sub-agent"); n != 6 {
		t.Fatalf("%d messages", n)
	}
	// The meta names another parent: the messages are tagged with it, and nothing is read again.
	c.meta("b", "toolu_other")
	c.same("a meta changed")
	res, err := c.r.History(c.id, HistoryMax, "")
	if err != nil {
		t.Fatal(err)
	}
	parents := map[string]string{}
	for _, m := range res.Messages {
		parents[m.UUID] = wire.Val(m.ParentToolUseID, "")
	}
	if parents["b1"] != "toolu_other" || parents["a1"] != "toolu_a" || parents["m1"] != "" || c.resets(c.agent("b")) != 0 {
		t.Fatalf("parents %v, b indexed again %d times", parents, c.resets(c.agent("b")))
	}
	// A meta that no longer names a parent takes the file out; back, it is in again.
	c.write(strings.TrimSuffix(c.agent("b"), ".jsonl")+".meta.json", `{"agentType":"Explore"}`)
	if n := c.same("a meta lost its toolUseId"); n != 4 || c.index(c.agent("b")) != nil {
		t.Fatalf("%d messages, index kept: %v", n, c.index(c.agent("b")) != nil)
	}
	c.meta("b", "toolu_b")
	if n := c.same("the meta is back"); n != 6 {
		t.Fatalf("%d messages", n)
	}
	// A sub-agent's transcript deleted.
	if err := os.Remove(c.agent("a")); err != nil {
		t.Fatal(err)
	}
	if n := c.same("a sub-agent's transcript deleted"); n != 4 || c.index(c.agent("a")) != nil {
		t.Fatalf("%d messages, index kept: %v", n, c.index(c.agent("a")) != nil)
	}
}

func TestHistoryCacheIndexesARewrittenFileAgain(t *testing.T) {
	lines := []string{own("m1", 1), own("m2", 2), own("m3", 3), own("m4", 4), own("m5", 5)}
	start := func(t *testing.T) *cachedSession {
		c := newCachedSession(t, "rewrite", lines...)
		c.write(c.agent("a"), sub("a1", 2), sub("a2", 6))
		c.meta("a", "toolu_a")
		if n := c.same("first read"); n != 7 {
			t.Fatalf("%d messages", n)
		}
		return c
	}
	modified := func(t *testing.T, path string) time.Time {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.ModTime()
	}
	rewrite := func(t *testing.T, path, data string) {
		// In place: the same file, as a writer that truncates and writes it again leaves it.
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := strings.Join(lines, "\n") + "\n"

	t.Run("shorter, cut at a line", func(t *testing.T) {
		c := start(t)
		rewrite(t, c.path, strings.Join(lines[:3], "\n")+"\n")
		if n := c.same("cut"); n != 5 || c.resets(c.path) != 1 || c.resets(c.agent("a")) != 0 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("shorter, cut inside a line", func(t *testing.T) {
		c := start(t)
		if err := os.Truncate(c.path, int64(len(all)-10)); err != nil {
			t.Fatal(err)
		}
		if n := c.same("cut"); n != 6 || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("empty", func(t *testing.T) {
		c := start(t)
		rewrite(t, c.path, "")
		if n := c.same("emptied"); n != 2 || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
		appendLines(t, c.path, own("n1", 1))
		if n := c.same("written again"); n != 3 {
			t.Fatalf("%d messages", n)
		}
	})
	t.Run("the same length, another last line, the same modification time", func(t *testing.T) {
		c := start(t)
		was := modified(t, c.path)
		other := strings.Replace(all, `"m5"`, `"x5"`, 1)
		if len(other) != len(all) {
			t.Fatal("not the same length")
		}
		rewrite(t, c.path, other)
		if err := os.Chtimes(c.path, was, was); err != nil {
			t.Fatal(err)
		}
		if n := c.same("rewritten"); n != 7 || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
		if res, _ := c.r.History(c.id, 1, "a2"); len(res.Messages) != 1 || res.Messages[0].UUID != "x5" {
			t.Fatalf("the rewritten line is not the one read: %+v", res.Messages)
		}
	})
	t.Run("the same length, the same last lines, another modification time", func(t *testing.T) {
		// The bytes before the end are the ones indexed: the first line changed, 600 bytes earlier.
		long := append([]string{own("m0", 0)}, lines...)
		for i := range 6 {
			long = append(long, own(fmt.Sprintf("tail%d", i), 10+i))
		}
		c := newCachedSession(t, "rewrite", long...)
		c.same("first read")
		data := strings.Join(long, "\n") + "\n"
		other := strings.Replace(data, `"m0"`, `"x0"`, 1)
		if len(other) != len(data) || other[len(other)-fingerprintBytes-200:] != data[len(data)-fingerprintBytes-200:] {
			t.Fatal("not the same length and end")
		}
		rewrite(t, c.path, other)
		later := modified(t, c.path).Add(2 * time.Second)
		if err := os.Chtimes(c.path, later, later); err != nil {
			t.Fatal(err)
		}
		if n := c.same("rewritten"); n != len(long) || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("the same bytes, another modification time", func(t *testing.T) {
		// An append halfway: Linux sets the modification time before the size, so for a moment
		// the file has its old size and bytes and a new time. It is not rewritten.
		c := start(t)
		later := modified(t, c.path).Add(2 * time.Second)
		if err := os.Chtimes(c.path, later, later); err != nil {
			t.Fatal(err)
		}
		if n := c.same("touched"); n != 7 || c.resets(c.path) != 0 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
		appendLines(t, c.path, own("m6", 6))
		if n := c.same("appended"); n != 8 || c.resets(c.path) != 0 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("longer, other bytes before the old end", func(t *testing.T) {
		c := start(t)
		was := modified(t, c.path)
		rewrite(t, c.path, strings.Join([]string{own("n1", 1), own("n2", 2), own("n3", 3), own("n4", 4), own("n5", 5), own("n6", 6), own("n7", 7)}, "\n")+"\n")
		if err := os.Chtimes(c.path, was, was); err != nil {
			t.Fatal(err)
		}
		if n := c.same("rewritten"); n != 9 || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("another file at the path", func(t *testing.T) {
		// A new file moved over the old one, starting with the old one's bytes: only that it is
		// another file says the index is not its own.
		c := start(t)
		was := modified(t, c.path)
		next := c.path + ".next"
		rewrite(t, next, all+own("m6", 6)+"\n")
		if err := os.Chtimes(next, was, was); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, c.path); err != nil {
			t.Fatal(err)
		}
		if n := c.same("replaced"); n != 8 || c.resets(c.path) != 1 {
			t.Fatalf("%d messages, indexed again %d times", n, c.resets(c.path))
		}
	})
	t.Run("a sub-agent's transcript rewritten", func(t *testing.T) {
		c := start(t)
		rewrite(t, c.agent("a"), sub("z1", 4)+"\n")
		if n := c.same("rewritten"); n != 6 || c.resets(c.agent("a")) != 1 || c.resets(c.path) != 0 {
			t.Fatalf("%d messages, indexed again %d and %d times", n, c.resets(c.agent("a")), c.resets(c.path))
		}
	})
	t.Run("deleted", func(t *testing.T) {
		c := start(t)
		if err := os.Remove(c.path); err != nil {
			t.Fatal(err)
		}
		if n := c.same("deleted"); n != 0 {
			t.Fatalf("%d messages", n)
		}
		if got := answer(c.r, c.id, 5, "m3"); !strings.HasPrefix(got, "error 404") {
			t.Fatalf("before a message of a deleted transcript: %s", got)
		}
		if len(c.r.transcripts.sessions) != 0 || c.r.transcripts.bytes != 0 {
			t.Fatalf("an index is kept for a deleted transcript: %d sessions, %d bytes", len(c.r.transcripts.sessions), c.r.transcripts.bytes)
		}
		c.write(c.path, own("n1", 1), own("n2", 3))
		if n := c.same("written again"); n != 4 {
			t.Fatalf("%d messages", n)
		}
	})
}

func TestHistoryCacheLeavesAPartialLastLine(t *testing.T) {
	c := newCachedSession(t, "partial", own("m1", 1), own("m2", 2))
	c.write(c.agent("a"), sub("a1", 3))
	c.meta("a", "toolu_a")
	c.same("first read")
	for _, file := range []struct {
		path string
		line string
		uuid string
	}{{c.path, own("m3", 4), "m3"}, {c.agent("a"), sub("a2", 5), "a2"}} {
		st, err := os.Stat(file.path)
		if err != nil {
			t.Fatal(err)
		}
		whole := st.Size()
		count := c.same("before " + file.uuid)
		// The CLI is in the middle of the line: first a part that is no JSON, then all of it, which
		// is a message but for its newline.
		for _, cut := range []int{len(file.line) / 2, len(file.line)} {
			c.raw(file.path, file.line[:cut])
			if n := c.same("a partial line"); n != count {
				t.Fatalf("%d of %d bytes of %s written: %d messages, want %d", cut, len(file.line), file.uuid, n, count)
			}
			if x := c.index(file.path); x.end != whole || x.resets != 0 {
				t.Fatalf("%d of %d bytes of %s written: indexed to %d of %d whole bytes, again %d times", cut, len(file.line), file.uuid, x.end, whole, x.resets)
			}
			if got := answer(c.r, c.id, 5, file.uuid); !strings.HasPrefix(got, "error 404") {
				t.Fatalf("before a message whose line is not whole: %s", got)
			}
			if err := os.Truncate(file.path, whole); err != nil {
				t.Fatal(err)
			}
		}
		// The newline arrives: the message is there, read from where the index stopped.
		c.raw(file.path, file.line[:7])
		c.same("a partial line")
		c.raw(file.path, file.line[7:]+"\n")
		if n := c.same("the whole line"); n != count+1 {
			t.Fatalf("%s written whole: %d messages, want %d", file.uuid, n, count+1)
		}
		if x := c.index(file.path); x.end != whole+int64(len(file.line))+1 || x.resets != 0 {
			t.Fatalf("%s written whole: indexed to %d, again %d times", file.uuid, x.end, x.resets)
		}
		if got := answer(c.r, c.id, 5, file.uuid); strings.HasPrefix(got, "error") {
			t.Fatalf("before %s: %s", file.uuid, got)
		}
	}
	// A transcript that is one partial line has no message yet.
	c = newCachedSession(t, "partial")
	c.raw(c.path, own("m1", 1))
	if n := c.same("only a partial line"); n != 0 {
		t.Fatalf("%d messages", n)
	}
	c.raw(c.path, "\n")
	if n := c.same("its newline"); n != 1 {
		t.Fatalf("%d messages", n)
	}
}

func TestHistoryCacheConcurrentCalls(t *testing.T) {
	c := newCachedSession(t, "busy", own("m0", 0))
	c.write(c.agent("a"), sub("a0", 0))
	c.meta("a", "toolu_a")
	const writes, readers = 40, 8
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				res, err := c.r.History(c.id, 7, "")
				if err != nil {
					t.Errorf("history: %v", err)
					return
				}
				// Whatever was written so far, a page is consecutive and without repeats.
				for i, m := range res.Messages {
					if i > 0 && m.Position != res.Messages[i-1].Position+1 {
						t.Errorf("positions %d then %d", res.Messages[i-1].Position, m.Position)
						return
					}
				}
				if len(res.Messages) > 0 {
					if _, err := c.r.History(c.id, 3, res.Messages[0].UUID); err != nil {
						t.Errorf("history before %s: %v", res.Messages[0].UUID, err)
						return
					}
				}
			}
		}()
	}
	for i := 1; i <= writes; i++ {
		appendLines(t, c.path, own(fmt.Sprintf("m%d", i), i))
		line := sub(fmt.Sprintf("a%d", i), i)
		c.raw(c.agent("a"), line[:len(line)/2])
		c.raw(c.agent("a"), line[len(line)/2:]+"\n")
	}
	close(done)
	wg.Wait()
	if n := c.same("after concurrent calls"); n != 2*(writes+1) {
		t.Fatalf("%d messages, want %d", n, 2*(writes+1))
	}
	for _, path := range []string{c.path, c.agent("a")} {
		if x := c.index(path); len(x.entries) != writes+1 || x.resets != 0 {
			t.Fatalf("%s: %d entries for %d messages, indexed again %d times", filepath.Base(path), len(x.entries), writes+1, x.resets)
		}
	}
}

func TestHistoryCacheKeepsWithinItsBudget(t *testing.T) {
	home := t.TempDir()
	r := registryAt(home)
	path := func(id string) string { return filepath.Join(home, "projects", "-w", id+".jsonl") }
	write := func(id string, count int) {
		var lines []string
		for i := range count {
			lines = append(lines, own(fmt.Sprintf("%s-%d", id, i), i%60))
		}
		c := &cachedSession{t: t, home: home, id: id, path: path(id), r: r}
		c.write(c.path, lines...)
	}
	kept := func() string {
		r.transcripts.mu.Lock()
		defer r.transcripts.mu.Unlock()
		var ids []string
		total := int64(0)
		for _, id := range []string{"one", "two", "three", "large"} {
			if s := r.transcripts.sessions[path(id)]; s != nil {
				ids = append(ids, id)
				total += s.bytes
			}
		}
		if total != r.transcripts.bytes || len(ids) != len(r.transcripts.sessions) {
			t.Fatalf("the cache counts %d bytes in %d sessions; its sessions take %d", r.transcripts.bytes, len(r.transcripts.sessions), total)
		}
		return strings.Join(ids, " ")
	}
	read := func(id string) {
		t.Helper()
		if got, want := answer(r, id, 5, ""), answer(registryAt(home), id, 5, ""); got != want {
			t.Fatalf("%s:\n cached %s\n fresh  %s", id, got, want)
		}
	}
	for _, id := range []string{"one", "two", "three"} {
		write(id, 20)
	}
	write("large", 400)
	read("one")
	r.transcripts.mu.Lock()
	each := r.transcripts.bytes
	r.transcripts.mu.Unlock()
	r.transcripts.budget = 2*each + each/2 // two of the small ones
	read("two")
	if got := kept(); got != "one two" {
		t.Fatalf("kept %q", got)
	}
	read("three")
	if got := kept(); got != "two three" {
		t.Fatalf("kept %q after a third session: the least recently used goes", got)
	}
	read("two")
	read("one")
	if got := kept(); got != "one two" {
		t.Fatalf("kept %q", got)
	}
	// One larger than the whole budget is still kept while it is the one read: paging through it
	// reads its transcript once.
	read("large")
	if got := kept(); got != "large" {
		t.Fatalf("kept %q", got)
	}
	read("large")
	if x := r.transcripts.sessions[path("large")].files[path("large")]; x.resets != 0 || len(x.entries) != 400 {
		t.Fatalf("the large session: %d entries, indexed again %d times", len(x.entries), x.resets)
	}
	read("one")
	if got := kept(); got != "one" {
		t.Fatalf("kept %q", got)
	}
	// A transcript the registry deletes takes its index with it.
	r.records["one"] = &Record{SessionID: "one"}
	if _, deleted, err := r.Remove("one", true); err != nil || !deleted {
		t.Fatalf("remove: %v, deleted %v", err, deleted)
	}
	if got := kept(); got != "" {
		t.Fatalf("kept %q after removing the transcript", got)
	}
}

func TestAgentHistoryOnlyPagesTheSelectedChild(t *testing.T) {
	c := newCachedSession(t, "parent", own("parent-message", 1))
	c.write(c.agent("a"), sub("a1", 2), sub("a2", 3))
	c.write(c.agent("b"), sub("b1", 4))
	page, err := c.r.AgentHistory(c.id, "a", 1, "")
	if err != nil || !page.Truncated || len(page.Messages) != 1 || page.Messages[0].UUID != "a2" {
		t.Fatalf("latest child page: %+v, %v", page, err)
	}
	page, err = c.r.AgentHistory(c.id, "a", 1, "a2")
	if err != nil || page.Truncated || len(page.Messages) != 1 || page.Messages[0].UUID != "a1" {
		t.Fatalf("first child page: %+v, %v", page, err)
	}
	if _, err := c.r.AgentHistory(c.id, "../b", 1, ""); err == nil {
		t.Fatal("accepted a path as a child id")
	}
}
