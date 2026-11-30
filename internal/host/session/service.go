package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Error is a command or query refused, with a code a client can act on.
type Error struct {
	Code    string // invalid | not_found | conflict | unavailable
	Message string
	// Resolution is set on a conflict over a request someone else already answered.
	Resolution *Resolution
}

func (e *Error) Error() string { return e.Message }

func errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Service owns sessions: it decides commands, records them, drives the harness adapters and
// turns what they report into events.
type Service struct {
	store    *Store
	hub      *Hub
	adapters map[string]Adapter
	Logf     func(format string, args ...any)

	// lane serialises commit-then-publish, so subscribers see events in commit order.
	lane sync.Mutex

	mu   sync.Mutex
	live map[string]*live

	// closing is set when the agent is shutting down. What its processes report as they are
	// killed is not recorded, so the turns they were in are still marked running for Recover.
	closing atomic.Bool
}

// live is what the service holds in memory for one session.
type live struct {
	mu      sync.Mutex // one decision at a time per session
	rt      Runtime
	loaded  bool
	turnOrd int
	itemOrd int
	keys    map[string]string // harness item key -> item id
	effort  string            // the reasoning effort the open runtime was started with
	effects chan func()       // carried out one at a time, in order
}

// New returns a service over store. Call Recover before serving clients.
func New(store *Store, adapters ...Adapter) *Service {
	s := &Service{store: store, hub: newHub(), adapters: map[string]Adapter{}, live: map[string]*live{}, Logf: func(string, ...any) {}}
	for _, a := range adapters {
		s.adapters[a.Harness()] = a
	}
	return s
}

func (s *Service) session(id string) *live {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[id]
	if l == nil {
		l = &live{keys: map[string]string{}, effects: make(chan func(), 256)}
		s.live[id] = l
		go func() {
			for f := range l.effects {
				f()
			}
		}()
	}
	return l
}

func (s *Service) commit(ctx context.Context, w Write) (int64, error) {
	s.lane.Lock()
	defer s.lane.Unlock()
	events, err := s.store.Commit(ctx, w)
	if err != nil {
		return 0, err
	}
	s.hub.Publish(events)
	if len(events) > 0 {
		return events[len(events)-1].Seq, nil
	}
	return s.store.Head(ctx)
}

func (l *live) load(ctx context.Context, store *Store, sessionID string) error {
	if l.loaded {
		return nil
	}
	t, i, err := store.MaxOrdinals(ctx, sessionID)
	if err != nil {
		return err
	}
	l.turnOrd, l.itemOrd, l.loaded = t, i, true
	return nil
}

