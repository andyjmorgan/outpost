package session

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// What a fork carries over is bounded: the newest items up to the fork point, by count and by
// size. A longer conversation's fork starts further in; its agent still has all of it.
const (
	forkMaxItems = 2000
	forkMaxBytes = 16 << 20
)

func ended(status string) bool {
	return status == TurnCompleted || status == TurnInterrupted || status == TurnFailed
}

// planFork adds a new session to the write that continues src from the end of one of its turns:
// the same folder, agent, model, effort and mode, and a copy of the conversation up to there.
// The copy is rows in the same transaction as the session, so the fork exists whole or not at
// all. The agent's own conversation is forked when the new session's process is first opened
// (Adapter.Open), which the returned function does straight away; if the agent restarts before
// that, the first message does it.
func (s *Service) planFork(ctx context.Context, src *Session, w *Write, args json.RawMessage) ([]func(), error) {
	var a struct {
		SessionID  string `json:"sessionId"`
		FromItemID string `json:"fromItemId"`
		Title      string `json:"title"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, errf("invalid", "bad arguments")
	}
	adapter := s.adapter(src.Harness, src.Profile)
	if adapter == nil {
		return nil, errf("unavailable", "%q is not available on this machine", src.Harness)
	}
	caps := adapter.Capabilities()
	if caps.Fork == "" {
		return nil, errf("unavailable", "this agent cannot fork a conversation")
	}
	if src.NativeID == nil || *src.NativeID == "" {
		return nil, errf("conflict", "this conversation has not started yet")
	}
	turns, err := s.store.Turns(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	var at *Turn
	if a.FromItemID != "" {
		item, err := s.store.Item(ctx, a.FromItemID)
		if err != nil {
			return nil, err
		}
		if item == nil || item.SessionID != src.ID {
			return nil, errf("not_found", "no such message in this session")
		}
		if item.ParentItemID != nil {
			return nil, errf("invalid", "a sub-agent's conversation cannot be forked")
		}
		for _, t := range turns {
			if t.ID == item.TurnID {
				at = t
			}
		}
	} else {
		for _, t := range turns {
			if t.Status != TurnQueued {
				at = t
			}
		}
	}
	if at == nil {
		return nil, errf("conflict", "there is nothing to fork from yet")
	}
	if !ended(at.Status) {
		return nil, errf("conflict", "that turn has not finished")
	}
	latest := !isActive(src)
	for _, t := range turns {
		if t.Ordinal > at.Ordinal && t.Status != TurnQueued {
			latest = false
		}
	}
	nativeTurn := ""
	if caps.Fork == ForkTurn && at.NativeID != nil {
		nativeTurn = *at.NativeID
	}
	if nativeTurn == "" && !latest {
		// Without a turn to name, the agent forks its whole conversation, which is only this
		// point while nothing has been said since.
		return nil, errf("conflict", "this conversation can only be forked from its latest reply")
	}

	// The new session's lock is not taken: the caller holds the source's, and a fork the other
	// way round would take the two in the opposite order. Nothing can use the new id before it
	// exists, and the write makes it only if it still does not (Write.Creates), so a session
	// started under the same id meanwhile wins and this fork is refused.
	id := cmp.Or(a.SessionID, newID("ses"))
	if id == src.ID {
		return nil, errf("conflict", "that session already exists")
	}
	if existing, err := s.store.Session(ctx, id); err != nil {
		return nil, err
	} else if existing != nil {
		return nil, errf("conflict", "that session already exists")
	}

	now := time.Now().UTC()
	from := "Untitled session"
	if src.Title != nil && strings.TrimSpace(*src.Title) != "" {
		from = *src.Title
	}
	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = from + " (fork)"
	}
	fork := &Session{ID: id, Harness: src.Harness, Profile: src.Profile, Title: &title, TitleBy: "user", Cwd: src.Cwd, Git: src.Git, Model: src.Model, Effort: src.Effort,
		Mode: src.Mode, Plan: src.Plan, Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, External: caps.External, CreatedAt: now, UpdatedAt: now,
		ForkedFrom: &ForkedFrom{SessionID: src.ID, Title: from, ItemID: a.FromItemID, TurnID: at.ID, NativeID: *src.NativeID, NativeTurnID: nativeTurn},
		// The fork works in its source's folder, so it shares the worktree: whichever of them
		// is deleted last removes it (tidy.go).
		OwnedWorktree: src.OwnedWorktree}
	if latest && src.Repositories != nil {
		fork.Repositories = slices.Clone(src.Repositories)
	} else {
		s.seedRepositories(ctx, fork, "")
	}
	if latest {
		fork.PullRequests = slices.Clone(src.PullRequests)
		fork.ContextUsage = src.ContextUsage // the same conversation, so the same amount of it
	}

	// The newest items of the turns carried over, read backwards a page at a time.
	carried := map[string]*Turn{}
	for _, t := range turns {
		if t.Ordinal <= at.Ordinal && t.Status != TurnQueued {
			carried[t.ID] = t
		}
	}
	var items []*Item
	requests := map[string]*Request{} // by the card's item id; a request is counted with its card
	size, before := 0, 0
read:
	for {
		page, err := s.store.Items(ctx, src.ID, before, 500)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		for i := len(page) - 1; i >= 0; i-- {
			if carried[page[i].TurnID] == nil {
				continue // said after the fork point, or waiting behind it
			}
			req, err := s.itemRequest(ctx, page[i])
			if err != nil {
				return nil, err
			}
			if size += len(page[i].Body) + requestSize(req); len(items) >= forkMaxItems || (size > forkMaxBytes && len(items) > 0) {
				break read
			}
			items = append(items, page[i])
			if req != nil {
				requests[page[i].ID] = req
			}
		}
		before = page[0].Ordinal
	}

	// Everything gets an id of its own, so the two sessions share nothing from here on. Native
	// ids are not carried: what the fork's agent reports next is new, never an update to a copy.
	turnIDs, itemIDs := map[string]string{at.ID: newID("trn")}, map[string]string{}
	for _, item := range items {
		if turnIDs[item.TurnID] == "" {
			turnIDs[item.TurnID] = newID("trn")
		}
		itemIDs[item.ID] = newID("itm")
	}
	for _, t := range turns {
		if turnIDs[t.ID] == "" {
			continue
		}
		c := *t
		c.ID, c.SessionID, c.NativeID, c.ContinuationOf = turnIDs[t.ID], id, nil, nil
		if t.ContinuationOf != nil && turnIDs[*t.ContinuationOf] != "" {
			c.ContinuationOf = ptr(turnIDs[*t.ContinuationOf])
		}
		w.Copies = append(w.Copies, &c)
	}
	seenDirs := make(map[string]bool)
	for i := len(items) - 1; i >= 0; i-- {
		c := *items[i]
		if !latest {
			fork.recordPullCommand(&c)
		}
		if !latest || src.Repositories == nil {
			s.recordEdits(ctx, fork, &c, seenDirs)
		}
		c.ID, c.SessionID, c.TurnID, c.NativeID, c.ParentItemID = itemIDs[c.ID], id, turnIDs[c.TurnID], nil, nil
		if p := items[i].ParentItemID; p != nil && itemIDs[*p] != "" {
			c.ParentItemID = ptr(itemIDs[*p])
		}
		if !terminal(c.Status) {
			// Still open in the source (a sub-agent in the background); nothing here is running.
			c.Status, c.EndedAt = ItemInterrupted, &now
		}
		if c.Type == "request" {
			if req := requests[items[i].ID]; req != nil {
				r := *req
				r.ID, r.SessionID, r.TurnID, r.ItemID, r.NativeID = newID("req"), id, c.TurnID, c.ID, ""
				if r.Status == RequestPending {
					r.Status, r.Answer, r.Resolution = RequestCancelled, AnswerNone, &Resolution{By: "host", At: now}
				}
				c.Body = body(map[string]string{"requestId": r.ID})
				w.Copies = append(w.Copies, &r)
			}
		}
		w.Copies = append(w.Copies, &c)
	}
	w.Creates = append(w.Creates, id)
	w.Changes = append(w.Changes, fork)

	nl := s.session(id)
	open := func() {
		if s.closing.Load() {
			return
		}
		nl.mu.Lock()
		_, err := s.runtime(context.Background(), nl, id, "")
		nl.mu.Unlock()
		if err != nil {
			s.Logf("session %s: forking the conversation: %v", id, err)
		}
	}
	// On the fork's own lane, so starting its process never holds up the source.
	return []func(){func() { nl.effects.push(open) }}, nil
}

// noteDrift is called once a fork's process is open, before its native conversation is known.
// A fork that names no turn takes the source's whole conversation as it is at that moment; if
// the source has carried on since the fork was recorded, the fork says so. The caller holds l.mu.
func (s *Service) noteDrift(ctx context.Context, l *live, sess *Session) error {
	f := sess.ForkedFrom
	if f == nil || sess.NativeID != nil || f.NativeTurnID != "" || f.Inexact {
		return nil
	}
	turns, err := s.store.Turns(ctx, f.SessionID)
	if err != nil {
		return err
	}
	at, moved := -1, false
	for _, t := range turns {
		if t.ID == f.TurnID {
			at = t.Ordinal
		}
	}
	for _, t := range turns {
		moved = moved || (at >= 0 && t.Ordinal > at && t.Status != TurnQueued)
	}
	if !moved {
		return nil
	}
	if err := l.load(ctx, s.store, sess.ID); err != nil {
		return err
	}
	own, err := s.store.Turns(ctx, sess.ID)
	if err != nil || len(own) == 0 {
		return err
	}
	now := time.Now().UTC()
	l.itemOrd++
	f.Inexact = true
	notice := &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: own[len(own)-1].ID, Ordinal: l.itemOrd, Type: "notice", Status: ItemCompleted,
		StartedAt: now, EndedAt: &now, Body: body(map[string]string{"tone": "muted",
			"text": "The original conversation carried on before this fork was first used, so the agent also remembers what was said there since."})}
	_, err = s.commit(ctx, Write{Changes: []any{notice, touch(sess)}})
	return err
}
