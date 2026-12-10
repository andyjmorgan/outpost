//go:build unix

package session

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// importer is the fake harness with conversations of its own outside Outpost.
type importer struct {
	*fake
	list       []Importable
	history    map[string][]ImportedMessage
	historyErr error
}

func (f *importer) Importable(_ context.Context, q ImportQuery) ([]Importable, error) {
	var out []Importable
	for _, imp := range f.list {
		if q.Search == "" || strings.Contains(strings.ToLower(imp.Title), strings.ToLower(q.Search)) {
			out = append(out, imp)
		}
	}
	slices.SortFunc(out, func(a, b Importable) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func (f *importer) ImportLookup(_ context.Context, id string) (*Importable, error) {
	for _, imp := range f.list {
		if imp.NativeID == id {
			return &imp, nil
		}
	}
	return nil, nil
}

func (f *importer) ImportHistory(_ context.Context, imp Importable, limit int) ([]ImportedMessage, error) {
	if f.historyErr != nil {
		return nil, f.historyErr
	}
	h := f.history[imp.NativeID]
	if len(h) > limit {
		h = h[len(h)-limit:]
	}
	return h, nil
}

func importRig(t *testing.T) (*rig, *importer, string) {
	r := newRig(t, false)
	r.fake.fork = ForkLatest
	dir := t.TempDir()
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	imp := &importer{fake: r.fake, history: map[string][]ImportedMessage{}}
	imp.list = []Importable{
		{NativeID: "old", Title: "Older one", Cwd: dir, UpdatedAt: at.Add(-time.Hour)},
		{NativeID: "new", Title: "Relay reconnect", Cwd: dir, Branch: "main", Model: "m1", UpdatedAt: at},
		{NativeID: "busy", Title: "Open in a terminal", Cwd: dir, UpdatedAt: at, Live: true},
		{NativeID: "gone", Title: "Folder deleted", Cwd: filepath.Join(dir, "nope"), UpdatedAt: at.Add(-2 * time.Hour)},
	}
	imp.history["new"] = []ImportedMessage{
		{Role: "user", Text: "Remember PELICAN", At: at.Add(-3 * time.Minute)},
		{Role: "assistant", Text: "OK", At: at.Add(-2 * time.Minute)},
		{Role: "user", Text: "Which word?", At: at.Add(-time.Minute)},
		{Role: "assistant", Text: "PELICAN", At: at},
	}
	r.svc.AddProfile("", imp)
	return r, imp, dir
}

func TestImportableListsClosedConversationsOnly(t *testing.T) {
	r, _, _ := importRig(t)
	if _, err := r.svc.Importable(r.ctx, "", "", 0); err == nil {
		t.Fatal("listed without a harness")
	}
	if _, err := r.svc.Importable(r.ctx, "claude", "", 0); err == nil {
		t.Fatal("listed a harness this machine cannot import")
	}
	list, err := r.svc.Importable(r.ctx, "fake", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range list.Sessions {
		got = append(got, s.NativeID)
	}
	if strings.Join(got, ",") != "new,old,gone" || list.Live != 1 || !list.Sessions[2].CwdMissing || list.Sessions[0].CwdMissing {
		t.Fatalf("list = %v live %d (%+v)", got, list.Live, list.Sessions)
	}
	if list, _ := r.svc.Importable(r.ctx, "fake", "relay", 0); len(list.Sessions) != 1 || list.Sessions[0].NativeID != "new" {
		t.Fatalf("search = %+v", list.Sessions)
	}
	// A pasted id is looked up, whatever the search would match.
	if list, _ := r.svc.Importable(r.ctx, "fake", "old", 0); len(list.Sessions) == 0 || list.Sessions[0].NativeID != "old" {
		t.Fatalf("id = %+v", list.Sessions)
	}
}

func TestImportTakesOverAClosedConversation(t *testing.T) {
	r, _, dir := importRig(t)
	r.must(r.cmd("", "session.import", map[string]any{"sessionId": "ses-imp", "harness": "fake", "nativeId": "new"}))
	s, _ := r.store.Session(r.ctx, "ses-imp")
	if s == nil || s.NativeID == nil || *s.NativeID != "new" || s.ForkedFrom != nil || *s.Title != "Relay reconnect" || s.TitleBy != "harness" ||
		s.Cwd != dir || s.Model == nil || *s.Model != "m1" || s.Status != StatusIdle {
		t.Fatalf("session = %+v", s)
	}
	turns, _ := r.store.Turns(r.ctx, "ses-imp")
	items, _ := r.store.Items(r.ctx, "ses-imp", 0, 50)
	if len(turns) != 2 || shapes(items) != "notice:completed:Imported from fake. | user_message:completed:Remember PELICAN | assistant_message:completed:OK | user_message:completed:Which word? | assistant_message:completed:PELICAN" {
		t.Fatalf("turns %d, items %s", len(turns), shapes(items))
	}
	// Now Outpost's: neither listed nor imported again, and it resumes the same conversation.
	if list, _ := r.svc.Importable(r.ctx, "fake", "", 0); len(list.Sessions) != 2 {
		t.Fatalf("still listed: %+v", list.Sessions)
	}
	if _, err := r.cmd("", "session.import", map[string]any{"harness": "fake", "nativeId": "new"}); code(err) != "conflict" {
		t.Fatalf("imported twice: %v", err)
	}
	r.must(r.cmd("ses-imp", "turn.send", map[string]any{"messageId": "m1", "text": "And now?"}))
	rt := r.runtimeOf(r.fake, "ses-imp")
	if rt.session.NativeID == nil || *rt.session.NativeID != "new" || !rt.session.RequireResume {
		t.Fatalf("opened as %+v", rt.session)
	}
}

func TestImportRefusesLiveMissingAndGoneConversations(t *testing.T) {
	r, _, _ := importRig(t)
	for id, want := range map[string]string{"busy": "conflict", "nope": "not_found", "gone": "invalid", "": "invalid"} {
		if _, err := r.cmd("", "session.import", map[string]any{"harness": "fake", "nativeId": id}); code(err) != want {
			t.Errorf("%q: %v, want %s", id, err, want)
		}
	}
}

func TestImportForkLeavesTheOriginal(t *testing.T) {
	r, _, _ := importRig(t)
	r.must(r.cmd("", "session.import", map[string]any{"sessionId": "ses-fork", "harness": "fake", "nativeId": "new", "fork": true}))
	s, _ := r.store.Session(r.ctx, "ses-fork")
	if s == nil || s.NativeID != nil || s.ForkedFrom == nil || s.ForkedFrom.NativeID != "new" || s.ForkedFrom.SessionID != "" {
		t.Fatalf("fork = %+v", s)
	}
	items, _ := r.store.Items(r.ctx, "ses-fork", 0, 50)
	if !strings.HasPrefix(shapes(items), "notice:completed:Forked from fake.") {
		t.Fatalf("items %s", shapes(items))
	}
	// The native fork is made at once.
	if rt := r.runtimeOf(r.fake, "ses-fork"); rt.session.ForkedFrom == nil || rt.session.ForkedFrom.NativeID != "new" {
		t.Fatalf("opened as %+v", rt.session)
	}
	// The original stays importable.
	if list, _ := r.svc.Importable(r.ctx, "fake", "relay", 0); len(list.Sessions) != 1 {
		t.Fatalf("original gone from the list: %+v", list.Sessions)
	}
}

func TestImportNoticeSaysWhenHistoryWasCut(t *testing.T) {
	r, imp, _ := importRig(t)
	var long []ImportedMessage
	for i := range importHistoryLimit + 5 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		long = append(long, ImportedMessage{Role: role, Text: "m"})
	}
	imp.history["old"] = long
	r.must(r.cmd("", "session.import", map[string]any{"sessionId": "ses-long", "harness": "fake", "nativeId": "old"}))
	items, _ := r.store.Items(r.ctx, "ses-long", 0, 500)
	if len(items) != importHistoryLimit+1 || !strings.Contains(shapes(items[:1]), "Earlier messages are not shown") {
		t.Fatalf("%d items, first %s", len(items), shapes(items[:1]))
	}
}

func TestImportRefusesAConversationFoundOpenWhileReadingIt(t *testing.T) {
	r, imp, _ := importRig(t)
	imp.historyErr = ErrImportLive
	if _, err := r.cmd("", "session.import", map[string]any{"sessionId": "ses-late", "harness": "fake", "nativeId": "new"}); code(err) != "conflict" {
		t.Fatalf("imported: %v", err)
	}
	if s, _ := r.store.Session(r.ctx, "ses-late"); s != nil {
		t.Fatal("a session was made")
	}
	// Any other failure to read it still imports, with a notice instead of the messages.
	imp.historyErr = context.DeadlineExceeded
	r.must(r.cmd("", "session.import", map[string]any{"sessionId": "ses-blind", "harness": "fake", "nativeId": "new"}))
	items, _ := r.store.Items(r.ctx, "ses-blind", 0, 50)
	if len(items) != 1 || !strings.Contains(shapes(items), "could not be shown") {
		t.Fatalf("items %s", shapes(items))
	}
}

func TestImportableAsksForMoreThanItShows(t *testing.T) {
	r, imp, dir := importRig(t)
	// Outpost's own conversation is newest; the list of one still shows an outside one.
	r.must(r.cmd("", "session.import", map[string]any{"sessionId": "ses-own", "harness": "fake", "nativeId": "new"}))
	imp.list = append(imp.list, Importable{NativeID: "x", Title: "x", Cwd: dir, UpdatedAt: time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)})
	list, err := r.svc.Importable(r.ctx, "fake", "", 1)
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].NativeID != "x" {
		t.Fatalf("%+v %v", list, err)
	}
}