func body(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// ---- commands ----

// Execute carries out a command. The same command id again returns the first result and does
// nothing, so a client can safely retry after a dropped connection.
func (s *Service) Execute(ctx context.Context, cmd Command) (int64, error) {
	if cmd.ID == "" || cmd.Op == "" {
		return 0, errf("invalid", "a command needs an id and an op")
	}
	if r, err := s.store.GetReceipt(ctx, cmd.ID); err != nil {
		return 0, err
	} else if r != nil {
		if cmd.SessionID != "" && r.SessionID != cmd.SessionID {
			return 0, errf("conflict", "this command id was already used for another session")
		}
		return r.ResultSeq, nil
	}
	if cmd.Op == "session.start" {
		return s.start(ctx, cmd)
	}
	if cmd.SessionID == "" {
		return 0, errf("invalid", "%s needs a session", cmd.Op)
	}
	l := s.session(cmd.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, cmd.SessionID)
	if err != nil {
		return 0, err
	}
	if sess == nil {
		return 0, errf("not_found", "no such session")
	}
	if err := l.load(ctx, s.store, sess.ID); err != nil {
		return 0, err
	}
	w := Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: sess.ID, Op: cmd.Op}}
	var after []func()
	switch cmd.Op {
	case "turn.send":
		var a struct {
			MessageID string   `json:"messageId"`
			Text      string   `json:"text"`
			Images    []string `json:"images"`
			Delivery  string   `json:"delivery"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if strings.TrimSpace(a.Text) == "" && len(a.Images) == 0 {
			return 0, errf("invalid", "a message needs text or an image")
		}
		after, err = s.planSend(ctx, l, sess, &w, TurnInput{MessageID: a.MessageID, Text: a.Text, Images: a.Images}, a.Delivery)
	case "turn.interrupt":
		if sess.ActiveTurnID == nil || l.rt == nil {
			return 0, errf("conflict", "nothing is running in this session")
		}
		rt := l.rt
		after = append(after, s.effect(&w, sess.ID, "turn.interrupt", func() error { return rt.Interrupt() }))
	case "request.answer":
		after, err = s.planAnswer(ctx, l, sess, &w, cmd.Args)
	case "task.stop":
		var a struct {
			TaskID string `json:"taskId"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if l.rt == nil {
			return 0, errf("conflict", "this session has no running process")
		}
		rt := l.rt
		after = append(after, s.effect(&w, sess.ID, "task.stop", func() error { return rt.StopTask(a.TaskID) }))
	case "session.rename":
		var a struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if a.Title = strings.TrimSpace(a.Title); a.Title == "" {
			return 0, errf("invalid", "a title cannot be empty")
		}
		sess.Title, sess.TitleBy = &a.Title, "user"
		w.Changes = append(w.Changes, touch(sess))
	case "session.configure":
		var a struct {
			Mode   *string `json:"mode"`
			Plan   *bool   `json:"plan"`
			Model  *string `json:"model"`
			Effort *string `json:"effort"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if a.Mode != nil {
			if !validMode(*a.Mode) {
				return 0, errf("invalid", "unknown permission mode %q", *a.Mode)
			}
			sess.Mode = *a.Mode
		}
		if a.Plan != nil {
			sess.Plan = *a.Plan
		}
		if a.Model != nil {
			sess.Model = a.Model
		}
		if a.Effort != nil {
			sess.Effort = a.Effort
		}
		w.Changes = append(w.Changes, touch(sess))
		if rt := l.rt; rt != nil {
			cfg := Config{Mode: sess.Mode, Plan: sess.Plan, Model: sess.Model, Effort: sess.Effort}
			after = append(after, s.effect(&w, sess.ID, "session.configure", func() error { return rt.Configure(cfg) }))
		}
	case "session.archive":
		var a struct {
			Archived *bool `json:"archived"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if a.Archived != nil && !*a.Archived {
			sess.ArchivedAt = nil
		} else {
			sess.ArchivedAt = ptr(time.Now().UTC())
		}
		w.Changes = append(w.Changes, touch(sess))
	case "session.delete":
		if rt := l.rt; rt != nil {
			l.rt = nil
			after = append(after, func() { _ = rt.Close() })
		}
		w.Changes = append(w.Changes, Removed{SessionID: sess.ID})
	default:
		return 0, errf("invalid", "unknown command %q", cmd.Op)
	}
	if err != nil {
		return 0, err
	}
	seq, err := s.commit(ctx, w)
	if err != nil {
		return 0, err
	}
	for _, f := range after {
		l.effects <- f
	}
	return seq, nil
}

func validMode(m string) bool {
	return m == ModeAsk || m == ModeAcceptEdits || m == ModeAuto || m == ModeFullAccess
}

func touch(sess *Session) *Session {
	sess.UpdatedAt = time.Now().UTC()
	return sess
}

func (s *Service) start(ctx context.Context, cmd Command) (int64, error) {
	var a struct {
		SessionID string   `json:"sessionId"`
		Harness   string   `json:"harness"`
		Cwd       string   `json:"cwd"`
		Mode      string   `json:"mode"`
		Plan      bool     `json:"plan"`
		Model     *string  `json:"model"`
		Effort    *string  `json:"effort"`
		Title     *string  `json:"title"`
		Git       *Git     `json:"git"`
		Prompt    string   `json:"prompt"`
		MessageID string   `json:"messageId"`
		Images    []string `json:"images"`
	}
	if err := json.Unmarshal(cmd.Args, &a); err != nil {
		return 0, errf("invalid", "bad arguments")
	}
	adapter := s.adapters[a.Harness]
	if adapter == nil {
		return 0, errf("unavailable", "%q is not available on this machine", a.Harness)
	}
	if !strings.HasPrefix(a.Cwd, "/") {
		return 0, errf("invalid", "a session needs an absolute folder")
	}
	if a.Mode == "" {
		a.Mode = ModeFullAccess
	}
	if !validMode(a.Mode) {
		return 0, errf("invalid", "unknown permission mode %q", a.Mode)
	}
	if a.SessionID == "" {
		a.SessionID = pick(cmd.SessionID, newID("ses"))
	}
	l := s.session(a.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, err := s.store.Session(ctx, a.SessionID); err != nil {
		return 0, err
	} else if existing != nil {
		return 0, errf("conflict", "that session already exists")
	}
	l.loaded = true
	now := time.Now().UTC()
	sess := &Session{ID: a.SessionID, Harness: a.Harness, Title: a.Title, Cwd: a.Cwd, Git: a.Git, Model: a.Model, Effort: a.Effort,
		Mode: a.Mode, Plan: a.Plan, Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, External: adapter.Capabilities().External,
		CreatedAt: now, UpdatedAt: now}
	if sess.Title != nil && strings.TrimSpace(*sess.Title) != "" {
		sess.TitleBy = "user" // named when it was started
	} else {
		sess.Title = nil
	}
	w := Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: sess.ID, Op: cmd.Op}, Changes: []any{sess}}
	var after []func()
	if strings.TrimSpace(a.Prompt) != "" || len(a.Images) > 0 {
		var err error
		w.Changes = nil // planSend writes the session with its turn
		if after, err = s.planSend(ctx, l, sess, &w, TurnInput{MessageID: a.MessageID, Text: a.Prompt, Images: a.Images}, ""); err != nil {
			return 0, err
		}
	}
	seq, err := s.commit(ctx, w)
	if err != nil {
		return 0, err
	}
	for _, f := range after {
		l.effects <- f
	}
	return seq, nil
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// effect records a process-bound side effect in the write and returns the function that
// carries it out after the commit.
func (s *Service) effect(w *Write, sessionID, kind string, run func() error) func() {
	id := newID("eff")
	w.Effects = append(w.Effects, Effect{ID: id, SessionID: sessionID, Kind: kind, ProcessBound: true, Payload: json.RawMessage(`{}`)})
	return func() {
		status := "done"
		if err := run(); err != nil {
			status = "failed"
			s.Logf("session %s: %s failed: %v", sessionID, kind, err)
		}
		_ = s.store.FinishEffect(context.Background(), id, status)
	}
}

func isActive(status string) bool {
	return status == StatusStarting || status == StatusRunning || status == StatusWaiting
}

// planSend adds a user message to the write: as a steer into the running turn, as a queued
// turn behind it, or as a new turn.
func (s *Service) planSend(ctx context.Context, l *live, sess *Session, w *Write, in TurnInput, delivery string) ([]func(), error) {
	now := time.Now().UTC()
	// Until something better comes along, a session is called by the first thing asked of it.
	if sess.Title == nil {
		if title := clipTitle(in.Text); title != "" {
			sess.Title, sess.TitleBy = &title, "prompt"
		}
	}
	if in.MessageID == "" {
		in.MessageID = newID("itm")
	}
	if dup, err := s.store.Item(ctx, in.MessageID); err != nil {
		return nil, err
	} else if dup != nil {
		return nil, errf("conflict", "that message id is already in use")
	}
	message := func(turnID, intent string) *Item {
		l.itemOrd++
		return &Item{ID: in.MessageID, SessionID: sess.ID, TurnID: turnID, Ordinal: l.itemOrd, Type: "user_message", Status: ItemCompleted,
			StartedAt: now, EndedAt: &now, Body: body(map[string]any{"text": in.Text, "images": orEmpty(in.Images), "intent": intent})}
	}
	if isActive(sess.Status) && sess.ActiveTurnID != nil {
		caps := s.adapters[sess.Harness].Capabilities()
		if caps.Steer && delivery != "queue" && sess.Status == StatusRunning && l.rt != nil {
			rt := l.rt
			w.Changes = append(w.Changes, message(*sess.ActiveTurnID, "steer"), touch(sess))
			return []func(){s.effect(w, sess.ID, "turn.steer", func() error { return rt.Steer(in) })}, nil
		}
		// Behind the running turn: started when that one ends.
		l.turnOrd++
		turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnQueued, Trigger: "user", StartedAt: now}
		w.Changes = append(w.Changes, turn, message(turn.ID, "queued"), touch(sess))
		return nil, nil
	}
	l.turnOrd++
	turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnStarting, Trigger: "user", StartedAt: now}
	sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
	w.Changes = append(w.Changes, turn, message(turn.ID, "start"), touch(sess))
	return []func(){s.startTurn(w, sess.ID, turn.ID, in)}, nil
}

