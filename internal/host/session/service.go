package session

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/profiles"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Error is a command or query refused, with a code a client can act on.
type Error struct {
	Code    string // invalid | not_found | conflict | forbidden | unavailable | agent_error
	Message string
	// Resolution is set on a conflict over a request someone else already answered.
	Resolution *Resolution
	// Reason says more precisely what was wrong, for a client that acts on it (data.reason).
	Reason string
}

func (e *Error) Error() string { return e.Message }

func errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Service owns sessions: it decides commands, records them, drives the harness adapters and
// turns what they report into events.
type Service struct {
	HomeMachine           string
	MCPURL                string
	wakeMu                sync.Mutex
	ChangeWake            func(context.Context, string, *time.Time) error
	CanWake               func(string) bool
	ScheduleAuthority     func(string) (allowed, known bool)
	ScheduleMigrationSafe func() error
	scheduleTimersOnce    sync.Once
	scheduleTimerMu       sync.Mutex
	// Notify sends the owner's devices a notification about a session (a reminder going off).
	Notify func(context.Context, wire.HostNotifyOperatorParams) error
	// NotifyQuestion tells the owner's devices a named agent filed a question (nil: no alert).
	NotifyQuestion func(context.Context, QuestionAlert) error
	// Questions reads the account's Inbox switch from the directory (nil: on). Off, no
	// question is filed or withdrawn; ones already kept stay readable.
	Questions func() bool
	// RetryStart reads the account's start_retry switch from the directory (nil: off). On, a
	// turn whose CLI did not start in time starts it once more before the turn fails.
	RetryStart func() bool
	// LocalMCP is the command line that serves the on-device Outpost MCP server to a session,
	// or nil while it is off (the server's switch, or no socket).
	LocalMCP func() []string
	// AgentMigration reads the account switch from this connection’s directory snapshot.
	AgentMigration func() bool
	compactMu      sync.Mutex
	compactAfter   map[string]string // message → session of a scheduled run to compact after
	// PublicMCP says whether named agents also get the public Outpost MCP entry (nil: always).
	// Once outpost-local reaches the account's other machines it serves everything, and the
	// public entry goes.
	PublicMCP func() bool
	store     *Store
	hub       *Hub
	inbox     *inboxHub
	adapters  map[profiles.Ref]Adapter
	Logf      func(format string, args ...any)
	// AnnounceSignIn lets a sign-in's localhost callback be replayed from another device.
	AnnounceSignIn func(*url.URL)
	// Worktree makes a worktree on a new branch in the repository folder is in, branched off
	// from, and returns the repository's main folder and the worktree's. Nil where the machine
	// cannot: starting a session on a branch of its own is then refused.
	Worktree   func(ctx context.Context, folder, branch, from string) (repo, path string, err error)
	Prepare    prepareWorktree
	Repository func(context.Context, string) *wire.SessionRepository
	// PrepareGitHub clones a GitHub repository into the machine's own folder (GitHubFolder) and
	// prepares a worktree from one of its branches; DiscardGitHub cleans up after a restart.
	PrepareGitHub      func(ctx context.Context, repo, base, branch, key string, report func(gitops.Progress) error) (string, string, error)
	GitHubFolder       func(repo string) string
	DiscardGitHub      func(ctx context.Context, repo, branch, key string) error
	DiscardPreparation func(context.Context, string, string, string) error
	setupWorkers       sync.WaitGroup
	// RemoveWorktree removes a deleted session's own worktree, never forcing; PruneWorktrees
	// drops a repository's records of worktrees whose folders are gone; IsOwnWorktree
	// recognises a worktree this machine made, for sessions from before it recorded them; and
	// Clones lists the GitHub clones it keeps (tidy.go). Nil leaves worktrees alone.
	RemoveWorktree func(ctx context.Context, repo, path string) error
	PruneWorktrees func(ctx context.Context, repo string) error
	IsOwnWorktree  func(ctx context.Context, repo, path, branch string) bool
	Clones         func() []string
	tidyMu         sync.Mutex // one change to the tidy-up's setting or record at a time
	tidyStop       chan struct{}
	tidyStopOnce   sync.Once
	tidyStarting   sync.Once
	tidyWorkers    sync.WaitGroup
	// Folder checks a new session's folder and returns it cleaned (FolderCheck). Nil takes
	// the folder as given.
	Folder func(path string) (string, error)
	// Attachment checks a file a message names as an image, before the message is recorded
	// (AttachmentCheck). Nil takes every path.
	Attachment func(path string) error
	// MoreFolders adds folders sessions outside the store worked in (the legacy list) to
	// sessions.folders. Nil adds none.
	MoreFolders func() []FolderUse

	// lane serialises commit-then-publish, so subscribers see events in commit order.
	lane sync.Mutex

	mu   sync.Mutex
	live map[string]*live

	// commands holds one lock per command id in progress, so a retry that arrives while the
	// first attempt is still running waits for it and then gets its result.
	commands keyed

	maintaining sync.Once
	pullRefresh chan struct{}

	// closing is set when the agent is shutting down. What its processes report as they are
	// killed is not recorded, so the turns they were in are still marked running for Recover.
	closing atomic.Bool
}

// live is what the service holds in memory for one session.
type live struct {
	handoffTurn   string
	handoffBusy   bool
	cancelSetup   context.CancelFunc
	mu            sync.Mutex      // one decision at a time per session
	retiring      <-chan struct{} // an old process must exit before its conversation can be opened again
	rt            Runtime
	generation    atomic.Uint64 // completion invalidates instructions queued for the old runtime
	loaded        bool
	turnOrd       int
	itemOrd       int
	keys          map[string]string // harness item key -> item id
	agentRevision string
	effort        string // the reasoning effort the open runtime was started with
	localMCP      string // how Outpost's MCP servers were configured for the open runtime
	effects       *queue // carried out one at a time, in order
	ended         int    // turn ends seen from rt (TurnInput.TurnsEnded)
}

// queue carries out one session's effects one at a time, in order. Adding to it never blocks:
// a command adds its effects while it holds the session's lock, and an effect that is running
// may need that lock (to record that a turn failed), so a bounded queue that filled up would
// wedge the session for good.
type queue struct {
	mu    sync.Mutex
	items []func()
	wake  chan struct{}
}

func newQueue() *queue {
	q := &queue{wake: make(chan struct{}, 1)}
	go q.run()
	return q
}

func (q *queue) push(f func()) {
	q.mu.Lock()
	q.items = append(q.items, f)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default: // the worker is already awake and will see it
	}
}

func (q *queue) run() {
	for range q.wake {
		for {
			q.mu.Lock()
			if len(q.items) == 0 {
				q.mu.Unlock()
				break
			}
			f := q.items[0]
			q.items[0] = nil
			q.items = q.items[1:]
			q.mu.Unlock()
			f()
		}
	}
}

// keyed is a lock per key, kept only while someone holds or waits for it.
type keyed struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	mu   sync.Mutex
	refs int
}

