package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// writeSession writes a session's transcript and its sub-agents' (agent-<name>.jsonl beside a
// meta naming toolu_<name>) and returns the transcript's path.
func writeSession(t *testing.T, main []string, subs map[string][]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	write := func(file string, lines ...string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, main...)
	for name, lines := range subs {
		base := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "agent-"+name)
		write(base+".jsonl", lines...)
		write(base+".meta.json", `{"agentType":"Explore","toolUseId":"toolu_`+name+`"}`)
	}
	return path
}

func appendLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

// own is a message line of the session's own transcript, sub one of a sub-agent's; at is seconds
// past the minute, or negative for a line without a time, and uuid "" for a line without one.
func own(uuid string, at int) string { return messageLine(uuid, at, false) }
func sub(uuid string, at int) string { return messageLine(uuid, at, true) }

const noUUIDText = "a line without a uuid"

func messageLine(uuid string, at int, sidechain bool) string {
	m := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": noUUIDText}}
	if uuid != "" {
		m["uuid"] = uuid
		m["message"] = map[string]any{"role": "user", "content": "the text of " + uuid}
	}
	if at >= 0 {
		m["timestamp"] = fmt.Sprintf("2026-11-12T10:00:%02d.000Z", at)
	}
	if sidechain {
		m["isSidechain"] = true
	}
	data, _ := json.Marshal(m)
	return string(data)
}

func history(t *testing.T, path string, limit int, before string) ([]wire.ClaudeHistoryMessage, bool) {
	t.Helper()
	msgs, truncated, err := TranscriptHistory(path, limit, before)
	if err != nil {
		t.Fatalf("history(limit %d, before %q): %v", limit, before, err)
	}
	return msgs, truncated
}

func uuids(msgs []wire.ClaudeHistoryMessage) string {
	var out []string
	for _, m := range msgs {
		out = append(out, m.UUID)
	}
	return strings.Join(out, " ")
}

// walk pages back from the newest message to the oldest with before, and returns the pages put
// together oldest first.
func walk(t *testing.T, path string, limit int) []wire.ClaudeHistoryMessage {
	t.Helper()
	var all []wire.ClaudeHistoryMessage
	before := ""
	for calls := 0; ; calls++ {
		page, truncated := history(t, path, limit, before)
		if len(page) > limit || calls > 10000 {
			t.Fatalf("limit %d: a page of %d after %d calls", limit, len(page), calls)
		}
		all = append(slices.Clone(page), all...)
		if !truncated {
			return all
		}
		if len(page) == 0 {
			t.Fatalf("limit %d: an empty page before %q says older messages exist", limit, before)
		}
		before = page[0].UUID
	}
}

// A session with two sub-agents running at once, lines that are not messages, messages without a
// time and without a uuid.
func busySession(t *testing.T) (path string, count int) {
	main := []string{`{"type":"summary","summary":"A title"}`, `not json at all`}
	for i := range 23 {
		at := 2 * i
		if i%5 == 3 {
			at = -1
		}
		uuid := fmt.Sprintf("m%d", i)
		if i == 7 || i == 20 {
			uuid = ""
		}
		main = append(main, own(uuid, at))
		if i%4 == 0 {
			main = append(main,
				`{"type":"user","isMeta":true,"uuid":"meta","timestamp":"2026-11-12T10:00:00.000Z","message":{"role":"user","content":"meta"}}`,
				`{"type":"user","uuid":"noise","message":{"role":"user","content":"<command-name>/clear</command-name>"}}`,
				`{"type":"user","isSidechain":true,"uuid":"inline","message":{"role":"user","content":"an inline sidechain entry"}}`)
		}
	}
	var a, b []string
	for i := range 9 {
		a = append(a, sub(fmt.Sprintf("a%d", i), 5+3*i), `{"type":"attachment","isSidechain":true}`)
	}
	for i := range 7 {
		at := 6 + 4*i
		if i == 2 {
			at = -1
		}
		b = append(b, sub(fmt.Sprintf("b%d", i), at))
	}
	return writeSession(t, main, map[string][]string{"a": a, "b": b}), 23 + 9 + 7
}