// clipTitle is the first line of some text, short enough to be a title.
func clipTitle(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			if r := []rune(line); len(r) > 80 {
				return strings.TrimSpace(string(r[:79])) + "…"
			}
			return line
		}
	}
	return ""
}

func orEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// startTurn is the effect that opens the harness if needed and hands it the prompt.
func (s *Service) startTurn(w *Write, sessionID, turnID string, in TurnInput) func() {
	return s.effect(w, sessionID, "turn.start", func() error {
		ctx := context.Background()
		l := s.session(sessionID)
		l.mu.Lock()
		rt, err := s.runtime(ctx, l, sessionID)
		l.mu.Unlock()
		if err == nil {
			err = rt.StartTurn(in)
		}
		if err != nil {
			s.failTurn(ctx, sessionID, turnID, &Failure{Class: "transport", Message: err.Error()})
		}
		return err
	})
}

// runtime returns the session's open runtime, opening it on first use. The caller holds l.mu.
func (s *Service) runtime(ctx context.Context, l *live, sessionID string) (Runtime, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errf("not_found", "no such session")
	}
	adapter := s.adapters[sess.Harness]
	if adapter == nil {
		return nil, errf("unavailable", "%q is not available on this machine", sess.Harness)
	}
	effort := ""
	if sess.Effort != nil {
		effort = *sess.Effort
	}
	if l.rt != nil {
		if !adapter.Capabilities().EffortAtStart || l.effort == effort {
			return l.rt, nil
		}
		// The effort was changed since this process started and it cannot take the change, so
		// it is replaced. The conversation is resumed by the new one; nothing the old one says
		// from here on is listened to.
		old := l.rt
		l.rt = nil
		go func() { _ = old.Close() }()
	}
	rt, err := adapter.Open(ctx, *sess)
	if err != nil {
		return nil, err
	}
	l.rt, l.effort = rt, effort
	go s.ingest(sessionID, rt)
	return rt, nil
}

