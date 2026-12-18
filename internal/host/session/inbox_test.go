package session

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestInboxNotesLifecycleCapsAndPrune(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := New(store)
	defer svc.Close()

	sub, initial, _, err := svc.WatchInbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.inbox.unsubscribe(sub)
	if len(initial) != 0 {
		t.Fatalf("initial notes = %d, want 0", len(initial))
	}

	// Record a note with markdown & image path; verify broadcast.
	saved, err := svc.RecordInboxNote(ctx, InboxNote{
		SessionID: "ses_1",
		Kind:      string(wire.NoticeKindInfo),
		Title:     "Audit summary",
		Body:      "Found 2 issues.\n\n![chart](/tmp/chart.png)",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := <-sub.C
	if ev.Type != wire.InboxEventTypeNoteAdded || ev.ID != saved.ID || ev.Note == nil || ev.Note.Title != "Audit summary" {
		t.Fatalf("unexpected add event: %+v", ev)
	}

	// Mark read, then unread, then dismiss.
	if err := svc.UpdateInboxNote(ctx, saved.ID, wire.InboxNoteActionRead); err != nil {
		t.Fatal(err)
	}
	ev = <-sub.C
	if ev.Type != wire.InboxEventTypeNoteUpdated || ev.Note == nil || ev.Note.ReadAt == nil {
		t.Fatalf("expected readAt set: %+v", ev)
	}
	if err := svc.UpdateInboxNote(ctx, saved.ID, wire.InboxNoteActionUnread); err != nil {
		t.Fatal(err)
	}
	ev = <-sub.C
	if ev.Type != wire.InboxEventTypeNoteUpdated || ev.Note == nil || ev.Note.ReadAt != nil {
		t.Fatalf("expected readAt cleared: %+v", ev)
	}
	if err := svc.UpdateInboxNote(ctx, saved.ID, wire.InboxNoteActionDismiss); err != nil {
		t.Fatal(err)
	}
	ev = <-sub.C
	if ev.Type != wire.InboxEventTypeNoteRemoved || ev.ID != saved.ID {
		t.Fatalf("expected removed event: %+v", ev)
	}

	// Per-session cap (InboxMaxNotesPerSess = 20): inserting 25 keeps only newest 20.
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < InboxMaxNotesPerSess+5; i++ {
		if _, err := svc.RecordInboxNote(ctx, InboxNote{
			SessionID: "ses_cap",
			Kind:      string(wire.NoticeKindInfo),
			Body:      fmt.Sprintf("note %d", i),
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.ListInboxNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != InboxMaxNotesPerSess {
		t.Fatalf("len(notes) = %d, want %d", len(list), InboxMaxNotesPerSess)
	}
	if list[0].Body != fmt.Sprintf("note %d", InboxMaxNotesPerSess+4) {
		t.Fatalf("newest note = %q", list[0].Body)
	}

	// Read notes stay for InboxReadTTL (7 days), then prune; unread notes stay until InboxNoteTTL (30 days).
	readAt := base.Add(2 * time.Hour)
	readNote, err := svc.RecordInboxNote(ctx, InboxNote{
		SessionID: "ses_read",
		Kind:      string(wire.NoticeKindInfo),
		Body:      "already read",
		CreatedAt: base,
		ReadAt:    &readAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	// At 6 days after readAt, both read and unread notes remain.
	removed, err := store.PruneInboxNotes(ctx, InboxNoteTTL, InboxReadTTL, readAt.Add(InboxReadTTL-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Fatalf("pruned too early: %v", removed)
	}
	// Past 7 days after readAt, only the read note is pruned; unread notes stay.
	removed, err = store.PruneInboxNotes(ctx, InboxNoteTTL, InboxReadTTL, readAt.Add(InboxReadTTL+time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != readNote.ID {
		t.Fatalf("removed = %v, want [%s]", removed, readNote.ID)
	}
	list, err = store.ListInboxNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != InboxMaxNotesPerSess {
		t.Fatalf("unread notes after 7d read prune = %d, want %d", len(list), InboxMaxNotesPerSess)
	}

	// Age TTL pruning drops unread notes older than Retention.Notes (30 days).
	if err := store.Prune(ctx, Retention{Events: time.Hour, PerSession: 10, Receipts: time.Hour, Outbox: time.Hour, Notes: InboxNoteTTL, ReadNotes: InboxReadTTL}, base.Add(InboxNoteTTL+time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err = store.ListInboxNotes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("notes after TTL prune = %d, want 0", len(list))
	}
}

func TestWorkerSessionUnreadAndUpToSeqGuard(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc := New(store)
	defer svc.Close()

	now := time.Now().UTC()
	worker := &Session{ID: "ses_w", Harness: HarnessClaude, Cwd: "/tmp", Mode: ModeAuto, Status: StatusIdle, CreatedAt: now, UpdatedAt: now}
	named := &Session{ID: "ses_a", Harness: HarnessClaude, Cwd: "/tmp", Mode: ModeAuto, Status: StatusIdle, Agent: &AgentProfile{Job: "j", Revision: "r"}, CreatedAt: now, UpdatedAt: now}
	item := &Item{ID: "itm_1", SessionID: worker.ID, TurnID: "trn_1", Ordinal: 1, Type: "assistant_message", Status: ItemCompleted, StartedAt: now, Body: json.RawMessage(`{"text":"Done! All 12 tests pass."}`)}
	if _, err := store.Commit(ctx, Write{Changes: []any{worker, named, item}}); err != nil {
		t.Fatal(err)
	}

	// Manual mark unread on worker sets Unread, bumps UnreadSeq, populates LastMessagePreview.
	if err := svc.MarkSessionUnread(ctx, worker.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Session(ctx, worker.ID)
	if !got.Unread || got.UnreadSeq != 1 || got.UnreadAt == nil || got.LastMessagePreview != "Done! All 12 tests pass." {
		t.Fatalf("worker after mark unread: %+v", got)
	}

	// Named agents stay ignored for unread tracking.
	if err := svc.MarkSessionUnread(ctx, named.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	gotNamed, _ := store.Session(ctx, named.ID)
	if gotNamed.Unread {
		t.Fatalf("named agent should not be marked unread")
	}

	// Bump UnreadSeq again, then verify a stale upToSeq=1 cannot clear seq=2.
	if err := svc.MarkSessionUnread(ctx, worker.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	stale := int64(1)
	if err := svc.MarkSessionUnread(ctx, worker.ID, false, &stale); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Session(ctx, worker.ID)
	if !got.Unread || got.UnreadSeq != 2 {
		t.Fatalf("stale upToSeq cleared unread: %+v", got)
	}

	// Matching upToSeq=2 clears it cleanly.
	cur := int64(2)
	if err := svc.MarkSessionUnread(ctx, worker.ID, false, &cur); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Session(ctx, worker.ID)
	if got.Unread || got.UnreadSeq != 2 || got.UnreadAt != nil {
		t.Fatalf("matching upToSeq failed to clear unread: %+v", got)
	}

	// Mark unread again, then mark ALL read (empty sessionId).
	if err := svc.MarkSessionUnread(ctx, worker.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkSessionUnread(ctx, "", false, nil); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Session(ctx, worker.ID)
	if got.Unread {
		t.Fatalf("mark all read did not clear worker")
	}
}