func TestHistoryOrderIsOfTheWholeHistory(t *testing.T) {
	// By time across files; a message without a time, or with one earlier than the message before
	// it in its file, sorts with that one; ties keep the session's own first, then files by name.
	path := writeSession(t,
		[]string{own("m1", 5), own("m2", -1), own("m3", 2), own("m4", 9), own("m5", 12)},
		map[string][]string{
			"a": {sub("a1", 3), sub("a2", 5), sub("a3", -1), sub("a4", 9)},
			"b": {sub("b1", 9), sub("b2", 4), sub("b3", 10)},
		})
	const whole = "a1 m1 m2 m3 a2 a3 m4 a4 b1 b2 b3 m5"
	all, truncated := history(t, path, 1000, "")
	if got := uuids(all); got != whole || truncated {
		t.Fatalf("history = %s (truncated %v), want %s", got, truncated, whole)
	}
	for i, m := range all {
		if m.Position != int64(i) {
			t.Fatalf("%s at %d has position %d", m.UUID, i, m.Position)
		}
		parent := map[byte]string{'m': "", 'a': "toolu_a", 'b': "toolu_b"}[m.UUID[0]]
		if wire.Val(m.ParentToolUseID, "") != parent {
			t.Fatalf("%s: parentToolUseId %q", m.UUID, wire.Val(m.ParentToolUseID, ""))
		}
	}
	// A tail is a tail of that order, whatever each file's own last messages are: with one message
	// asked for, m2 has no time of its own and still sorts after m1.
	names := strings.Fields(whole)
	for limit := 1; limit <= len(names); limit++ {
		page, truncated := history(t, path, limit, "")
		if got, want := uuids(page), strings.Join(names[len(names)-limit:], " "); got != want || truncated != (limit < len(names)) {
			t.Fatalf("limit %d = %s (truncated %v), want %s", limit, got, truncated, want)
		}
	}
	short := writeSession(t, []string{own("m1", 5), own("m2", -1)}, map[string][]string{"a": {sub("a1", 3), sub("a2", 4)}})
	if page, _ := history(t, short, 1, ""); uuids(page) != "m2" || page[0].Position != 3 {
		t.Fatalf("last message = %+v, want m2 at 3", page)
	}
}

func TestHistoryPositionsAreTheSameOnEveryCall(t *testing.T) {
	path, count := busySession(t)
	all, truncated := history(t, path, HistoryMax, "")
	if len(all) != count || truncated {
		t.Fatalf("%d messages (truncated %v), want %d", len(all), truncated, count)
	}
	position := map[string]int64{}
	for i, m := range all {
		if m.Position != int64(i) {
			t.Fatalf("message %d has position %d", i, m.Position)
		}
		if _, dup := position[m.UUID]; dup || m.UUID == "" {
			t.Fatalf("message %d: uuid %q is empty or repeated", i, m.UUID)
		}
		position[m.UUID] = m.Position
	}
	check := func(what string, page []wire.ClaudeHistoryMessage, end int64) {
		t.Helper()
		for i, m := range page {
			if want, ok := position[m.UUID]; !ok || m.Position != want {
				t.Fatalf("%s: %s has position %d, want %d", what, m.UUID, m.Position, want)
			}
			if want := end - int64(len(page)) + int64(i); m.Position != want {
				t.Fatalf("%s: message %d has position %d, want %d: a page is consecutive and ends at its cursor", what, i, m.Position, want)
			}
		}
	}
	for _, limit := range []int{1, 2, 3, 7, 16, count, count + 1, HistoryMax} {
		page, truncated := history(t, path, limit, "")
		if len(page) != min(limit, count) || truncated != (limit < count) {
			t.Fatalf("limit %d: %d messages, truncated %v", limit, len(page), truncated)
		}
		check(fmt.Sprintf("limit %d", limit), page, int64(count))
		for _, cursor := range all {
			page, truncated := history(t, path, limit, cursor.UUID)
			want := int(min(int64(limit), cursor.Position))
			if len(page) != want || truncated != (cursor.Position > int64(limit)) {
				t.Fatalf("limit %d before %s (position %d): %d messages, truncated %v", limit, cursor.UUID, cursor.Position, len(page), truncated)
			}
			check(fmt.Sprintf("limit %d before %s", limit, cursor.UUID), page, cursor.Position)
		}
	}
}

func TestHistoryPagingWalksTheWholeHistory(t *testing.T) {
	path, count := busySession(t)
	all, _ := history(t, path, HistoryMax, "")
	for _, limit := range []int{1, 2, 5, 13, count - 1, count, HistoryLimit} {
		walked := walk(t, path, limit)
		if got, want := uuids(walked), uuids(all); got != want {
			t.Fatalf("limit %d walked %s, want %s", limit, got, want)
		}
		for i, m := range walked {
			if m.Position != int64(i) {
				t.Fatalf("limit %d: message %d walked with position %d", limit, i, m.Position)
			}
		}
		if len(walked) != count {
			t.Fatalf("limit %d walked %d messages, want %d", limit, len(walked), count)
		}
	}
	// The page before the oldest message is empty, and nothing is older.
	if page, truncated := history(t, path, 5, all[0].UUID); len(page) != 0 || truncated {
		t.Fatalf("before the oldest: %+v (truncated %v)", page, truncated)
	}
}