func (s *Service) planAnswer(ctx context.Context, l *live, sess *Session, w *Write, args json.RawMessage) ([]func(), error) {
	var a struct {
		RequestID string              `json:"requestId"`
		Decision  string              `json:"decision"`
		Answers   map[string][]string `json:"answers"`
		Feedback  string              `json:"feedback"`
	}
	_ = json.Unmarshal(args, &a)
	req, err := s.store.Request(ctx, a.RequestID)
	if err != nil {
		return nil, err
	}
	if req == nil || req.SessionID != sess.ID {
		return nil, errf("not_found", "no such request")
	}
	if req.Status != RequestPending {
		// First answer wins. The loser is told what was decided.
		return nil, &Error{Code: "conflict", Message: "this request has already been " + req.Status, Resolution: req.Resolution}
	}
	if req.Answer == AnswerNone {
		return nil, errf("conflict", "this request can no longer be answered")
	}
	if len(req.Options) > 0 && a.Decision != "" {
		ok := false
		for _, o := range req.Options {
			ok = ok || o.Decision == a.Decision
		}
		if !ok {
			return nil, errf("invalid", "%q is not one of this request's options", a.Decision)
		}
	}
	now := time.Now().UTC()
	req.Status = RequestResolved
	req.Resolution = &Resolution{Decision: a.Decision, Answers: a.Answers, Feedback: a.Feedback, By: "user", At: now}
	w.Changes = append(w.Changes, req)
	if item, err := s.store.Item(ctx, req.ItemID); err != nil {
		return nil, err
	} else if item != nil {
		item.Status, item.EndedAt = ItemCompleted, &now
		if a.Decision == "decline" || a.Decision == "cancel" {
			item.Status = ItemDeclined
		}
		w.Changes = append(w.Changes, item)
	}
	if req.Answer == AnswerMessage {
		// The process that asked is gone: the answer goes in as an ordinary message.
		sess.PendingRequest = nil
		var parts []string
		for _, q := range req.Questions {
			if v := a.Answers[q.ID]; len(v) > 0 {
				parts = append(parts, q.Text+" "+strings.Join(v, ", "))
			}
		}
		if a.Feedback != "" {
			parts = append(parts, a.Feedback)
		}
		return s.planSend(ctx, l, sess, w, TurnInput{Text: strings.Join(parts, "\n")}, "")
	}
	if l.rt == nil {
		return nil, errf("conflict", "the process that asked is no longer running")
	}
	if err := s.afterRequest(ctx, sess, req.ID, w); err != nil {
		return nil, err
	}
	rt, native := l.rt, req.NativeID
	return []func(){s.effect(w, sess.ID, "request.answer", func() error {
		return rt.Answer(native, Answer{Decision: a.Decision, Answers: a.Answers, Feedback: a.Feedback})
	})}, nil
}

// afterRequest updates the session and its turn once request id is no longer pending: the next
// pending request takes its place, or the session goes back to running.
func (s *Service) afterRequest(ctx context.Context, sess *Session, id string, w *Write) error {
	pending, err := s.store.Requests(ctx, sess.ID, true)
	if err != nil {
		return err
	}
	sess.PendingRequest = nil
	for _, p := range pending {
		if p.ID != id {
			sess.PendingRequest = &PendingRef{ID: p.ID, Kind: p.Kind, CreatedAt: p.CreatedAt}
			break
		}
	}
	if sess.PendingRequest == nil && sess.Status == StatusWaiting {
		sess.Status = StatusRunning
		if sess.ActiveTurnID != nil {
			if turn, err := s.store.Turn(ctx, *sess.ActiveTurnID); err != nil {
				return err
			} else if turn != nil && turn.Status == TurnWaiting {
				turn.Status = TurnRunning
				w.Changes = append(w.Changes, turn)
			}
		}
	}
	w.Changes = append(w.Changes, touch(sess))
	return nil
}

// ---- what the harness reports ----

