package session

import (
	"context"
	"encoding/json"
	"sort"
)

// Snapshot is a session as it stands at Seq.
type Snapshot struct {
	Seq      int64      `json:"seq"`
	Session  *Session   `json:"session"`
	Turns    []*Turn    `json:"turns"`
	Items    []*Item    `json:"items"`
	Requests []*Request `json:"requests"`
	HasMore  bool       `json:"hasMore"`
}

// A session is always opened at its newest end and read backwards. Nothing here grows with the
// length of a session: a snapshot and a page are bounded by count and by size, and carry only
// the turns and requests their items refer to.
const (
	replayMaxEvents = 128
	replayMaxBytes  = 1 << 20
	windowItems     = 200
	windowBytes     = 1 << 20
	// MaxItemBody is the most an item's body may hold. An adapter keeps the tail of a long
	// command output and says it was cut; the service refuses to store more than this.
	MaxItemBody = 256 << 10
)

// window returns the newest items below before that fit the count and size limits, oldest
// first, with the turns and requests they refer to. more reports that older items exist.
func (s *Service) window(ctx context.Context, sess *Session, before, limit int) (items []*Item, turns []*Turn, requests []*Request, more bool, err error) {
	if limit <= 0 || limit > windowItems {
		limit = windowItems
	}
	all, err := s.store.Items(ctx, sess.ID, before, limit+1)
	if err != nil {
		return nil, nil, nil, false, err
	}
	// Keep from the newest end until the size limit; the newest item is always kept. A request
	// card's request travels with it, so it counts too: its detail can be far larger than the
	// card.
	size, start := 0, len(all)
	var kept []*Request // newest first
	for i := len(all) - 1; i >= 0; i-- {
		size += len(all[i].Body) + 256
		r, err := s.itemRequest(ctx, all[i])
		if err != nil {
			return nil, nil, nil, false, err
		}
		size += requestSize(r)
		if start < len(all) && (size > windowBytes || len(all)-i > limit) {
			break
		}
		start = i
		if r != nil {
			kept = append(kept, r)
		}
	}
	items, more = all[start:], start > 0
	for i := len(kept) - 1; i >= 0; i-- {
		requests = append(requests, kept[i])
	}
	turnIDs := map[string]bool{}
	for _, item := range items {
		turnIDs[item.TurnID] = true
	}
	if before <= 0 {
		// The newest window also needs what is live now, shown or not: the running turn,
		// anything queued behind it, and whatever is waiting on the user.
		if sess.ActiveTurnID != nil {
			turnIDs[*sess.ActiveTurnID] = true
		}
		pending, err := s.store.Requests(ctx, sess.ID, true)
		if err != nil {
			return nil, nil, nil, false, err
		}
		for _, p := range pending {
			found := false
			for _, r := range requests {
				found = found || r.ID == p.ID
			}
			if !found {
				requests = append(requests, p)
			}
		}
		queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
		if err != nil {
			return nil, nil, nil, false, err
		}
		for _, t := range queued {
			turnIDs[t.ID] = true
		}
	}
	for id := range turnIDs {
		t, err := s.store.Turn(ctx, id)
		if err != nil {
			return nil, nil, nil, false, err
		}
		if t != nil {
			turns = append(turns, t)
		}
	}
	sort.Slice(turns, func(i, j int) bool { return turns[i].Ordinal < turns[j].Ordinal })
	// A session with nothing in it yet (no prompt, or a worktree still being prepared) still
	// sends empty lists: clients read these as arrays, never null.
	if items == nil {
		items = []*Item{}
	}
	if turns == nil {
		turns = []*Turn{}
	}
	if requests == nil {
		requests = []*Request{}
	}
	return items, turns, requests, more, nil
}

// itemRequest returns the request a request card is for, or nil for any other item.
func (s *Service) itemRequest(ctx context.Context, item *Item) (*Request, error) {
	if item.Type != "request" {
		return nil, nil
	}
	var b struct {
		RequestID string `json:"requestId"`
	}
	_ = json.Unmarshal(item.Body, &b)
	return s.store.Request(ctx, b.RequestID)
}