func TestHistoryPositionsHoldWhileTranscriptsGrow(t *testing.T) {
	path, count := busySession(t)
	was, _ := history(t, path, HistoryMax, "")
	// A queued prompt is written late with the time it was typed, and a sub-agent goes on.
	appendLines(t, path, own("late", 1), own("", -1), own("m-next", 50))
	appendLines(t, filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "agent-a.jsonl"), sub("a-next", 51))
	now, _ := history(t, path, HistoryMax, "")
	if len(now) != count+4 {
		t.Fatalf("%d messages after growing, want %d", len(now), count+4)
	}
	for i, m := range was {
		if now[i].UUID != m.UUID || now[i].Position != m.Position {
			t.Fatalf("position %d was %s, now %s (position %d)", i, m.UUID, now[i].UUID, now[i].Position)
		}
	}
	if got := now[count].UUID + " " + now[count+2].UUID + " " + now[count+3].UUID; got != "late m-next a-next" {
		t.Fatalf("appended messages: %s", uuids(now[count:]))
	}
	// A cursor taken before the growth reads the same page after it.
	old, _ := history(t, path, 5, was[10].UUID)
	if got, want := uuids(old), uuids(was[5:10]); got != want {
		t.Fatalf("page before %s = %s, want %s", was[10].UUID, got, want)
	}
}

// bigLine is a message of about size bytes once cut: text blocks of TextLimit characters.
func bigLine(uuid string, at int, size int) string {
	blocks := make([]any, 0, size/TextLimit)
	for range size / TextLimit {
		blocks = append(blocks, map[string]any{"type": "text", "text": strings.Repeat("x", TextLimit+500)})
	}
	data, _ := json.Marshal(map[string]any{"type": "assistant", "uuid": uuid, "timestamp": fmt.Sprintf("2026-11-12T10:00:%02d.000Z", at),
		"message": map[string]any{"role": "assistant", "content": blocks}})
	return string(data)
}

func wireSize(t *testing.T, msgs []wire.ClaudeHistoryMessage) int {
	t.Helper()
	total := 0
	for _, m := range msgs {
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		total += len(data)
	}
	return total
}

func TestHistoryBudgetCutsAPage(t *testing.T) {
	const count, each = 20, 120 * 1024
	var lines []string
	for i := range count {
		lines = append(lines, bigLine(fmt.Sprintf("big%d", i), i, each))
	}
	path := writeSession(t, lines, nil)
	page, truncated := history(t, path, HistoryLimit, "")
	if len(page) == 0 || len(page) >= count || !truncated {
		t.Fatalf("%d of %d messages, truncated %v: the budget should cut the page", len(page), count, truncated)
	}
	if size := wireSize(t, page); size > HistoryBudget || size+each+each/4 < HistoryBudget {
		t.Fatalf("a page of %d bytes for a budget of %d", size, HistoryBudget)
	}
	// Filled from the newest backwards: the page ends at the newest and is consecutive.
	for i, m := range page {
		if want := int64(count - len(page) + i); m.Position != want || m.UUID != fmt.Sprintf("big%d", want) {
			t.Fatalf("message %d is %s at %d, want position %d", i, m.UUID, m.Position, want)
		}
	}
	// The same budget cuts a page asked for with before, and truncated says another one exists.
	older, truncated := history(t, path, HistoryLimit, "big15")
	if len(older) == 0 || len(older) >= 15 || !truncated || older[len(older)-1].UUID != "big14" || wireSize(t, older) > HistoryBudget {
		t.Fatalf("before big15: %s, truncated %v", uuids(older), truncated)
	}
	walked := walk(t, path, HistoryLimit)
	if len(walked) != count || walked[0].UUID != "big0" || walked[count-1].UUID != "big19" {
		t.Fatalf("walked %s", uuids(walked))
	}
	for i, m := range walked {
		if m.Position != int64(i) {
			t.Fatalf("message %d walked with position %d", i, m.Position)
		}
	}
}