func (s *Service) ingest(sessionID string, rt Runtime) {
	exited := false
	for ev := range rt.Events() {
		if ev.Kind == EventExit {
			exited = true
		}
		if err := s.apply(context.Background(), sessionID, rt, ev); err != nil {
			s.Logf("session %s: applying %s: %v", sessionID, ev.Kind, err)
		}
	}
	if !exited {
		_ = s.apply(context.Background(), sessionID, rt, AdapterEvent{Kind: EventExit, Status: TurnInterrupted})
	}
}

func terminal(status string) bool {
	return status == ItemCompleted || status == ItemFailed || status == ItemInterrupted || status == ItemDeclined
}

func (s *Service) apply(ctx context.Context, sessionID string, rt Runtime, ev AdapterEvent) error {
	if s.closing.Load() {
		return nil
	}
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rt != rt {
		return nil // a runtime that has been replaced or closed
	}
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil {
		return err
	}
	if err := l.load(ctx, s.store, sessionID); err != nil {
		return err
	}
	now := time.Now().UTC()
	var w Write
	var after []func()

	// activeTurn returns the running turn, starting one when the harness began working by
	// itself (a background task finished and it picked the conversation up again).
	activeTurn := func() (*Turn, error) {
		if sess.ActiveTurnID != nil {
			return s.store.Turn(ctx, *sess.ActiveTurnID)
		}
		l.turnOrd++
		turn := &Turn{ID: newID("trn"), SessionID: sessionID, Ordinal: l.turnOrd, Status: TurnRunning, Trigger: "background", StartedAt: now}
		sess.ActiveTurnID, sess.Status, sess.LastError = &turn.ID, StatusRunning, nil
		w.Changes = append(w.Changes, turn)
		return turn, nil
	}

	switch ev.Kind {
	case EventMeta:
		if ev.NativeSessionID != nil {
			sess.NativeID = ev.NativeSessionID
		}
		// The agent's own name for the conversation replaces the one taken from the first
		// prompt. A name a person chose is never replaced (one from before titles had a source
		// counts as theirs).
		if ev.Title != nil && strings.TrimSpace(*ev.Title) != "" && sess.TitleBy != "user" && (sess.TitleBy != "" || sess.Title == nil) {
			sess.Title, sess.TitleBy = ptr(clipTitle(*ev.Title)), "harness"
		}
		if ev.Model != nil {
			sess.Model = ev.Model
		}
		if ev.ContextUsage != nil {
			sess.ContextUsage = ev.ContextUsage
		}
		w.Changes = append(w.Changes, touch(sess))

	case EventTurnStarted:
		turn, err := activeTurn()
		if err != nil || turn == nil {
			return err
		}
		if turn.Status == TurnStarting {
			turn.Status = TurnRunning
			w.Changes = append(w.Changes, turn)
		}
		if sess.Status == StatusStarting {
			sess.Status = StatusRunning
		}
		w.Changes = append(w.Changes, touch(sess))

	case EventItem:
		u := ev.Item
		if u == nil || u.Key == "" {
			return nil
		}
		item, err := s.itemByKey(ctx, l, sessionID, u.Key)
		if err != nil {
			return err
		}
		if item == nil {
			turn, err := activeTurn()
			if err != nil || turn == nil {
				return err
			}
			l.itemOrd++
			item = &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turn.ID, Ordinal: l.itemOrd, StartedAt: now, NativeID: &u.Key}
			l.keys[u.Key] = item.ID
			if u.ParentKey != "" {
				if parent, err := s.itemByKey(ctx, l, sessionID, u.ParentKey); err != nil {
					return err
				} else if parent != nil {
					item.ParentItemID = &parent.ID
				}
			}
			if sess.Status == StatusStarting {
				sess.Status = StatusRunning
			}
			w.Changes = append(w.Changes, touch(sess))
		}
		item.Type, item.Status, item.Body = u.Type, pick(u.Status, ItemRunning), u.Body
		if len(item.Body) == 0 {
			item.Body = json.RawMessage(`{}`)
		}
		if len(item.Body) > MaxItemBody {
			// An adapter is meant to cut long output itself. If one does not, the session
			// carries on and says so, and the record stays small.
			s.Logf("session %s: a %s item of %d bytes was dropped to a notice", sessionID, u.Type, len(item.Body))
			item.Body = body(map[string]any{"omitted": true, "bytes": len(u.Body)})
		}
		if terminal(item.Status) && item.EndedAt == nil {
			item.EndedAt = &now
		}
		w.Changes = append(w.Changes, item)

	case EventRequestOpened:
		r := ev.Request
		if r == nil || r.Key == "" {
			return nil
		}
		turn, err := activeTurn()
		if err != nil || turn == nil {
			return err
		}
		l.itemOrd++
		req := &Request{ID: newID("req"), SessionID: sessionID, TurnID: turn.ID, NativeID: r.Key, Kind: r.Kind, Status: RequestPending, Title: r.Title,
			Detail: r.Detail, Options: r.Options, Questions: r.Questions, Answer: pick(r.Answer, AnswerLive), CreatedAt: now}
		if len(req.Detail) == 0 {
			req.Detail = json.RawMessage(`{}`)
		}
		if req.Options == nil {
			req.Options = []Option{}
		}
		if req.Questions == nil {
			req.Questions = []Question{}
		}
		item := &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turn.ID, Ordinal: l.itemOrd, Type: "request", Status: ItemWaiting,
			StartedAt: now, Body: body(map[string]string{"requestId": req.ID})}
		req.ItemID = item.ID
		turn.Status, sess.Status = TurnWaiting, StatusWaiting
		if sess.PendingRequest == nil {
			sess.PendingRequest = &PendingRef{ID: req.ID, Kind: req.Kind, CreatedAt: now}
		}
		w.Changes = append(w.Changes, req, item, turn, touch(sess))

	case EventRequestClosed:
		req, err := s.store.RequestByNative(ctx, sessionID, ev.RequestKey)
		if err != nil || req == nil || req.Status != RequestPending {
			return err
		}
		req.Status = pick(ev.Outcome, RequestCancelled)
		req.Resolution = &Resolution{By: "harness", At: now}
		w.Changes = append(w.Changes, req)
		if item, err := s.store.Item(ctx, req.ItemID); err != nil {
			return err
		} else if item != nil {
			item.Status, item.EndedAt = ItemInterrupted, &now
			w.Changes = append(w.Changes, item)
		}
		if err := s.afterRequest(ctx, sess, req.ID, &w); err != nil {
			return err
		}

	case EventTasks:
		sess.BackgroundTasks = ev.Tasks
		if sess.BackgroundTasks == nil {
			sess.BackgroundTasks = []BackgroundTask{}
		}
		w.Changes = append(w.Changes, touch(sess))

	case EventTurnEnded, EventExit:
		if ev.Kind == EventExit {
			l.rt = nil
			sess.BackgroundTasks = []BackgroundTask{}
		}
		if sess.ActiveTurnID == nil {
			if ev.Kind == EventExit {
				w.Changes = append(w.Changes, touch(sess))
			}
			break
		}
		status := pick(ev.Status, TurnInterrupted)
		if err := s.settle(ctx, sess, &w, status, ev.Failure, ev.Usage); err != nil {
			return err
		}
		// A message that was waiting behind this turn goes next.
		if ev.Kind == EventTurnEnded && status != TurnFailed {
			if f, err := s.startQueued(ctx, sess, &w); err != nil {
				return err
			} else if f != nil {
				after = append(after, f)
			}
		}
	}
	if len(w.Changes) == 0 {
		return nil
	}
	if _, err := s.commit(ctx, w); err != nil {
		return err
	}
	for _, f := range after {
		l.effects <- f
	}
	return nil
}