// lock takes key's lock and returns the function that releases it.
func (k *keyed) lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyedLock{}
	}
	kl := k.locks[key]
	if kl == nil {
		kl = &keyedLock{}
		k.locks[key] = kl
	}
	kl.refs++
	k.mu.Unlock()
	kl.mu.Lock()
	return func() {
		kl.mu.Unlock()
		k.mu.Lock()
		if kl.refs--; kl.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// AddProfile registers a session adapter at host startup.
func (s *Service) AddProfile(name string, adapter Adapter) {
	s.adapters[profiles.Ref{Harness: adapter.Harness(), Name: name}] = adapter
}

func (s *Service) adapter(harness, profile string) Adapter {
	return s.adapters[profiles.Ref{Harness: harness, Name: profile}]
}

// New returns a service over store. Call Recover before serving clients.
func New(store *Store, adapters ...Adapter) *Service {
	s := &Service{pullRefresh: make(chan struct{}, 1), tidyStop: make(chan struct{}), store: store, hub: newHub(), inbox: newInboxHub(), adapters: map[profiles.Ref]Adapter{}, live: map[string]*live{}, Logf: func(string, ...any) {}}
	for _, a := range adapters {
		s.AddProfile("", a)
	}
	return s
}

func (s *Service) session(id string) *live {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[id]
	if l == nil {
		l = &live{keys: map[string]string{}, effects: newQueue()}
		s.live[id] = l
	}
	return l
}

func (s *Service) commit(ctx context.Context, w Write) (int64, error) {
	s.lane.Lock()
	defer s.lane.Unlock()
	events, err := s.store.Commit(ctx, w)
	if errors.Is(err, ErrSessionExists) {
		return 0, errf("conflict", "that session already exists")
	}
	if err != nil {
		return 0, err
	}
	s.hub.Publish(events)
	for _, event := range events {
		if event.Type == EventSessionTagsChanged {
			select {
			case s.pullRefresh <- struct{}{}:
			default:
			}
			break
		}
	}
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

// Allowed is what a command's caller may ask of the machine beyond steering its sessions.
type Allowed struct {
	// FullAccess lets the caller put a session into full-access mode, where its agent runs
	// commands without asking anyone: as much as a terminal on the machine.
	FullAccess bool
	// Paths lets the caller name files on the machine for the agent to read (a message's
	// images are paths, and the adapters read them).
	Paths bool
	// Delegate names the service a delegated key acts through; empty for the owner's own
	// browser. What such a caller answers is recorded as the service's, whatever its arguments
	// claim.
	Delegate string
	// Agent says the caller is a named agent, on this machine or another of the owner's.
	// Such a caller answers a question an agent filed for the person only when the person
	// handed it that one.
	Agent bool
	// AgentDevice and AgentSession say which agent, when its own machine attributed the call
	// to one: the machine it runs on and its session there. On this machine that is the
	// kernel's word; from another of the owner's machines it is that machine's agent's.
	// Never a tool's arguments.
	AgentDevice, AgentSession string
	// ClientID and ClientName are the key the command arrived under, for the record of who
	// did what.
	ClientID, ClientName string
}

// Everything is what the machine's owner may ask.
var Everything = Allowed{FullAccess: true, Paths: true}

// Execute carries out a command for a caller who may ask everything.
func (s *Service) Execute(ctx context.Context, cmd Command) (int64, error) {
	return s.ExecuteAs(ctx, cmd, Everything)
}

// CommandOps are every kind of command ExecuteAs carries out; any other is refused. Callers
// that allow some kinds and not others (another machine's level) place each of these.
var CommandOps = []string{
	"session.start", "session.import", "turn.send", "message.send_now", "message.remove", "turn.interrupt", "request.answer",
	questionAnswerOp, questionDropOp, questionSnoozeOp, questionDelegateOp, "subagent.send", "subagent.stop", "task.stop", "session.rename", "session.configure", "session.fork",
	ReloadCapability, "session.archive", "session.delete", "worktree.cancel", "worktree.retry", RemindCapability,
}

// ExecuteAs carries out a command for a caller allowed only what may says. The same command id
// again returns the first result and does nothing, so a client can safely retry after a
// dropped connection; a retry is not judged again, since what it asked for is already done.
func (s *Service) ExecuteAs(ctx context.Context, cmd Command, may Allowed) (int64, error) {
	if cmd.ID == "" || cmd.Op == "" {
		return 0, errf("invalid", "a command needs an id and an op")
	}
	if !slices.Contains(CommandOps, cmd.Op) {
		return 0, errf("invalid", "unknown command %q", cmd.Op)
	}
	// Two attempts of one command never run side by side: the second would miss the first's
	// receipt and be refused over what the first had just done ("already in use").
	defer s.commands.lock(cmd.ID)()
	if r, err := s.store.GetReceipt(ctx, cmd.ID); err != nil {
		return 0, err
	} else if r != nil {
		if cmd.SessionID != "" && r.SessionID != cmd.SessionID {
			return 0, errf("conflict", "this command id was already used for another session")
		}
		return r.ResultSeq, nil
	}
	if cmd.Op == "session.start" {
		return s.start(ctx, cmd, may)
	}
	if cmd.Op == "session.import" {
		return s.importSession(ctx, cmd, may)
	}
	if cmd.SessionID == "" {
		return 0, errf("invalid", "%s needs a session", cmd.Op)
	}
	if cmd.Op == RemindCapability {
		return s.remind(ctx, cmd)
	}
	if cmd.Op == questionSnoozeOp {
		return s.snoozeQuestion(ctx, cmd, may)
	}
	if cmd.Op == questionDelegateOp {
		return s.delegateQuestion(ctx, cmd, may)
	}
	var withdrawTokens []string
	defer func() { s.withdraw(ctx, withdrawTokens...) }()
	// Maintain wakeMu -> session lock order whenever archive or delete clears pending wakes.
	if cmd.Op == "session.archive" || cmd.Op == "session.delete" {
		s.wakeMu.Lock()
		defer s.wakeMu.Unlock()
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
	if sess.Preparation != nil {
		switch cmd.Op {
		case "worktree.cancel", "worktree.retry":
			return s.setupCommand(ctx, l, sess, cmd, may, w)
		case "session.delete", "session.archive":
			if !sess.Preparation.stopped() {
				return 0, errf("conflict", "cancel worktree setup first")
			}
		case "session.rename":
		default:
			return 0, errf("conflict", "finish worktree setup first")
		}
	}
	var after []func()
	var pendingWakeTokens []string
	var closed *InboxQuestion
	if sess.Agent != nil {
		switch cmd.Op {
		case "session.rename", "session.archive", "session.delete":
			return 0, errf("conflict", "a named agent keeps its permanent chat; use Edit agent to change its profile")
		}
	}
	switch cmd.Op {
	case "turn.send":
		var a struct {
			MessageID string   `json:"messageId"`
			Text      string   `json:"text"`
			Images    []string `json:"images"`
			Delivery  string   `json:"delivery"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if err := s.attach(a.Images, may); err != nil {
			return 0, err
		}
		if strings.TrimSpace(a.Text) == "" && len(a.Images) == 0 {
			return 0, errf("invalid", "a message needs text or an image")
		}
		after, err = s.planSend(ctx, l, sess, &w, TurnInput{MessageID: a.MessageID, Text: a.Text, Images: a.Images}, a.Delivery)
	case "message.send_now", "message.remove":
		var a struct {
			MessageID string `json:"messageId"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if cmd.Op == "message.send_now" {
			after, err = s.planSendNow(ctx, l, sess, &w, a.MessageID)
			break
		}
		var turn *Turn
		if _, turn, err = s.queuedMessage(ctx, sess, a.MessageID); err == nil {
			w.Changes = append(w.Changes, TurnRemoved{SessionID: sess.ID, TurnID: turn.ID}, touch(sess))
		}
	case "turn.interrupt":
		if sess.ActiveTurnID == nil && sess.Status == StatusWaiting {
			// Stopping a session that waits with no turn puts down what it waits on.
			if err = s.dismissParked(ctx, sess, &w); err == nil {
				var next func()
				if next, err = s.startQueuedOrdinaryWake(ctx, sess, &w); next != nil {
					after = append(after, next)
				}
			}
			break
		}
		if sess.ActiveTurnID == nil || l.rt == nil {
			return 0, errf("conflict", "nothing is running in this session")
		}
		rt := l.rt
		after = append(after, s.effect(&w, sess.ID, "turn.interrupt", func() error { return rt.Interrupt() }))
	case "request.answer":
		var child *childAnswer
		after, child, err = s.planAnswer(ctx, l, sess, &w, cmd.Args, may)
		if err == nil && child != nil {
			// Delivered to the agent that asked, before anything is recorded; the answer is
			// recorded with its outcome (subagent.go).
			return s.answerChild(ctx, l, sess, w, child)
		}
	case questionAnswerOp, questionDropOp:
		after, closed, err = s.planQuestion(ctx, l, sess, &w, cmd.Op, cmd.Args, may)
	case "subagent.send", "subagent.stop":
		return s.planChildCommand(ctx, l, sess, cmd, may, w)
	case "task.stop":
		var a struct {
			TaskID string `json:"taskId"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if strings.TrimSpace(a.TaskID) == "" {
			return 0, errf("invalid", "task.stop needs a taskId")
		}
		if l.rt == nil {
			return 0, errf("conflict", "this session has no running process")
		}
		// A listed task says whether its harness can stop it alone. Sub-agents with a card
		// are stopped by id too, and need not be listed.
		if i := slices.IndexFunc(sess.BackgroundTasks, func(t BackgroundTask) bool { return t.ID == a.TaskID }); i >= 0 && !sess.BackgroundTasks[i].CanStop {
			return 0, errf("conflict", "this task can't be stopped on its own")
		}
		rt := l.rt
		after = append(after, s.effect(&w, sess.ID, "task.stop", func() error { return rt.StopTask(a.TaskID) }))
	case ReloadCapability:
		if err := s.reload(ctx, l, sess); err != nil {
			return 0, err
		}
		sess.ReloadedAt = ptr(time.Now().UTC())
		w.Changes = append(w.Changes, touch(sess))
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
		if sess.Agent != nil && ((a.Mode != nil && *a.Mode != sess.Mode) ||
			(a.Plan != nil && *a.Plan != sess.Plan) || (a.Model != nil && (sess.Model == nil || *a.Model != *sess.Model))) {
			sess.Agent.Revision = newID("rev")
		}
		if a.Mode != nil {
			if !validMode(*a.Mode) {
				return 0, errf("invalid", "unknown permission mode %q", *a.Mode)
			}
			// Leaving a session in full access is the owner's choice and stays allowed; moving
			// one into it is not this caller's.
			if *a.Mode == ModeFullAccess && sess.Mode != ModeFullAccess && !may.FullAccess {
				return 0, errNoFullAccess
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
	case "session.fork":
		// A fork keeps its source's mode, so forking a full-access session makes another one.
		if sess.Mode == ModeFullAccess && !may.FullAccess {
			return 0, errNoFullAccess
		}
		after, err = s.planFork(ctx, sess, &w, cmd.Args)
	case "session.archive":
		if cmd.handoffTurn != "" {
			if sess.Status != StatusIdle || sess.ArchivedAt != nil || sess.ActiveTurnID != nil {
				return 0, errf("conflict", "the source is no longer idle")
			}
			if err := s.checkHandoff(ctx, sess, cmd.handoffTurn); err != nil {
				return 0, err
			}
			if err := s.requireIdle(ctx, sess); err != nil {
				return 0, err
			}
		}
		var a struct {
			Archived *bool `json:"archived"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if a.Archived != nil && !*a.Archived {
			sess.ArchivedAt = nil
		} else {
			sess.ArchivedAt = ptr(time.Now().UTC())
			sess.Unread = false
			sess.UnreadAt = nil
			if pendingWakeTokens, err = s.store.wakeTokens(ctx, sess.ID); err == nil {
				err = s.planComplete(ctx, l, sess, &w)
			}
		}
		w.Changes = append(w.Changes, touch(sess))
	case "session.delete":
		// The tidy-up deletes a session only while it is still complete since the time it saw.
		var a struct {
			IfCompletedBy *time.Time `json:"ifCompletedBy"`
		}
		_ = json.Unmarshal(cmd.Args, &a)
		if a.IfCompletedBy != nil && (sess.ArchivedAt == nil || sess.ArchivedAt.After(*a.IfCompletedBy)) {
			return 0, errf("conflict", "this session was reopened")
		}
		// The session's wakes and its reminder go with it. Only a named agent has a schedule, and
		// its chat is refused above.
		pendingWakeTokens, err = s.store.timerTokens(ctx, sess.ID)
		w.Changes = append(w.Changes, Removed{SessionID: sess.ID})
	default:
		return 0, errf("invalid", "unknown command %q", cmd.Op)
	}
	if err != nil {
		return 0, err
	}
	var deletedNoteIDs, deletedQuestionIDs []string
	if cmd.Op == "session.delete" {
		deletedQuestionIDs, _ = s.store.SessionQuestionIDs(ctx, sess.ID)
		if notes, nerr := s.store.ListInboxNotes(ctx); nerr == nil {
			for _, n := range notes {
				if n.SessionID == sess.ID {
					deletedNoteIDs = append(deletedNoteIDs, n.ID)
				}
			}
		}
	}
	seq, err := s.commit(ctx, w)
	if err != nil {
		// The ordinals this command counted on were not written; they are read again next time.
		l.loaded = false
		if cmd.Op == ReloadCapability {
			// A replacement with no receipt must not serve turns as a successful reload.
			err = errors.Join(err, l.stopRuntime())
		}
		return 0, err
	}
	if cmd.Op == "session.archive" && sess.ArchivedAt != nil {
		s.clearSessionNotes(ctx, sess.ID)
	}
	if cmd.Op == "session.delete" && len(deletedNoteIDs) > 0 {
		events := make([]InboxEvent, 0, len(deletedNoteIDs))
		for _, id := range deletedNoteIDs {
			events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
		}
		s.inbox.publish(events...)
	}
	s.questionsGone(deletedQuestionIDs)
	if closed != nil {
		s.inbox.publish(questionEvent(wire.InboxEventTypeQuestionUpdated, *closed))
		s.dropQuestionNotes(closed.ID)
		s.withdrawUnheld(ctx, closed.timer)
	}
	if cmd.Op == "session.delete" || cmd.Op == "session.archive" && sess.ArchivedAt != nil {
		// Release the runtime and withdraw cloud timers only after the record commits. A
		// failed completion or delete leaves the process, wakes and queued instructions intact.
		withdrawTokens = pendingWakeTokens
		l.handoffTurn = ""
		l.generation.Add(1)
		if rt := l.rt; rt != nil {
			l.retiring, l.rt = rt.Done(), nil
			// Closing must not wait behind an instruction blocked on this very process.
			go func() {
				if err := rt.Close(); err != nil {
					s.Logf("session %s: closing: %v", sess.ID, err)
				}
			}()
		}
	}
	if cmd.Op == "session.delete" {
		l.loaded, l.keys = false, map[string]string{}
		// Its worktree goes once its process has exited, when git agrees (tidy.go).
		s.tidyWorktree(sess, l.retiring)
	}
	for _, f := range after {
		l.effects.push(f)
	}
	return seq, nil
}

// The refusals of a caller who may not ask for something. Sending to, answering or stopping a
// session that is already in full access is not refused: its owner chose that mode.
var (
	errNoFullAccess = errf("forbidden", "full-access mode runs commands without asking, which needs the terminal scope this key lacks")
	errNoPaths      = errf("forbidden", "attaching files from the machine by path needs the files scope this key lacks")
)

// attach judges the files a command names as images: the caller must hold the files scope, and
// each path must pass the machine's check (Service.Attachment).
func (s *Service) attach(paths []string, may Allowed) error {
	if len(paths) == 0 {
		return nil
	}
	if !may.Paths {
		return errNoPaths
	}
	if s.Attachment != nil {
		for _, p := range paths {
			if err := s.Attachment(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func validMode(m string) bool {
	return m == ModeAsk || m == ModeAcceptEdits || m == ModeAuto || m == ModeFullAccess
}

func touch(sess *Session) *Session {
	sess.UpdatedAt = time.Now().UTC()
	return sess
}

func (s *Service) start(ctx context.Context, cmd Command, may Allowed) (int64, error) {
	var a struct {
		SessionID string   `json:"sessionId"`
		Harness   string   `json:"harness"`
		Profile   string   `json:"profile"`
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
		// Worktree asks the machine to make the session a worktree on a new branch of the
		// repository cwd is in, and to start it there. Background returns once the host
		// has saved the draft and accepted the work.
		// GitHub (owner/name) makes the worktree from that GitHub repository instead: the
		// machine clones it into its own folder, fetches From (one of its branches) and
		// ignores cwd. It needs Background.
		Worktree *struct {
			Branch     string `json:"branch"`
			From       string `json:"from"`
			Background bool   `json:"background"`
			GitHub     string `json:"github"`
		} `json:"worktree"`
	}
	if err := json.Unmarshal(cmd.Args, &a); err != nil {
		return 0, errf("invalid", "bad arguments")
	}
	adapter := s.adapter(a.Harness, a.Profile)
	if adapter == nil {
		if a.Profile != "" {
			return 0, errf("unavailable", "%s profile %q is unavailable", a.Harness, a.Profile)
		}
		return 0, errf("unavailable", "%q is not available on this machine", a.Harness)
	}
	github := ""
	if a.Worktree != nil && a.Worktree.GitHub != "" {
		github = strings.TrimSpace(a.Worktree.GitHub)
		if !a.Worktree.Background {
			return 0, errf("invalid", "a worktree from GitHub is prepared in the background")
		}
		if s.PrepareGitHub == nil || s.GitHubFolder == nil {
			return 0, errf("unavailable", "this machine cannot start sessions from GitHub")
		}
		if !gitops.ValidGitHubRepo(github) {
			return 0, errf("invalid", "%q is not a GitHub repository (owner/name)", github)
		}
		if strings.TrimSpace(a.Worktree.From) == "" {
			return 0, errf("invalid", "choose the GitHub branch to start from")
		}
		a.Cwd = s.GitHubFolder(github)
	}
	if !filepath.IsAbs(a.Cwd) {
		return 0, errf("invalid", "a session needs an absolute folder")
	}
	// Checked here, not left to the agent: a session in a folder that is not there would be
	// created and then fail at once. A worktree's folder is the repository it branches from.
	// A GitHub clone may not be there yet: the preparation makes it.
	if s.Folder != nil && github == "" {
		cwd, err := s.Folder(a.Cwd)
		if err != nil {
			return 0, err
		}
		a.Cwd = cwd
	}
	if a.Mode == "" {
		a.Mode = ModeFullAccess
	}
	if !validMode(a.Mode) {
		return 0, errf("invalid", "unknown permission mode %q", a.Mode)
	}
	// Checked after the default is filled in: a caller who leaves the mode out gets full access.
	if a.Mode == ModeFullAccess && !may.FullAccess {
		return 0, errNoFullAccess
	}
	if err := s.attach(a.Images, may); err != nil {
		return 0, err
	}
	if a.SessionID == "" {
		a.SessionID = cmp.Or(cmd.SessionID, newID("ses"))
	}
	l := s.session(a.SessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if existing, err := s.store.Session(ctx, a.SessionID); err != nil {
		return 0, err
	} else if existing != nil {
		return 0, errf("conflict", "that session already exists")
	}
	var owned *wire.SessionOwnedWorktree
	if a.Worktree != nil && !a.Worktree.Background {
		branch := strings.TrimSpace(a.Worktree.Branch)
		if branch == "" {
			return 0, errf("invalid", "a worktree needs a name for its branch")
		}
		if s.Worktree == nil {
			return 0, errf("unavailable", "this machine cannot make a worktree for a session")
		}
		repo, path, err := s.Worktree(ctx, a.Cwd, branch, strings.TrimSpace(a.Worktree.From))
		if err != nil {
			return 0, errf("invalid", "%s", err.Error())
		}
		a.Cwd, a.Git = path, &Git{Repo: repo, Branch: &branch, Worktree: &path}
		owned = &wire.SessionOwnedWorktree{Repo: repo, Path: path, Branch: branch}
	}
	l.loaded = true
	now := time.Now().UTC()
	sess := &Session{ID: a.SessionID, Harness: a.Harness, Profile: a.Profile, Title: a.Title, Cwd: a.Cwd, Git: a.Git, Model: a.Model, Effort: a.Effort,
		Mode: a.Mode, Plan: a.Plan, Status: StatusIdle, BackgroundTasks: []BackgroundTask{}, External: adapter.Capabilities().External,
		CreatedAt: now, UpdatedAt: now, OwnedWorktree: owned}
	s.seedRepositories(ctx, sess, github)
	if sess.Title != nil && strings.TrimSpace(*sess.Title) != "" {
		sess.TitleBy = "user" // named when it was started
	} else {
		sess.Title = nil
	}
	w := Write{Receipt: &Receipt{CommandID: cmd.ID, SessionID: sess.ID, Op: cmd.Op}, Creates: []string{sess.ID}, Changes: []any{sess}}
	if a.Worktree != nil && a.Worktree.Background {
		if s.Prepare == nil {
			return 0, errf("unavailable", "this machine cannot prepare worktrees in the background")
		}
		if strings.TrimSpace(a.Worktree.Branch) == "" {
			return 0, errf("invalid", "a worktree needs a branch name")
		}
		sess.Preparation = &Preparation{Key: newID("prep"), Branch: strings.TrimSpace(a.Worktree.Branch), From: strings.TrimSpace(a.Worktree.From), GitHub: github}
		w.Draft = &worktreeDraft{SessionID: sess.ID, Text: a.Prompt, Images: a.Images, MessageID: cmp.Or(a.MessageID, newID("itm"))}
		return s.beginSetup(ctx, l, sess, w)
	}
	var after []func()
	if strings.TrimSpace(a.Prompt) != "" || len(a.Images) > 0 {
		var err error
		w.Changes = nil // planSend writes the session with its turn
		if after, err = s.planSend(ctx, l, sess, &w, TurnInput{MessageID: a.MessageID, Text: a.Prompt, Images: a.Images}, ""); err != nil {
			l.loaded = false
			return 0, err
		}
	}
	seq, err := s.commit(ctx, w)
	if err != nil {
		l.loaded = false
		return 0, err
	}
	for _, f := range after {
		l.effects.push(f)
	}
	return seq, nil
}

// effect records a process-bound side effect in the write and returns the function that
// carries it out after the commit.
func (s *Service) effect(w *Write, sessionID, kind string, run func() error) func() {
	return s.effectFor(w, sessionID, kind, struct{}{}, func(string) error { return run() })
}

// effectFor is effect with a payload that says what it is for (recovery reads it), and a run
// that is given the effect's id.
func (s *Service) effectFor(w *Write, sessionID, kind string, payload any, run func(id string) error) func() {
	id := newID("eff")
	l := s.session(sessionID)
	generation := l.generation.Load()
	w.Effects = append(w.Effects, Effect{ID: id, SessionID: sessionID, Kind: kind, ProcessBound: true, Payload: body(payload)})
	return func() {
		if l.generation.Load() != generation {
			_ = s.store.FinishEffect(context.Background(), id, EffectCancelled)
			return
		}
		status := EffectDone
		if err := run(id); err != nil {
			status = EffectFailed
			s.Logf("session %s: %s failed: %v", sessionID, kind, err)
		}
		_ = s.store.FinishEffect(context.Background(), id, status)
	}
}

// A session waiting between turns for a message has no active turn.
func isActive(sess *Session) bool {
	return sess.Status == StatusStarting || sess.Status == StatusRunning || (sess.Status == StatusWaiting && sess.ActiveTurnID != nil)
}

// hasParkedParentQuestion reports whether a parent-level question awaiting a message is open.
func (s *Service) hasParkedParentQuestion(ctx context.Context, sess *Session, w *Write) (bool, error) {
	if sess.PendingRequest == nil {
		return false, nil
	}
	return s.parentAsked(ctx, sess.ID, w)
}

// A message from the composer answers open parent questions that take a message.
// A reply from a particular card has already resolved just that request.
// It returns whether a human message answered at least one parked parent question.
func (s *Service) answerParked(ctx context.Context, sess *Session, w *Write, in TurnInput) (bool, error) {
	if sess.PendingRequest == nil || in.replyTo != "" || in.childRelay {
		return false, nil
	}
	if sess.Agent == nil && in.Scheduled {
		// Ordinary scheduled turns never answer or cancel a parked human question.
		return false, nil
	}
	pending, err := s.pendingAfter(ctx, sess.ID, w)
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	answered := false
	sess.PendingRequest = nil
	for _, r := range pending {
		item, err := s.store.Item(ctx, r.ItemID)
		if err != nil {
			return false, err
		}
		if r.Answer != AnswerMessage || (item != nil && item.ParentItemID != nil) {
			if sess.PendingRequest == nil {
				sess.PendingRequest = &PendingRef{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt}
			}
			continue
		}
		status := ItemCompleted
		r.Status = RequestResolved
		r.Resolution = &Resolution{Decision: "accept", Feedback: in.Text, By: "user", At: now}
		if in.Scheduled {
			r.Status, r.Answer, r.Resolution, status = RequestCancelled, AnswerNone, &Resolution{By: "host", At: now}, ItemInterrupted
		} else {
			answered = true
		}
		w.Changes = append(w.Changes, r)
		if item != nil && item.EndedAt == nil {
			item.Status, item.EndedAt = status, &now
			w.Changes = append(w.Changes, item)
		}
	}
	return answered, nil
}

// pendingAfter excludes requests already closed by the current write (for
// example when a queued message starts in the same commit that ends a turn).
func (s *Service) pendingAfter(ctx context.Context, sessionID string, w *Write) ([]*Request, error) {
	pending, err := s.store.Requests(ctx, sessionID, true)
	if err != nil {
		return nil, err
	}
	settled := map[string]bool{}
	for _, c := range w.Changes {
		if r, ok := c.(*Request); ok && r.Status != RequestPending {
			settled[r.ID] = true
		}
	}
	return slices.DeleteFunc(pending, func(r *Request) bool { return settled[r.ID] }), nil
}

// planSend adds a user message to the write: as a steer into the running turn, as a queued
// turn behind it, or as a new turn.
func (s *Service) planSend(ctx context.Context, l *live, sess *Session, w *Write, in TurnInput, delivery string) ([]func(), error) {
	now := time.Now().UTC()
	sess.Unread = false
	sess.UnreadAt = nil
	// Until something better comes along, a session is called by the first thing asked of it.
	if sess.Title == nil {
		if title := clipTitle(in.Text); title != "" {
			sess.Title, sess.TitleBy = &title, "prompt"
		}
	}
	if !in.answer {
		in.Text = GuardAnswerTag(in.Text)
	}
	if in.MessageID == "" {
		in.MessageID = newID("itm")
	}
	if dup, err := s.store.Item(ctx, in.MessageID); err != nil {
		return nil, err
	} else if dup != nil {
		return nil, errf("conflict", "that message id is already in use")
	}
	if !in.Scheduled {
		sess.ArchivedAt = nil
	}
	trigger := "user"
	if in.Scheduled {
		trigger = "scheduled"
	}
	if in.answer {
		trigger = answerTrigger
	}
	message := func(turnID, intent string) *Item {
		l.itemOrd++
		b := map[string]any{"text": in.Text, "images": orEmpty(in.Images), "intent": intent}
		if in.replyTo != "" {
			b["replyTo"] = in.replyTo
		}
		if in.origin != nil {
			b["origin"] = in.origin
		}
		return &Item{ID: in.MessageID, SessionID: sess.ID, TurnID: turnID, Ordinal: l.itemOrd, Type: "user_message", Status: ItemCompleted,
			StartedAt: now, EndedAt: &now, Body: body(b)}
	}
	if in.answer {
		// An answer joins the answers already waiting for the agent, if a turn of them has room.
		join, err := s.joinAnswerTurn(ctx, sess.ID, len(in.Text))
		if err != nil {
			return nil, err
		}
		if join != nil {
			w.Changes = append(w.Changes, message(join.ID, "queued"), touch(sess))
			return nil, nil
		}
	}
	if isActive(sess) {
		steer := false
		if !in.Scheduled {
			adapter := s.adapter(sess.Harness, sess.Profile)
			if adapter == nil {
				return nil, errf("unavailable", "%s subscription profile %q is unavailable", sess.Harness, sess.Profile)
			}
			steer = delivery == "steer" || delivery != "queue" && !adapter.Capabilities().QueueFirst
		}
		if steer && s.canSteer(l, sess) && !s.commandTurn(l.rt, in) {
			if _, err := s.answerParked(ctx, sess, w, in); err != nil {
				return nil, err
			}
			w.Changes = append(w.Changes, message(*sess.ActiveTurnID, "steer"), touch(sess))
			return []func(){s.steerEffect(w, l, sess, in)}, nil
		}
		// Behind the running turn: started when that one ends.
		l.turnOrd++
		turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnQueued, Trigger: trigger, StartedAt: now}
		w.Changes = append(w.Changes, turn, message(turn.ID, "queued"), touch(sess))
		return nil, nil
	}
	if sess.Agent == nil && in.Scheduled {
		parked, err := s.hasParkedParentQuestion(ctx, sess, w)
		if err != nil {
			return nil, err
		}
		if parked {
			// Ordinary scheduled wakes wait behind a parked human question without answering or cancelling it.
			l.turnOrd++
			turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnQueued, Trigger: trigger, StartedAt: now}
			w.Changes = append(w.Changes, turn, message(turn.ID, "queued"), touch(sess))
			return nil, nil
		}
	}
	answered, err := s.answerParked(ctx, sess, w, in)
	if err != nil {
		return nil, err
	}
	humanAnswer := !in.Scheduled && (answered || in.replyTo != "" || sess.Status == StatusFailed)
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil {
		return nil, err
	}
	namedHead := false
	if len(queued) > 0 {
		var n int
		if err := s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE turn_id=?", queued[0].ID).Scan(&n); err != nil {
			return nil, err
		}
		namedHead = n > 0
	}
	if (sess.Agent == nil || namedHead) && humanAnswer && len(queued) > 0 && queued[0].Trigger == "scheduled" {
		// An ordinary session's queued wake was held behind the parked question; the human's
		// answer runs first, and queued turns follow it in order.
		l.turnOrd++
		ord := queued[0].Ordinal
		for _, q := range queued {
			q.Ordinal++
			w.Changes = append(w.Changes, q)
		}
		turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: ord, Status: TurnStarting, Trigger: trigger, StartedAt: now}
		sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
		w.Changes = append(w.Changes, turn, message(turn.ID, "start"), touch(sess))
		return []func(){s.startTurn(w, sess.ID, turn.ID, in)}, nil
	}
	// Nothing is running, but messages are still waiting (left behind by a restart): this one
	// goes behind them and the oldest goes now, so nothing is overtaken.
	if len(queued) > 0 {
		next, err := s.startQueued(ctx, sess, w)
		if err != nil {
			return nil, err
		}
		if next != nil {
			l.turnOrd++
			turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnQueued, Trigger: trigger, StartedAt: now}
			w.Changes = append(w.Changes, turn, message(turn.ID, "queued"), touch(sess))
			return []func(){next}, nil
		}
	}
	l.turnOrd++
	turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: l.turnOrd, Status: TurnStarting, Trigger: trigger, StartedAt: now}
	sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
	w.Changes = append(w.Changes, turn, message(turn.ID, "start"), touch(sess))
	if in.questionID != "" {
		w.questions = append(w.questions, deliveredStep(in.questionID))
	}
	return []func(){s.startTurn(w, sess.ID, turn.ID, in)}, nil
}

// canSteer: a message can go into the turn running now.
func (s *Service) canSteer(l *live, sess *Session) bool {
	adapter := s.adapter(sess.Harness, sess.Profile)
	return l.rt != nil && adapter != nil && adapter.Capabilities().Steer && sess.Status == StatusRunning && sess.ActiveTurnID != nil
}

// steerEffect hands a message to the running turn once the write is committed.
func (s *Service) steerEffect(w *Write, l *live, sess *Session, in TurnInput) func() {
	rt := l.rt
	generation := l.generation.Load()
	in.TurnsEnded = l.ended
	return s.effect(w, sess.ID, "turn.steer", func() error {
		err := rt.Steer(in)
		if err != nil {
			err = s.steerFailed(sess.ID, generation, in, err)
		}
		return err
	})
}

// missedSteers makes the turn the harness is about to run for messages steered into one that
// ended without them, and moves those messages into it.
func (s *Service) missedSteers(ctx context.Context, l *live, sess *Session, w *Write, ids []string, now time.Time) error {
	// It runs before anything queued, so it takes the place of the first queued turn and they
	// each move one along: turns stay in the order they run.
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil {
		return err
	}
	l.turnOrd++
	ord := l.turnOrd
	if len(queued) > 0 {
		ord = queued[0].Ordinal
		for _, q := range queued {
			q.Ordinal++
			w.Changes = append(w.Changes, q)
		}
	}
	turn := &Turn{ID: newID("trn"), SessionID: sess.ID, Ordinal: ord, Status: TurnStarting, Trigger: "steer", StartedAt: now}
	w.Changes = append(w.Changes, turn)
	for _, id := range ids {
		item, err := s.store.Item(ctx, id)
		if err != nil || item == nil || item.SessionID != sess.ID {
			continue
		}
		l.itemOrd++
		item.TurnID, item.Ordinal = turn.ID, l.itemOrd
		w.Changes = append(w.Changes, item)
	}
	sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
	w.Changes = append(w.Changes, touch(sess))
	return nil
}

// queuedMessage is a message still waiting in its own queued turn, and that turn.
func (s *Service) queuedMessage(ctx context.Context, sess *Session, id string) (*Item, *Turn, error) {
	item, err := s.store.Item(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if item == nil || item.SessionID != sess.ID || item.Type != "user_message" {
		return nil, nil, errf("not_found", "no such message in this session")
	}
	turn, err := s.store.Turn(ctx, item.TurnID)
	if err != nil {
		return nil, nil, err
	}
	if turn == nil || turn.Status != TurnQueued {
		return nil, nil, errf("conflict", "this message is no longer waiting: it has already been sent")
	}
	if turn.Trigger == answerTrigger {
		// The answer is already recorded on its question: the agent must hear it, in its turn.
		return nil, nil, errf("conflict", "an answer to an agent's question waits for its turn and cannot be removed or sent early")
	}
	return item, turn, nil
}

// planSendNow sends a queued message at once: into the running turn, or, with nothing running,
// as the next turn, ahead of anything else still waiting.
func (s *Service) planSendNow(ctx context.Context, l *live, sess *Session, w *Write, id string) ([]func(), error) {
	item, turn, err := s.queuedMessage(ctx, sess, id)
	if err == nil && turn != nil {
		var n int
		if err := s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE turn_id=?", turn.ID).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errf("conflict", "scheduled runs keep their queue order; cancel the queued run to withdraw it")
		}
	}

	if err != nil {
		return nil, err
	}
	in, err := s.turnInput(ctx, turn)
	if err != nil {
		return nil, err
	}
	if empty(in) {
		return nil, errf("conflict", "this message has nothing left to send")
	}
	now := time.Now().UTC()
	if sess.Agent == nil && in.Scheduled {
		parked, err := s.hasParkedParentQuestion(ctx, sess, w)
		if err != nil {
			return nil, err
		}
		if parked {
			return nil, errf("conflict", "answer or dismiss the pending question before sending a scheduled wake")
		}
	}
	if s.canSteer(l, sess) && !s.commandTurn(l.rt, in) {
		if _, err := s.answerParked(ctx, sess, w, in); err != nil {
			return nil, err
		}
		// It joins the running turn where it lands now, after what that turn has said so far.
		l.itemOrd++
		item.TurnID, item.Ordinal, item.StartedAt, item.EndedAt, item.Body = *sess.ActiveTurnID, l.itemOrd, now, &now, withIntent(item.Body, "steer")
		w.Changes = append(w.Changes, TurnRemoved{SessionID: sess.ID, TurnID: turn.ID}, item, touch(sess))
		return []func(){s.steerEffect(w, l, sess, in)}, nil
	}
	if isActive(sess) || sess.ActiveTurnID != nil {
		return nil, errf("conflict", "the running turn cannot take a message right now; this one goes when it ends")
	}
	if _, err := s.answerParked(ctx, sess, w, in); err != nil {
		return nil, err
	}
	turn.Status, turn.StartedAt = TurnStarting, now
	sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
	w.Changes = append(w.Changes, turn, touch(sess))
	return []func(){s.startTurn(w, sess.ID, turn.ID, in)}, nil
}

// withIntent is a user message's body with its delivery intent changed.
func withIntent(raw json.RawMessage, intent string) json.RawMessage {
	return withField(raw, "intent", intent)
}

// steerFailed deals with a message the harness did not add to the running turn, so it is never
// lost without a word. A harness that found the turn already over has not delivered it: the
// message becomes a queued turn of its own, started now if nothing else is running or else
// when the running turn ends, and it is delivered once. Any other failure is shown on the
// message. It returns the error left to report, nil once the message is queued.
func (s *Service) steerFailed(sessionID string, generation uint64, in TurnInput, cause error) error {
	ctx := context.Background()
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.generation.Load() != generation {
		return nil // completion cancelled this message, even if the session has since reopened
	}
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil || sess == nil {
		return cause
	}
	if err := l.load(ctx, s.store, sessionID); err != nil {
		return cause
	}
	item, err := s.store.Item(ctx, in.MessageID)
	if err != nil || item == nil || item.SessionID != sessionID {
		return cause
	}
	now := time.Now().UTC()
	var w Write
	var next func()
	var ended interface{ TurnEnded() bool }
	requeue := errors.As(cause, &ended) && ended.TurnEnded()
	if requeue {
		// Nothing running and nothing waiting: it starts now. Otherwise it waits its turn, and
		// the oldest waiting message goes first if nothing is running.
		idle := sess.ActiveTurnID == nil && !isActive(sess)
		queued, err := s.store.TurnsWithStatus(ctx, sessionID, TurnQueued)
		if err != nil {
			return cause
		}
		status := TurnQueued
		if idle && len(queued) == 0 {
			status = TurnStarting
		} else if idle {
			if next, err = s.startQueued(ctx, sess, &w); err != nil {
				return cause
			}
		}
		l.turnOrd++
		turn := &Turn{ID: newID("trn"), SessionID: sessionID, Ordinal: l.turnOrd, Status: status, Trigger: "user", StartedAt: now}
		// It moves to the end, after what the turn it missed went on to say.
		l.itemOrd++
		item.TurnID, item.Ordinal, item.Body = turn.ID, l.itemOrd, withIntent(item.Body, "queued")
		w.Changes = append(w.Changes, turn, item)
		if status == TurnStarting {
			sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
			next = s.startTurn(&w, sessionID, turn.ID, TurnInput{MessageID: item.ID, Text: in.Text, Images: in.Images})
		}
	} else {
		item.Status = ItemFailed
		l.itemOrd++
		notice := &Item{ID: newID("itm"), SessionID: sessionID, TurnID: item.TurnID, Ordinal: l.itemOrd, Type: "notice", Status: ItemCompleted,
			StartedAt: now, EndedAt: &now, Body: body(map[string]string{"text": "This message could not be added to the running turn: " + cause.Error(), "tone": "danger"})}
		w.Changes = append(w.Changes, item, notice)
	}
	w.Changes = append(w.Changes, touch(sess))
	if _, err := s.commit(ctx, w); err != nil {
		l.loaded = false
		return cause
	}
	if next != nil {
		l.effects.push(next)
	}
	if requeue {
		return nil
	}
	return cause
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
	return s.effectFor(w, sessionID, "turn.start", map[string]string{"turnId": turnID}, func(effectID string) error {
		ctx := context.Background()
		if empty(in) {
			// A harness given an empty prompt does something nobody asked for.
			err := errf("invalid", "there was nothing to send")
			s.failTurn(ctx, sessionID, turnID, &Failure{Class: "unknown", Message: err.Message})
			return err
		}
		l := s.session(sessionID)
		l.mu.Lock()
		rt, err := s.runtime(ctx, l, sessionID, turnID)
		if err == nil && handoffRequested(in.Text) && !in.Scheduled {
			var current *Session
			current, err = s.store.Session(ctx, sessionID)
			if err == nil && current != nil && s.offersHandoff(current) {
				in.Text = handoffSkill + "\n\nUser request\n\n" + in.Text
			}
		}
		l.mu.Unlock()
		if err == nil {
			// Recorded before the prompt is handed over, so a restart can tell a prompt that
			// never left (sent again) from one that may have (never sent twice).
			err = s.store.FinishEffect(ctx, effectID, EffectSending)
		}
		if err == nil {
			err = rt.StartTurn(in)
		}
		if err != nil {
			failure := &Failure{Class: "transport", Message: err.Error()}
			// An adapter that knows why it could not start says so (signed out, say).
			if said := (*Failure)(nil); errors.As(err, &said) {
				failure = &Failure{Class: said.Class, Message: said.Message, ResetAt: said.ResetAt}
			}
			s.failTurn(ctx, sessionID, turnID, failure)
		}
		return err
	})
}

// runtime returns the session's open runtime, opening it on first use. The caller holds l.mu.
// forTurn is the turn about to be handed to it, or "" when nothing is: only then may a process
// started with another reasoning effort be replaced, and only while it is doing nothing else.
func (s *Service) runtime(ctx context.Context, l *live, sessionID, forTurn string) (Runtime, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errf("not_found", "no such session")
	}
	return s.ensureRuntime(ctx, l, sess, forTurn)
}

func (s *Service) ensureRuntime(ctx context.Context, l *live, sess *Session, forTurn string) (Runtime, error) {
	if sess.ArchivedAt != nil {
		return nil, errf("conflict", "this session is complete; reopen it or send a message to continue")
	}
	if forTurn != "" && (sess.ActiveTurnID == nil || *sess.ActiveTurnID != forTurn) {
		return nil, errf("conflict", "this turn is no longer active")
	}
	adapter := s.adapter(sess.Harness, sess.Profile)
	if adapter == nil {
		return nil, errf("unavailable", "%s subscription profile %q is unavailable on this machine", sess.Harness, sess.Profile)
	}
	if sess.Agent != nil && s.Folder != nil {
		if _, err := s.Folder(sess.Cwd); err != nil {
			return nil, err
		}
	}
	if sess.Agent == nil && forTurn != "" && s.Folder != nil {
		turn, err := s.store.Turn(ctx, forTurn)
		if err != nil {
			return nil, err
		}
		if turn != nil && turn.Trigger == "scheduled" {
			if _, err := s.Folder(sess.Cwd); err != nil {
				return nil, err
			}
		}
	}
	effort := ""
	if sess.Effort != nil {
		effort = *sess.Effort
	}
	revision := ""
	if sess.Agent != nil {
		revision = sess.Agent.Revision
	}
	// Re-evaluate the switches for every launch, including a resumed chat's next idle turn.
	if s.LocalMCP != nil {
		sess.LocalMCP = s.LocalMCP()
	}
	if sess.Agent != nil && (s.PublicMCP == nil || s.PublicMCP()) {
		sess.MCPURL = s.MCPURL
	}
	localKey := strings.Join(append([]string{sess.MCPURL}, sess.LocalMCP...), "\x00")
	caps := adapter.Capabilities()
	fullAccess := sess.Mode == ModeFullAccess && !sess.Plan
	if caps.FullAccessAtStart && fullAccess {
		// Full-access mode is a launch flag on the process, so crossing into or out of it
		// replaces the process even when Outpost's own tools are not configured.
		localKey += "\x00" + ModeFullAccess
	} else if caps.ApprovalsAtStart && localKey != "" && sess.Mode == ModeFullAccess {
		// How Outpost's tools are configured for the process also says whether it may call
		// them all without asking, which only a session in full access may.
		localKey += "\x00" + ModeFullAccess
	}
	if caps.PlanAtStart && sess.Plan {
		localKey += "\x00plan"
	}
	if slices.Contains(caps.ModesAtStart, sess.Mode) {
		// The mode is a launch flag of the process, so a process started for another mode
		// cannot take it.
		localKey += "\x00mode:" + sess.Mode
	}
	if l.rt != nil {
		if revision == l.agentRevision && localKey == l.localMCP && (!caps.EffortAtStart || l.effort == effort) {
			return l.rt, nil
		}
		// Replacing the process ends whatever it is doing: a turn, a question or approval it is
		// waiting on, a task in the background. The new effort, or the new side of full access,
		// waits for a turn that starts with the process idle.
		busy := (sess.ActiveTurnID != nil && *sess.ActiveTurnID != forTurn) || sess.PendingRequest != nil || len(sess.BackgroundTasks) > 0
		if forTurn == "" || busy {
			return l.rt, nil
		}
		// What the process was started with has changed and it cannot take the change, so it
		// is replaced. The conversation is resumed by the new one; nothing the old one says
		// from here on is listened to.
		if err := l.stopRuntime(); err != nil {
			return nil, err
		}
	}
	if err := l.waitForExit(ctx); err != nil {
		return nil, err
	}
	// Both CLIs may assign an ID before the first prompt creates a transcript.
	// Only that empty conversation can be recreated if the CLI cannot resume it.
	history, err := s.store.hasNativeHistory(ctx, sess)
	if err != nil {
		return nil, err
	}
	sess.RequireResume = history
	if sess.Agent != nil {
		doc, err := s.store.agentDocument(ctx, sess.ID)
		if err != nil {
			return nil, err
		}
		sess.Instructions = fmt.Sprintf("%s\n\nOutpost home machine ID: %q\nPermanent session ID: %q\nAgent name: %s\nJob: %s\n\n%s", ClientNotes, s.HomeMachine, sess.ID, *sess.Title, sess.Agent.Job, doc)
		if sess.Agent.HistoryThrough > 0 && !history {
			sess.Instructions += "\n\nThis CLI conversation is new. Your earlier Outpost chat is still available. Use session_read on your permanent session for context before continuing earlier work."
		}
	}
	rt, err := adapter.Open(ctx, *sess)
	if timeout := (*StartTimeout)(nil); errors.As(err, &timeout) && forTurn != "" && s.RetryStart != nil && s.RetryStart() {
		// The first start after a reconnect or an update can be slow (signing in again,
		// starting MCP servers, updating itself) and the next one quick. Once only: a CLI that
		// hangs twice is not going to start on its own.
		s.Logf("session %s: %s did not start within %s; starting it once more", sess.ID, timeout.Harness, timeout.Wait)
		if rt, err = adapter.Open(ctx, *sess); errors.As(err, &timeout) {
			timeout.Tries = 2
		}
	}
	if err != nil {
		return nil, err
	}
	l.rt, l.effort, l.ended = rt, effort, 0
	l.agentRevision, l.localMCP = revision, localKey
	if err := s.noteDrift(ctx, l, sess); err != nil {
		s.Logf("session %s: %v", sess.ID, err)
	}
	go s.ingest(sess.ID, rt)
	return rt, nil
}

// planAnswer resolves a request in w. An answer for a sub-agent that asked is not sent from
// here: it is returned, for answerChild to deliver and record together with w.
func (s *Service) planAnswer(ctx context.Context, l *live, sess *Session, w *Write, args json.RawMessage, may Allowed) ([]func(), *childAnswer, error) {
	var a struct {
		RequestID string              `json:"requestId"`
		Decision  string              `json:"decision"`
		Answers   map[string][]string `json:"answers"`
		Feedback  string              `json:"feedback"`
	}
	_ = json.Unmarshal(args, &a)
	// What an answer says reaches the agent that asked, as any message does.
	a.Feedback = GuardAnswerTag(a.Feedback)
	for _, values := range a.Answers {
		for i := range values {
			values[i] = GuardAnswerTag(values[i])
		}
	}
	req, err := s.store.Request(ctx, a.RequestID)
	if err != nil {
		return nil, nil, err
	}
	if req == nil || req.SessionID != sess.ID {
		return nil, nil, errf("not_found", "no such request")
	}
	if req.Status != RequestPending {
		// First answer wins. The loser is told what was decided.
		return nil, nil, &Error{Code: "conflict", Message: "this request has already been " + req.Status, Resolution: req.Resolution}
	}
	if req.Answer == AnswerNone {
		return nil, nil, errf("conflict", "this request can no longer be answered")
	}
	if len(req.Options) > 0 && a.Decision != "" {
		ok := false
		for _, o := range req.Options {
			ok = ok || o.Decision == a.Decision
		}
		if !ok {
			return nil, nil, errf("invalid", "%q is not one of this request's options", a.Decision)
		}
	}
	now := time.Now().UTC()
	req.Status = RequestResolved
	req.Resolution = &Resolution{Decision: a.Decision, Answers: a.Answers, Feedback: a.Feedback, By: "user", At: now}
	// Who answered comes from the key the answer arrived under, never from its arguments: a
	// delegated key cannot pass its answer off as the person's.
	if may.Delegate != "" {
		req.Resolution.By, req.Resolution.Via = "delegate", may.Delegate
	}
	w.Changes = append(w.Changes, req)
	item, err := s.store.Item(ctx, req.ItemID)
	if err != nil {
		return nil, nil, err
	} else if item != nil {
		item.Status, item.EndedAt = ItemCompleted, &now
		if a.Decision == "decline" || a.Decision == "cancel" {
			item.Status = ItemDeclined
		}
		w.Changes = append(w.Changes, item)
	}
	if err := s.afterRequest(ctx, sess, w); err != nil {
		return nil, nil, err
	}
	if req.Answer == AnswerMessage {
		var parts []string
		for _, q := range req.Questions {
			if v := a.Answers[q.ID]; len(v) > 0 {
				parts = append(parts, q.Text+" "+strings.Join(v, ", "))
			}
		}
		if a.Feedback != "" {
			parts = append(parts, a.Feedback)
		}
		if len(parts) == 0 {
			// Dismissed with nothing to say: there is no message to send, so an ordinary
			// session's wake waiting behind this parked question may start now.
			next, err := s.startQueuedOrdinaryWake(ctx, sess, w)
			if err != nil {
				return nil, nil, err
			}
			if next != nil {
				return []func(){next}, nil, nil
			}
			return nil, nil, nil
		}
		in := TurnInput{MessageID: newID("itm"), Text: strings.Join(parts, "\n"), replyTo: req.ID}
		if item != nil && item.ParentItemID != nil {
			parent, err := s.store.Item(ctx, *item.ParentItemID)
			if err != nil {
				return nil, nil, err
			}
			if parent == nil || parent.Type != "subagent" || parent.SessionID != sess.ID {
				return nil, nil, errf("conflict", "the child that asked is no longer available")
			}
			return nil, &childAnswer{requestID: req.ID, card: parent, in: in}, nil
		}
		after, err := s.planSend(ctx, l, sess, w, in, "")
		return after, nil, err
	}
	if l.rt == nil {
		return nil, nil, errf("conflict", "the process that asked is no longer running")
	}
	rt, native := l.rt, req.NativeID
	return []func(){s.effectFor(w, sess.ID, "request.answer", map[string]string{"requestId": req.ID}, func(string) error {
		return rt.Answer(native, Answer{Decision: a.Decision, Answers: a.Answers, Feedback: a.Feedback})
	})}, nil, nil
}

// Stopping between turns dismisses the questions waiting in the parent conversation.
func (s *Service) dismissParked(ctx context.Context, sess *Session, w *Write) error {
	pending, err := s.store.Requests(ctx, sess.ID, true)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, r := range pending {
		if r.Answer != AnswerMessage {
			continue
		}
		item, err := s.store.Item(ctx, r.ItemID)
		if err != nil {
			return err
		}
		if item != nil && item.ParentItemID != nil {
			continue
		}
		r.Status, r.Resolution = RequestCancelled, &Resolution{By: "user", At: now}
		w.Changes = append(w.Changes, r)
		if item != nil && item.EndedAt == nil {
			item.Status, item.EndedAt = ItemDeclined, &now
			w.Changes = append(w.Changes, item)
		}
	}
	return s.afterRequest(ctx, sess, w)
}

// afterRequest updates the session and turn after a request has been resolved.
func (s *Service) afterRequest(ctx context.Context, sess *Session, w *Write) error {
	pending, err := s.pendingAfter(ctx, sess.ID, w)
	if err != nil {
		return err
	}
	sess.PendingRequest = nil
	parentWaiting := false
	for _, p := range pending {
		if sess.PendingRequest == nil {
			sess.PendingRequest = &PendingRef{ID: p.ID, Kind: p.Kind, CreatedAt: p.CreatedAt}
		}
		if sess.Status == StatusWaiting && !parentWaiting && (sess.ActiveTurnID == nil || p.Answer == AnswerLive) {
			item, err := s.store.Item(ctx, p.ItemID)
			if err != nil {
				return err
			}
			parentWaiting = item == nil || item.ParentItemID == nil
		}
	}
	if !parentWaiting && sess.Status == StatusWaiting {
		sess.Status = StatusIdle
		if sess.ActiveTurnID != nil {
			sess.Status = StatusRunning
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
	return status == ItemCompleted || status == ItemFailed || status == ItemInterrupted || status == ItemDeclined || status == ItemBlocked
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
		// A named agent keeps the model selected by its owner, including a harness default or alias.
		if ev.Model != nil && sess.Agent == nil {
			sess.Model = ev.Model
		}
		if ev.ContextUsage != nil {
			sess.ContextUsage = ev.ContextUsage
		}
		w.Changes = append(w.Changes, touch(sess))

	case EventRepository:
		var repo *wire.SessionRepository
		if gitops.ValidGitHubRepo(ev.GitHubRepository) {
			repo = &wire.SessionRepository{Github: &ev.GitHubRepository}
		} else if s.Repository != nil && ev.RepositoryDir != "" {
			repo = s.Repository(ctx, ev.RepositoryDir)
		}
		before := sess.repositoryTags()
		changed := sess.addRepository(repo)
		if ev.PullNumber > 0 && gitops.ValidGitHubRepo(ev.GitHubRepository) {
			changed = sess.notePullRequest(wire.SessionPullRequest{Repo: ev.GitHubRepository, Number: ev.PullNumber, State: publicationState(ev.PullAction)}) || changed
		}
		if !changed {
			return nil
		}
		w.Changes = append(w.Changes, sess)
		w.noteRepositoryTags(sess, before)

	case EventTurnStarted:
		turn, err := activeTurn()
		if err != nil || turn == nil {
			return err
		}
		changed := turn.Status == TurnStarting
		if changed {
			turn.Status = TurnRunning
		}
		if ev.NativeTurnID != "" && (turn.NativeID == nil || *turn.NativeID != ev.NativeTurnID) {
			turn.NativeID, changed = &ev.NativeTurnID, true
		}
		if changed {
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
		if u.Type == "assistant_message" && item != nil && item.Type == "request" {
			return nil // a replayed message delta cannot turn its question back into text
		}
		if item == nil && (u.Type == "unknown" || u.Type == "notice") && sess.ActiveTurnID == nil {
			// A notice or unrecognised message between turns belongs to the last turn, or, from a
			// sub-agent working in the background, to that sub-agent.
			var parent *Item
			if u.ParentKey != "" {
				if parent, err = s.itemByKey(ctx, l, sessionID, u.ParentKey); err != nil {
					return err
				}
			}
			turnID := ""
			if parent != nil {
				turnID = parent.TurnID
			} else {
				turns, err := s.store.Turns(ctx, sessionID)
				if err != nil || len(turns) == 0 {
					return err
				}
				turnID = turns[len(turns)-1].ID
			}
			l.itemOrd++
			item = &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turnID, Ordinal: l.itemOrd, StartedAt: now, NativeID: &u.Key}
			if parent != nil {
				item.ParentItemID = &parent.ID
			}
			l.keys[u.Key] = item.ID
		}
		if item == nil {
			var parent *Item
			if u.ParentKey != "" {
				if parent, err = s.itemByKey(ctx, l, sessionID, u.ParentKey); err != nil {
					return err
				}
			}
			var turnID string
			if sess.ActiveTurnID == nil && parent != nil {
				// A step inside work that outlived its turn (a sub-agent in the background) goes
				// with that work. It is not the agent starting a turn of its own.
				turnID = parent.TurnID
			} else {
				turn, err := activeTurn()
				if err != nil || turn == nil {
					return err
				}
				turnID = turn.ID
			}
			l.itemOrd++
			item = &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turnID, Ordinal: l.itemOrd, StartedAt: now, NativeID: &u.Key}
			l.keys[u.Key] = item.ID
			if parent != nil {
				item.ParentItemID = &parent.ID
			}
			if sess.Status == StatusStarting {
				sess.Status = StatusRunning
			}
			w.Changes = append(w.Changes, touch(sess))
		}
		item.Type, item.Status, item.Body = u.Type, cmp.Or(u.Status, ItemRunning), u.Body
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
		} else if item.Type == "subagent" && !terminal(item.Status) {
			// A later message can put the same sub-agent back to work.
			item.EndedAt = nil
		}
		if item.Status == ItemCompleted && (item.Type == "file_change" || item.Type == "command") {
			before := sess.repositoryTags()
			if s.recordEdits(ctx, sess, item, nil) || sess.recordPullCommand(item) {
				w.Changes = append(w.Changes, sess)
				w.noteRepositoryTags(sess, before)
			}
		}
		w.Changes = append(w.Changes, item)

	case EventRequestOpened:
		r := ev.Request
		if r == nil || r.Key == "" {
			return nil
		}
		var item *Item
		if r.Answer == AnswerMessage {
			// The message may already have streamed. Complete the same row as a
			// question, including when Codex repeats its completion after an answer.
			item, err = s.itemByKey(ctx, l, sessionID, r.Key)
			if err != nil || item != nil && item.Type == "request" {
				return err
			}
		}
		var parent *Item
		if r.ParentKey != "" {
			parent, err = s.itemByKey(ctx, l, sessionID, r.ParentKey)
			if err != nil || parent == nil && r.Answer == AnswerMessage {
				return err
			}
		}
		var turnID string
		if item != nil {
			turnID = item.TurnID
			if item.ParentItemID == nil && sess.ActiveTurnID == nil {
				sess.Status = StatusWaiting
			}
		} else if parent != nil {
			turnID = parent.TurnID
		} else {
			turn, err := activeTurn()
			if err != nil || turn == nil {
				return err
			}
			turnID = turn.ID
			if r.Answer != AnswerMessage {
				turn.Status, sess.Status = TurnWaiting, StatusWaiting
				w.Changes = append(w.Changes, turn)
			}
		}
		req := &Request{ID: newID("req"), SessionID: sessionID, TurnID: turnID, NativeID: r.Key, Kind: r.Kind, Status: RequestPending, Title: r.Title,
			Detail: r.Detail, Options: r.Options, Questions: r.Questions, Answer: cmp.Or(r.Answer, AnswerLive), CreatedAt: now}
		if len(req.Detail) == 0 {
			req.Detail = json.RawMessage(`{}`)
		}
		if len(req.Detail) > MaxItemBody {
			// Like an item's body: every message that carries a request has to fit the
			// transport, so an oversized detail is recorded as omitted.
			s.Logf("session %s: a %s request's detail of %d bytes was dropped", sessionID, r.Kind, len(req.Detail))
			req.Detail = body(map[string]any{"omitted": true, "bytes": len(req.Detail)})
		}
		if req.Options == nil {
			req.Options = []Option{}
		}
		if req.Questions == nil {
			req.Questions = []Question{}
		}
		if item == nil {
			l.itemOrd++
			item = &Item{ID: newID("itm"), SessionID: sessionID, TurnID: turnID, Ordinal: l.itemOrd, StartedAt: now}
			if r.Answer == AnswerMessage {
				item.NativeID = &r.Key
			}
		}
		item.Type, item.Status, item.EndedAt = "request", ItemWaiting, nil
		item.Body = body(map[string]string{"requestId": req.ID})
		if parent != nil {
			item.ParentItemID = &parent.ID
		}
		req.ItemID = item.ID
		if sess.PendingRequest == nil {
			sess.PendingRequest = &PendingRef{ID: req.ID, Kind: req.Kind, CreatedAt: now}
		}
		w.Changes = append(w.Changes, req, item, touch(sess))

	case EventRequestClosed:
		req, err := s.store.RequestByNative(ctx, sessionID, ev.RequestKey)
		if err != nil || req == nil || req.Status != RequestPending {
			return err
		}
		req.Status = cmp.Or(ev.Outcome, RequestCancelled)
		req.Resolution = &Resolution{By: "harness", At: now}
		w.Changes = append(w.Changes, req)
		if item, err := s.store.Item(ctx, req.ItemID); err != nil {
			return err
		} else if item != nil {
			item.Status, item.EndedAt = ItemInterrupted, &now
			w.Changes = append(w.Changes, item)
		}
		if err := s.afterRequest(ctx, sess, &w); err != nil {
			return err
		}
		if f, err := s.startQueuedOrdinaryWake(ctx, sess, &w); err != nil {
			return err
		} else if f != nil {
			after = append(after, f)
		}

	case EventTasks:
		tasks := ev.Tasks
		for i := range tasks {
			if tasks[i].Key == "" {
				continue
			}
			if item, err := s.itemByKey(ctx, l, sess.ID, tasks[i].Key); err != nil {
				return err
			} else if item != nil {
				tasks[i].ItemID = item.ID
				if tasks[i].Kind == "command" && item.Type == "command" && !terminal(item.Status) {
					var command map[string]any
					if json.Unmarshal(item.Body, &command) == nil && command["background"] != true {
						command["background"] = true
						item.Body = body(command)
						w.Changes = append(w.Changes, item)
					}
				}
			}
		}
		// A task starting or ending is news; its progress only updates the list.
		before := taskStates(sess)
		if again := sess.reused(tasks); len(again) > 0 {
			// The output kept under a reused id was the old task's.
			if err := s.store.DropTaskOutput(ctx, sess.ID, slices.Collect(maps.Keys(again))); err != nil {
				return err
			}
		}
		sess.setRunning(tasks)
		if taskStates(sess) == before {
			w.Changes = append(w.Changes, sess)
		} else {
			w.Changes = append(w.Changes, touch(sess))
		}

	case EventTaskEnded:
		if ev.TaskEnd == nil {
			break
		}
		itemID := ""
		if ev.TaskEnd.Key != "" {
			if item, err := s.itemByKey(ctx, l, sess.ID, ev.TaskEnd.Key); err != nil {
				return err
			} else if item != nil {
				itemID = item.ID
			}
		}
		if s.noteTaskEnd(sess, *ev.TaskEnd, itemID, now) {
			w.Changes = append(w.Changes, touch(sess))
		}

	case EventTaskOutput:
		// Kept beside the session, not in it: output is read when asked for (session.taskOutput),
		// and is not sent to everyone watching the session as it arrives.
		if ev.TaskOutput != nil && sess.hasTask(ev.TaskOutput.ID) {
			if err := s.store.AppendTaskOutput(ctx, sess.ID, *ev.TaskOutput); err != nil {
				return err
			}
		}

	case EventTurnEnded, EventExit:
		exited := ev.Kind == EventExit
		if !exited {
			l.ended++
		}
		if exited {
			l.rt = nil
			// What it left running went with it, and said nothing of how it ended.
			if len(sess.BackgroundTasks) > 0 {
				sess.retireAll()
				w.Changes = append(w.Changes, touch(sess))
			}
		}
		if sess.ActiveTurnID == nil {
			if exited {
				// Nothing the process left running can still be running: a sub-agent it was
				// keeping in the background went with it.
				if err := s.closeItems(ctx, sess, &w, TurnInterrupted, true); err != nil {
					return err
				}
				w.Changes = append(w.Changes, touch(sess))
			}
			break
		}
		status := cmp.Or(ev.Status, TurnInterrupted)
		endedTurn := *sess.ActiveTurnID
		if l.handoffTurn == endedTurn {
			l.handoffTurn = ""
			if !exited && status == TurnCompleted {
				after = append(after, func() { s.completeHandoff(sessionID, endedTurn) })
			}
		}
		if err := s.settle(ctx, sess, &w, status, ev.Failure, ev.Usage, exited); err != nil {
			return err
		}
		if !exited && len(ev.Steered) > 0 {
			// Messages steered in too late: the harness answers them next, by itself, so they
			// get the turn that is coming, and the queue waits behind it.
			if err := s.missedSteers(ctx, l, sess, &w, ev.Steered, now); err != nil {
				return err
			}
			break
		}
		// A message that was waiting behind this turn goes next, however the turn ended: left
		// queued with nothing running, it would never be sent, and the next message would go
		// ahead of it.
		f, err := s.startQueued(ctx, sess, &w)
		if err != nil {
			return err
		} else if f != nil {
			after = append(after, f)
		}
		// A worker session that settled into idle without another turn starting immediately has
		// unseen output for the owner until they view it.
		if f == nil && !exited && sess.Agent == nil && sess.ArchivedAt == nil && sess.Status == StatusIdle && (status == TurnCompleted || status == TurnInterrupted) {
			settledAt := time.Now().UTC()
			sess.Unread = true
			sess.UnreadSeq++
			sess.UnreadAt = &settledAt
			preview := previewFromChanges(w.Changes, endedTurn)
			if preview == "" {
				preview = s.store.latestReplyPreview(ctx, sess.ID, endedTurn)
			}
			if preview != "" {
				sess.LastMessagePreview = preview
			}
		}
		if !exited {
			ordinal, started := l.turnOrd, f != nil
			after = append(after, func() { s.compactTurnEnded(context.Background(), sessionID, endedTurn, status, ordinal, started) })
		}
	}
	if (ev.Kind == EventTasks || ev.Kind == EventTaskEnded) && len(sess.BackgroundTasks) == 0 {
		if f, err := s.startQueuedOrdinaryWake(ctx, sess, &w); err != nil {
			return err
		} else if f != nil {
			after = append(after, f)
		}
	}
	if len(w.Changes) == 0 {
		return nil
	}
	if _, err := s.commit(ctx, w); err != nil {
		return err
	}
	for _, f := range after {
		l.effects.push(f)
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

// settle ends the session's active turn. Background work and questions that take
// a message can remain open after the turn completes.
func (s *Service) settle(ctx context.Context, sess *Session, w *Write, status string, failure *Failure, usage *Usage, exited bool) error {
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
	sess.ActiveTurnID, sess.Status, sess.LastError = nil, StatusIdle, nil
	if status == TurnFailed {
		sess.Status, sess.LastError = StatusFailed, failure
	}
	if err := s.closeItems(ctx, sess, w, status, exited); err != nil {
		return err
	}
	w.Changes = append(w.Changes, touch(sess))
	return nil
}

// closeItems ends the session's open items as a turn that ended with status leaves them. An
// item marked "background":true (a sub-agent, a background shell command, a monitor: any tool
// whose work outlives its call) is left alone unless the process is gone (exited); its adapter
// ends it when its work does.
func (s *Service) closeItems(ctx context.Context, sess *Session, w *Write, status string, exited bool) error {
	now := time.Now().UTC()
	open, err := s.store.OpenItems(ctx, sess.ID)
	if err != nil {
		return err
	}
	requests, err := s.store.Requests(ctx, sess.ID, true)
	if err != nil {
		return err
	}
	kept := map[string]bool{}
	// A completed turn leaves asynchronous questions answerable. An idle
	// process exiting also leaves the parent's conversation resumable.
	messageQuestions := map[string]bool{}
	if status == TurnCompleted || sess.Status == StatusWaiting {
		for _, r := range requests {
			if r.Answer == AnswerMessage {
				messageQuestions[r.ItemID] = true
			}
		}
	}
	for _, item := range open { // ordinal order, so a child's card precedes its steps
		if messageQuestions[item.ID] && (!exited || item.ParentItemID == nil) {
			kept[item.ID] = true
			if item.ParentItemID == nil {
				sess.Status = StatusWaiting
			}
			continue
		}
		if !exited && (bytes.Contains(item.Body, []byte(`"background":true`)) || item.ParentItemID != nil && kept[*item.ParentItemID]) {
			kept[item.ID] = true
			continue
		}
		item.Status, item.EndedAt = ItemInterrupted, &now
		if status == TurnCompleted && item.Type != "request" && !exited {
			item.Status = ItemCompleted
		}
		w.Changes = append(w.Changes, item)
	}
	sess.PendingRequest = nil
	for _, r := range requests {
		if kept[r.ItemID] {
			if sess.PendingRequest == nil {
				sess.PendingRequest = &PendingRef{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt}
			}
			continue
		}
		r.Status, r.Answer = RequestCancelled, AnswerNone
		r.Resolution = &Resolution{By: "host", At: now}
		w.Changes = append(w.Changes, r)
	}
	return nil
}

// startQueuedOrdinaryWake unblocks an ordinary session whose head queued turn is a
// scheduled wake that was held behind a parked human question. Named sessions and ordinary
// user-only queues keep their existing dismiss/close behaviour.
func (s *Service) startQueuedOrdinaryWake(ctx context.Context, sess *Session, w *Write) (func(), error) {
	if sess.ActiveTurnID != nil || sess.Status != StatusIdle {
		return nil, nil
	}
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil || len(queued) == 0 || queued[0].Trigger != "scheduled" {
		return nil, err
	}
	if sess.Agent != nil {
		var n int
		if err := s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE turn_id=?", queued[0].ID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, nil
		}
	}
	return s.startQueued(ctx, sess, w)
}

// startQueued promotes the oldest queued turn, if there is one. A queued turn with nothing to
// send (its message is missing) is failed, never handed over empty, and the next one is tried.
func (s *Service) startQueued(ctx context.Context, sess *Session, w *Write) (func(), error) {
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil {
		return nil, err
	}
	for _, turn := range queued {
		in, err := s.turnInput(ctx, turn)
		if err != nil {
			return nil, err
		}
		named, allowed, err := s.namedQueuedAllowed(ctx, sess, turn, w)
		if err != nil {
			return nil, err
		}
		if named && !allowed {
			if turn.Status == TurnInterrupted {
				continue
			}
			return nil, nil
		}
		now := time.Now().UTC()
		if empty(in) {
			turn.Status, turn.EndedAt = TurnFailed, &now
			turn.Failure = &Failure{Class: "unknown", Message: "This message was lost before it could be sent."}
			w.Changes = append(w.Changes, turn)
			continue
		}
		if sess.Agent == nil && in.Scheduled {
			parked, err := s.hasParkedParentQuestion(ctx, sess, w)
			if err != nil {
				return nil, err
			}
			if parked {
				return nil, nil
			}
		}
		if !named {
			if _, err := s.answerParked(ctx, sess, w, in); err != nil {
				return nil, err
			}
		}
		if turn.Trigger == answerTrigger {
			if err := s.answersDelivered(ctx, w, turn.ID); err != nil {
				return nil, err
			}
		}
		turn.Status, turn.StartedAt = TurnStarting, now
		sess.Status, sess.ActiveTurnID, sess.LastError = StatusStarting, &turn.ID, nil
		w.Changes = append(w.Changes, turn, touch(sess))
		return s.startTurn(w, sess.ID, turn.ID, in), nil
	}
	return nil, nil
}

// turnInput is what a turn hands the harness: a continuation's standing prompt, or the user
// message the turn was made for, looked up by the turn (not in a window of recent items, which
// a long running turn ahead of it can push the message out of).
func (s *Service) turnInput(ctx context.Context, turn *Turn) (TurnInput, error) {
	if turn.Trigger == "continuation" {
		return TurnInput{Text: ContinuationPrompt}, nil
	}
	if turn.Trigger == answerTrigger {
		// Every answer that joined the turn, as one input. The blocks are the machine's own.
		items, err := s.store.TurnMessages(ctx, turn.ID)
		if err != nil || len(items) == 0 {
			return TurnInput{}, err
		}
		blocks := make([]string, 0, len(items))
		for _, item := range items {
			blocks = append(blocks, messageText(item))
		}
		return TurnInput{MessageID: items[0].ID, Text: strings.Join(blocks, "\n\n"), Scheduled: true, answer: true}, nil
	}
	item, err := s.store.TurnMessage(ctx, turn.ID)
	if err != nil || item == nil {
		return TurnInput{}, err
	}
	var b struct {
		Text        string   `json:"text"`
		Images      []string `json:"images"`
		ReplyTo     string   `json:"replyTo"`
		ChildItemID string   `json:"childItemId"`
	}
	_ = json.Unmarshal(item.Body, &b)
	// Only a turn of answers carries the machine's answer block, however its message was kept.
	return TurnInput{MessageID: item.ID, Text: GuardAnswerTag(b.Text), Images: b.Images, replyTo: b.ReplyTo, childRelay: b.ChildItemID != "", Scheduled: turn.Trigger == "scheduled"}, nil
}

func empty(in TurnInput) bool { return strings.TrimSpace(in.Text) == "" && len(in.Images) == 0 }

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
	if err := s.settle(ctx, sess, &w, TurnFailed, failure, nil, false); err != nil {
		return
	}
	// The next message still goes; it may well fail the same way, but it is not left behind.
	next, err := s.startQueued(ctx, sess, &w)
	if err != nil {
		return
	}
	if _, err := s.commit(ctx, w); err == nil && next != nil {
		l.effects.push(next)
	}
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