// A message larger than the whole budget is a page of its own: left out, no before could reach
// past it.
func TestHistoryPageHoldsAMessageLargerThanTheBudget(t *testing.T) {
	path := writeSession(t, []string{own("first", 1), bigLine("huge", 2, HistoryBudget+200*1024), own("last", 3)}, nil)
	page, truncated := history(t, path, HistoryLimit, "")
	if uuids(page) != "last" || !truncated {
		t.Fatalf("newest page: %s, truncated %v", uuids(page), truncated)
	}
	page, truncated = history(t, path, HistoryLimit, "last")
	if uuids(page) != "huge" || !truncated || page[0].Position != 1 || wireSize(t, page) <= HistoryBudget {
		t.Fatalf("before last: %s (%d bytes), truncated %v", uuids(page), wireSize(t, page), truncated)
	}
	if got := uuids(walk(t, path, HistoryLimit)); got != "first huge last" {
		t.Fatalf("walked %s", got)
	}
}

func TestHistoryUnknownBefore(t *testing.T) {
	path, _ := busySession(t)
	// Lines that are not messages have no place in the history, whatever uuid they carry.
	for _, before := range []string{"no-such-uuid", "meta", "noise", "inline"} {
		if msgs, truncated, err := TranscriptHistory(path, 5, before); !errors.Is(err, ErrNoSuchMessage) || len(msgs) != 0 || truncated {
			t.Fatalf("before %q: %v, %d messages", before, err, len(msgs))
		}
	}
	if _, _, err := TranscriptHistory(filepath.Join(t.TempDir(), "gone.jsonl"), 5, "m1"); !errors.Is(err, ErrNoSuchMessage) {
		t.Fatalf("before in a missing transcript: %v", err)
	}
	if msgs, truncated, err := TranscriptHistory(filepath.Join(t.TempDir(), "gone.jsonl"), 5, ""); err != nil || len(msgs) != 0 || truncated {
		t.Fatalf("a missing transcript: %v, %d messages", err, len(msgs))
	}
}

func TestRegistryHistoryErrors(t *testing.T) {
	home := t.TempDir()
	id := "f39319a2-0c61-43d9-9d35-e3d273db8970"
	file := filepath.Join(home, "projects", "-w", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(own("m1", 1)+"\n"+own("m2", 2)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Registry{ClaudeHome: home, records: map[string]*Record{}, live: map[string]string{}, ran: map[string]bool{}}
	res, err := r.History(id, 10, "m2")
	if err != nil || uuids(res.Messages) != "m1" || res.Truncated || res.SessionID != id {
		t.Fatalf("before m2: %+v, %v", res, err)
	}
	for _, session := range []string{id, "never-ran"} {
		var we *wire.Error
		_, err := r.History(session, 10, "nope")
		if !errors.As(err, &we) || we.Code != wire.CodeNotFound || !strings.Contains(we.Message, `"nope"`) || !strings.Contains(we.Message, session) {
			t.Fatalf("unknown before in %s: %v", session, err)
		}
	}
	if res, err := r.History("never-ran", 10, ""); err != nil || len(res.Messages) != 0 || res.Messages == nil || res.Truncated {
		t.Fatalf("no transcript: %+v, %v", res, err)
	}
}

func TestHistoryStandInUUID(t *testing.T) {
	shape := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	path := writeSession(t,
		[]string{own("m1", 1), own("", 2), own("m3", 3), own("", 4), own("m5", 5)},
		map[string][]string{"a": {sub("", 2), sub("a2", 3)}})
	all, _ := history(t, path, HistoryMax, "")
	if len(all) != 7 {
		t.Fatalf("%d messages", len(all))
	}
	standIns := map[string]int64{}
	for _, m := range all {
		if m.Content != noUUIDText {
			continue
		}
		if !shape.MatchString(m.UUID) {
			t.Fatalf("stand-in %q at %d is not UUID shaped", m.UUID, m.Position)
		}
		standIns[m.UUID] = m.Position
	}
	if len(standIns) != 3 {
		t.Fatalf("stand-ins: %v, want three different ones", standIns)
	}
	// The same on every call: whatever limit and before, and after the transcripts grew.
	appendLines(t, path, own("m6", 6), own("", 7))
	again, _ := history(t, path, HistoryMax, "")
	for limit := 1; limit <= len(again); limit++ {
		for _, m := range walk(t, path, limit) {
			if m.UUID != again[m.Position].UUID {
				t.Fatalf("limit %d: position %d is %s, was %s", limit, m.Position, m.UUID, again[m.Position].UUID)
			}
		}
	}
	for i, m := range all {
		if again[i].UUID != m.UUID {
			t.Fatalf("position %d is %s after growing, was %s", i, again[i].UUID, m.UUID)
		}
	}
	// And a cursor like any other.
	for uuid, position := range standIns {
		page, _ := history(t, path, 1, uuid)
		if position == 0 && len(page) != 0 || position > 0 && (len(page) != 1 || page[0].Position != position-1) {
			t.Fatalf("before stand-in %s (position %d): %+v", uuid, position, page)
		}
	}
}