func (s *Service) itemByKey(ctx context.Context, l *live, sessionID, key string) (*Item, error) {
	if id, ok := l.keys[key]; ok {
		return s.store.Item(ctx, id)
	}
	item, err := s.store.ItemByNative(ctx, sessionID, key)
	if item != nil {
		l.keys[key] = item.ID
	}
	return item, err
}

// settle ends the session's active turn. Every way a turn can end goes through here, so open
// items and pending requests never outlive it.
func (s *Service) settle(ctx context.Context, sess *Session, w *Write, status string, failure *Failure, usage *Usage) error {
	now := time.Now().UTC()
	turn, err := s.store.Turn(ctx, *sess.ActiveTurnID)
	if err != nil {
		return err
	}
	if turn != nil {
		turn.Status, turn.EndedAt, turn.Failure = status, &now, failure
		if usage != nil {
			turn.Usage = usage
		}
		w.Changes = append(w.Changes, turn)
	}
	requests, err := s.store.Requests(ctx, sess.ID, true)
	if err != nil {
		return err
	}
	for _, r := range requests {
		r.Status, r.Answer = RequestCancelled, AnswerNone
		r.Resolution = &Resolution{By: "host", At: now}
		w.Changes = append(w.Changes, r)
	}
	open, err := s.store.OpenItems(ctx, sess.ID)
	if err != nil {
		return err
	}
	for _, item := range open {
		item.Status, item.EndedAt = ItemInterrupted, &now
		if status == TurnCompleted && item.Type != "request" {
			item.Status = ItemCompleted
		}
		w.Changes = append(w.Changes, item)
	}
	sess.ActiveTurnID, sess.PendingRequest, sess.Status, sess.LastError = nil, nil, StatusIdle, nil
	if status == TurnFailed {
		sess.Status, sess.LastError = StatusFailed, failure
	}
	w.Changes = append(w.Changes, touch(sess))
	return nil
}