// requestSize is roughly what a request adds to a message that carries it.
func requestSize(r *Request) int {
	if r == nil {
		return 0
	}
	n := 256 + len(r.Title) + len(r.Detail)
	for _, q := range r.Questions {
		n += len(q.Text) + len(q.Header) + 64
		for _, o := range q.Options {
			n += len(o.Label) + len(o.Description) + 32
		}
		for _, d := range q.Default {
			n += len(d) + 4
		}
	}
	for _, o := range r.Options {
		n += len(o.Label) + len(o.Warning) + 32
	}
	if res := r.Resolution; res != nil {
		n += len(res.Feedback)
		for k, v := range res.Answers {
			n += len(k)
			for _, a := range v {
				n += len(a) + 4
			}
		}
	}
	return n
}

// Subscribe follows one session. It returns either the events since after (when that gap is
// small and still in the log) or a snapshot, plus a subscriber that carries on from there. The
// subscriber is registered before anything is read, so nothing is missed; a client drops any
// event at or below the sequence it already has.
func (s *Service) Subscribe(ctx context.Context, sessionID string, after int64) (*Subscriber, *Snapshot, []Event, error) {
	sub := s.hub.Subscribe(func(e Event) bool { return e.SessionID == sessionID })
	s.lane.Lock()
	defer s.lane.Unlock()
	fail := func(err error) (*Subscriber, *Snapshot, []Event, error) {
		sub.Close()
		return nil, nil, nil, err
	}
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return fail(err)
	}
	if sess == nil {
		return fail(errf("not_found", "no such session"))
	}
	head, err := s.store.Head(ctx)
	if err != nil {
		return fail(err)
	}
	tail, err := s.store.Tail(ctx)
	if err != nil {
		return fail(err)
	}
	replay := after > 0 && after <= head && (tail == 0 || after >= tail-1)
	if replay && sess.ForkedFrom != nil {
		// A fork's history was copied in without events, so a cursor from before the fork
		// existed cannot be caught up by replaying.
		if replay, err = s.store.SessionEventThrough(ctx, sessionID, after); err != nil {
			return fail(err)
		}
	}
	if replay {
		events, err := s.store.EventsAfter(ctx, sessionID, after, replayMaxEvents+1)
		if err != nil {
			return fail(err)
		}
		size := 0
		for _, e := range events {
			size += len(e.Entity)
		}
		if len(events) <= replayMaxEvents && size <= replayMaxBytes {
			return sub, nil, events, nil
		}
	}
	snap := &Snapshot{Seq: head, Session: sess}
	if snap.Items, snap.Turns, snap.Requests, snap.HasMore, err = s.window(ctx, sess, 0, 0); err != nil {
		return fail(err)
	}
	return sub, snap, nil, nil
}

// Watch follows the list of sessions: the rows as they stand, then every change to one.
func (s *Service) Watch(ctx context.Context) (*Subscriber, int64, []*Session, error) {
	sub := s.hub.Subscribe(func(e Event) bool {
		return e.Type == EventSessionUpdated || e.Type == EventSessionRemoved || e.Type == EventSessionTagsChanged
	})
	s.lane.Lock()
	defer s.lane.Unlock()
	head, err := s.store.Head(ctx)
	if err == nil {
		var sessions []*Session
		if sessions, err = s.store.Sessions(ctx); err == nil {
			return sub, head, sessions, nil
		}
	}
	sub.Close()
	return nil, 0, nil, err
}

// Page is a window of older items: the ones with an ordinal below before, with their turns
// and requests. Scrolling up asks for one page at a time.
type Page struct {
	Items    []*Item    `json:"items"`
	Turns    []*Turn    `json:"turns"`
	Requests []*Request `json:"requests"`
	HasMore  bool       `json:"hasMore"`
}

func (s *Service) Page(ctx context.Context, sessionID string, before, limit int) (*Page, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errf("not_found", "no such session")
	}
	if before <= 0 {
		return nil, errf("invalid", "a page needs the ordinal to read before")
	}
	p := &Page{}
	p.Items, p.Turns, p.Requests, p.HasMore, err = s.window(ctx, sess, before, limit)
	return p, err
}