// startQueued promotes the oldest queued turn, if there is one.
func (s *Service) startQueued(ctx context.Context, sess *Session, w *Write) (func(), error) {
	turns, err := s.store.Turns(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	for _, turn := range turns {
		if turn.Status != TurnQueued {
			continue
		}
		items, err := s.store.Items(ctx, sess.ID, 0, 500)
		if err != nil {
			return nil, err
		}
		var in TurnInput
		for _, item := range items {
			if item.TurnID == turn.ID && item.Type == "user_message" {
				var b struct {
					Text   string   `json:"text"`
					Images []string `json:"images"`
				}
				_ = json.Unmarshal(item.Body, &b)
				in = TurnInput{MessageID: item.ID, Text: b.Text, Images: b.Images}
			}
		}
		turn.Status, turn.StartedAt = TurnStarting, time.Now().UTC()
		sess.Status, sess.ActiveTurnID = StatusStarting, &turn.ID
		w.Changes = append(w.Changes, turn, touch(sess))
		return s.startTurn(w, sess.ID, turn.ID, in), nil
	}
	return nil, nil
}

// failTurn ends a turn that could not be handed to the harness.
func (s *Service) failTurn(ctx context.Context, sessionID, turnID string, failure *Failure) {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil || sess.ActiveTurnID == nil || *sess.ActiveTurnID != turnID {
		return
	}
	var w Write
	if err := s.settle(ctx, sess, &w, TurnFailed, failure, nil); err == nil {
		_, _ = s.commit(ctx, w)
	}
}

// ---- restart ----

// Recover puts the record straight after the agent was restarted: the harness processes are
// gone, so nothing can still be running. Effects tied to those processes are cancelled and
// never sent again.
func (s *Service) Recover(ctx context.Context) error {
	effects, err := s.store.PendingEffects(ctx)
	if err != nil {
		return err
	}
	unsent := map[string]bool{} // sessions whose prompt was never handed to the harness
	for _, e := range effects {
		if e.Kind == "turn.start" {
			unsent[e.SessionID] = true
		}
		if e.ProcessBound {
			if err := s.store.FinishEffect(ctx, e.ID, "cancelled"); err != nil {
				return err
			}
		}
	}
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		pending, err := s.store.Requests(ctx, sess.ID, true)
		if err != nil {
			return err
		}
		if sess.ActiveTurnID == nil && len(pending) == 0 && len(sess.BackgroundTasks) == 0 && !isActive(sess.Status) {
			continue
		}
		var w Write
		now := time.Now().UTC()
		var keep *PendingRef
		var resume *Turn // the turn that was cut short and is worth continuing
		rewound := false
		for _, r := range pending {
			if r.Kind == "question" {
				// A question can still be answered: the answer goes in as a message.
				r.Answer = AnswerMessage
				if keep == nil {
					keep = &PendingRef{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt}
				}
			} else {
				r.Status, r.Answer = RequestExpired, AnswerNone
				r.Resolution = &Resolution{By: "host", At: now}
				if item, err := s.store.Item(ctx, r.ItemID); err != nil {
					return err
				} else if item != nil {
					item.Status, item.EndedAt = ItemInterrupted, &now
					w.Changes = append(w.Changes, item)
				}
			}
			w.Changes = append(w.Changes, r)
		}
		if sess.ActiveTurnID != nil {
			if turn, err := s.store.Turn(ctx, *sess.ActiveTurnID); err != nil {
				return err
			} else if turn != nil {
				if turn.Status == TurnStarting && unsent[sess.ID] {
					// The prompt never reached the harness, so nothing can have happened: it
					// goes back in the queue and is sent as if for the first time.
					turn.Status, rewound = TurnQueued, true
				} else {
					ok, err := s.continuable(ctx, sess, turn, len(pending))
					if err != nil {
						return err
					}
					if ok {
						resume = turn
					}
					turn.Status, turn.EndedAt = TurnInterrupted, &now
				}
				w.Changes = append(w.Changes, turn)
			}
		}
		open, err := s.store.OpenItems(ctx, sess.ID)
		if err != nil {
			return err
		}
		for _, item := range open {
			if item.Type == "request" {
				continue // handled with its request above
			}
			item.Status, item.EndedAt = ItemInterrupted, &now
			w.Changes = append(w.Changes, item)
		}
		sess.ActiveTurnID, sess.Status, sess.PendingRequest, sess.BackgroundTasks = nil, StatusIdle, keep, []BackgroundTask{}
		w.Changes = append(w.Changes, touch(sess))
		if _, err := s.commit(ctx, w); err != nil {
			return err
		}
		if resume == nil && !rewound {
			continue
		}
		// A second write, so the interruption and the pick-up are two things a client sees.
		l := s.session(sess.ID)
		l.mu.Lock()
		err = l.load(ctx, s.store, sess.ID)
		var w2 Write
		var run func()
		if err == nil && rewound {
			run, err = s.startQueued(ctx, sess, &w2)
		} else if err == nil {
			l.turnOrd++
			l.itemOrd++
			turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnStarting, Trigger: "continuation",
				ContinuationOf: &resume.ID, StartedAt: now}
			notice := &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: turn.ID, Ordinal: l.itemOrd, Type: "notice", Status: ItemCompleted,
				StartedAt: now, EndedAt: &now, Body: body(map[string]string{"text": "This machine restarted in the middle of a turn. Picking up where it left off.", "tone": "muted"})}
			sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
			w2.Changes = append(w2.Changes, turn, notice, touch(sess))
			run = s.startTurn(&w2, sess.ID, turn.ID, TurnInput{Text: ContinuationPrompt})
		}
		l.mu.Unlock()
		if err != nil {
			return err
		}
		if _, err := s.commit(ctx, w2); err != nil {
			return err
		}
		if run != nil {
			go run()
		}
	}
	return nil
}

// ContinuationPrompt is what a harness is told when a turn is picked up after a restart. The
// wording is T3 Code's, and the caution in it is the point: nothing in flight is ever replayed.
const ContinuationPrompt = "Continue where you left off. Your last turn was cut short, so a command or other action it started " +
	"may have finished or may still be running. Before you repeat one that changes state, confirm it did " +
	"not take effect and is not still running; if you cannot tell, say so instead of repeating it."

const (
	continuationWindow = 5 * time.Minute
	continuationLimit  = 3
)

// continuable says whether a turn cut short by a restart should be picked up without being
// asked: it was running, nobody had pressed stop, nothing was waiting on the user, the harness
// can resume the conversation, and this is not a session that keeps dying.
func (s *Service) continuable(ctx context.Context, sess *Session, turn *Turn, pending int) (bool, error) {
	if turn.Status != TurnRunning || pending > 0 || sess.ArchivedAt != nil || sess.NativeID == nil {
		return false, nil
	}
	if stopped, err := s.store.EffectSince(ctx, sess.ID, "turn.interrupt", turn.StartedAt); err != nil || stopped {
		return false, err
	}
	turns, err := s.store.Turns(ctx, sess.ID)
	if err != nil {
		return false, err
	}
	recent := 0
	for _, t := range turns {
		if t.Trigger == "continuation" && time.Since(t.StartedAt) < continuationWindow {
			recent++
		}
	}
	return recent < continuationLimit, nil
}

// ---- reading ----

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
	// Keep from the newest end until the size limit; the newest item is always kept.
	size, start := 0, len(all)
	for i := len(all) - 1; i >= 0; i-- {
		size += len(all[i].Body) + 256
		if start < len(all) && (size > windowBytes || len(all)-i > limit) {
			break
		}
		start = i
	}
	items, more = all[start:], start > 0
	turnIDs := map[string]bool{}
	for _, item := range items {
		turnIDs[item.TurnID] = true
		if item.Type == "request" {
			var b struct {
				RequestID string `json:"requestId"`
			}
			_ = json.Unmarshal(item.Body, &b)
			if r, err := s.store.Request(ctx, b.RequestID); err != nil {
				return nil, nil, nil, false, err
			} else if r != nil {
				requests = append(requests, r)
			}
		}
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
	if items == nil {
		items = []*Item{}
	}
	if requests == nil {
		requests = []*Request{}
	}
	return items, turns, requests, more, nil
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
	if after > 0 && after <= head && (tail == 0 || after >= tail-1) {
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
	sub := s.hub.Subscribe(func(e Event) bool { return e.Type == EventSessionUpdated || e.Type == EventSessionRemoved })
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

// AddItem records something that happened in a session outside the harness's own stream (a
// sign-in link one of its processes opened). It belongs to the turn in progress, or the last one.
func (s *Service) AddItem(ctx context.Context, sessionID, typ string, content any) error {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return err
	}
	if sess == nil {
		return errf("not_found", "no such session")
	}
	if err := l.load(ctx, s.store, sessionID); err != nil {
		return err
	}
	turnID := ""
	if sess.ActiveTurnID != nil {
		turnID = *sess.ActiveTurnID
	} else if turns, err := s.store.Turns(ctx, sessionID); err != nil {
		return err
	} else if len(turns) > 0 {
		turnID = turns[len(turns)-1].ID
	}
	now := time.Now().UTC()
	l.itemOrd++
	item := &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turnID, Ordinal: l.itemOrd, Type: typ, Status: ItemCompleted,
		StartedAt: now, EndedAt: &now, Body: body(content)}
	_, err = s.commit(ctx, Write{Changes: []any{item, touch(sess)}})
	return err
}
