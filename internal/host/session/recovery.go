package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Recover puts the record straight after the agent was restarted: the harness processes are
// gone, so nothing can still be running. Effects tied to those processes are cancelled, in the
// same transaction as what recovery decides about the turn they were for, and a prompt is
// never run twice: one that never left is sent again; one that may have reached the harness
// is not, and its turn ends with a notice saying so.
func (s *Service) Recover(ctx context.Context) error {
	effects, err := s.store.PendingEffects(ctx)
	if err != nil {
		return err
	}
	bySession := map[string][]Effect{}
	for _, e := range effects {
		bySession[e.SessionID] = append(bySession[e.SessionID], e)
	}
	sessions, err := s.store.Sessions(ctx)
	if err != nil {
		return err
	}
	var version int
	if err := s.store.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	for _, sess := range sessions {
		repos := s.Repository != nil && sess.Repositories == nil
		pulls := version == 0 && len(sess.PullRequests) == 0
		if repos || pulls {
			if err := s.restoreTags(ctx, sess, repos, pulls); err != nil {
				return err
			}
		}
		if err := s.recoverSession(ctx, sess, bySession[sess.ID]); err != nil {
			return err
		}
		delete(bySession, sess.ID)
	}
	if version == 0 {
		if _, err := s.store.db.ExecContext(ctx, "PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	var orphans Write // effects of sessions that are gone
	for _, list := range bySession {
		for _, e := range list {
			orphans.Finish = append(orphans.Finish, Finished{ID: e.ID, Status: EffectCancelled})
		}
	}
	if len(orphans.Finish) > 0 {
		if _, err := s.commit(ctx, orphans); err != nil {
			return err
		}
	}
	// Only now, with the outbox read, is anything dropped from it.
	s.maintaining.Do(func() { go s.maintain() })
	s.tidyStarting.Do(s.startTidy)
	return nil
}

// retention is what the store keeps. A subscriber is caught up by replay only while it has
// missed at most replayMaxEvents of its session's events (more and it gets a snapshot), so
// older ones are never read again; a retry comes within minutes, not days.
var retention = Retention{Events: 7 * 24 * time.Hour, PerSession: replayMaxEvents + 1, Receipts: 3 * 24 * time.Hour, Outbox: 24 * time.Hour, Notes: InboxNoteTTL, ReadNotes: InboxReadTTL}

const pruneEvery = time.Hour

// maintain prunes the store now and then every pruneEvery, until the service is closed.
func (s *Service) maintain() {
	for !s.closing.Load() {
		now := time.Now()
		s.lane.Lock() // between commits, so a subscriber never sees the log move under it
		prunedNotes, noteErr := s.store.PruneInboxNotes(context.Background(), retention.Notes, retention.ReadNotes, now)
		// Questions are kept as notes are: a closed one as long as a read note, any as long as a note.
		prunedQuestions, questionErr := s.store.PruneQuestions(context.Background(), retention.Notes, retention.ReadNotes, now)
		r := retention
		r.Notes = 0
		r.ReadNotes = 0
		err := s.store.Prune(context.Background(), r, now)
		if err == nil {
			err = s.store.pruneScheduleRuns(context.Background(), now)
		}
		s.lane.Unlock()
		if len(prunedNotes) > 0 {
			events := make([]InboxEvent, 0, len(prunedNotes))
			for _, id := range prunedNotes {
				events = append(events, InboxEvent{Type: wire.InboxEventTypeNoteRemoved, ID: id})
			}
			s.inbox.publish(events...)
		}
		s.questionsGone(prunedQuestions)
		if noteErr != nil && !s.closing.Load() {
			s.Logf("sessions: pruning inbox notes: %v", noteErr)
		}
		if questionErr != nil && !s.closing.Load() {
			s.Logf("sessions: pruning questions: %v", questionErr)
		}
		if err != nil && !s.closing.Load() {
			s.Logf("sessions: pruning the store: %v", err)
		}
		time.Sleep(pruneEvery)
	}
}

// What recovery tells the user when it cannot know what became of something they sent.
const (
	noticeMaybeSent  = "This machine restarted just as your message was handed to the agent, so it may or may not have started on it. Check before sending it again."
	noticeAnswerLost = "This machine restarted before your answer reached the agent, so it was not applied and the turn was stopped. Send a message to carry on."
)

// parkable says whether a request outlives the process that asked: only a question, whose
// answer goes in as a message.
func parkable(r *Request) bool { return r.Kind == "question" }

// noticeRequestsLost says which requests a restart closed, and what to do now.
func noticeRequestsLost(lost []*Request) string {
	var what []string
	seen := map[string]bool{}
	for _, r := range lost {
		w := map[string]string{"command": "approve a command", "file_change": "approve a file change", "tool": "approve a tool call",
			"elicitation": "answer a tool server", "plan": "review its plan"}[r.Kind]
		if w == "" {
			w = "decide something"
		}
		if !seen[w] {
			seen[w] = true
			what = append(what, w)
		}
	}
	list := strings.Join(what, ", ")
	if n := len(what); n > 1 {
		list = strings.Join(what[:n-1], ", ") + " and " + what[n-1]
	}
	return "This machine restarted while the agent was waiting for you to " + list + ". The agent's process stopped with it, " +
		"so that can no longer be answered. Send a message to carry on; the agent asks again if it still needs to."
}

func (s *Service) recoverSession(ctx context.Context, sess *Session, effects []Effect) error {
	if p := sess.Preparation; p != nil {
		if p.stopped() {
			return nil
		}
		var cleanupErr error
		if p.GitHub != "" {
			if s.DiscardGitHub != nil {
				cleanupErr = s.DiscardGitHub(ctx, p.GitHub, p.Branch, p.Key)
			}
		} else if s.DiscardPreparation != nil {
			cleanupErr = s.DiscardPreparation(ctx, sess.Cwd, p.Branch, p.Key)
		}
		if cleanupErr != nil {
			p.Phase, p.Error, sess.Status = "failed", "Setup stopped. "+cleanupErr.Error(), StatusFailed
		} else if p.Phase == "cancelling" {
			p.Phase = "cancelled"
			sess.Status = StatusIdle
		} else {
			p.Phase = "failed"
			p.Error = "The host restarted during setup. Your draft is saved."
			sess.Status = StatusFailed
		}
		_, err := s.commit(ctx, Write{Changes: []any{touch(sess)}})
		return err
	}
	var withdrawTokens []string
	defer func() { s.withdraw(ctx, withdrawTokens...) }()
	if sess.ArchivedAt != nil {
		s.wakeMu.Lock()
		defer s.wakeMu.Unlock()
	}
	l := s.session(sess.ID)
	l.mu.Lock()
	defer l.mu.Unlock()
	pending, err := s.store.Requests(ctx, sess.ID, true)
	if err != nil {
		return err
	}
	open, err := s.store.OpenItems(ctx, sess.ID)
	if err != nil {
		return err
	}
	queued, err := s.store.TurnsWithStatus(ctx, sess.ID, TurnQueued)
	if err != nil {
		return err
	}
	var pendingWakes []string
	if sess.ArchivedAt != nil {
		if pendingWakes, err = s.store.wakeTokens(ctx, sess.ID); err != nil {
			return err
		}
	}
	// An idle session can still have something open: a sub-agent its process was keeping in the
	// background, which went with the process, or messages queued with nothing running.
	if sess.ActiveTurnID == nil && len(pending) == 0 && len(sess.BackgroundTasks) == 0 && !isActive(sess) &&
		len(open) == 0 && len(queued) == 0 && len(effects) == 0 && len(pendingWakes) == 0 {
		return nil
	}
	if err := l.load(ctx, s.store, sess.ID); err != nil {
		return err
	}
	var w Write
	if sess.ArchivedAt != nil {
		// Older hosts archived without stopping work. A completed session must never resend
		// a pending prompt, pick up queued work, or keep pending wakes when this host starts.
		if err := s.planComplete(ctx, l, sess, &w); err != nil {
			return err
		}
		if _, err := s.commit(ctx, w); err != nil {
			return err
		}
		withdrawTokens = pendingWakes
		return nil
	}
	now := time.Now().UTC()

	// What the dead process was given, or was about to be.
	var start *Effect       // the active turn's hand-over
	var unanswered []string // requests answered here whose answer may never have reached the harness
	for i, e := range effects {
		if e.ProcessBound {
			w.Finish = append(w.Finish, Finished{ID: e.ID, Status: EffectCancelled})
		}
		var p struct {
			TurnID    string `json:"turnId"`
			RequestID string `json:"requestId"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		switch e.Kind {
		case "turn.start":
			// A row from before payloads said which turn is taken to be the active one's.
			if sess.ActiveTurnID != nil && (p.TurnID == "" || p.TurnID == *sess.ActiveTurnID) {
				start = &effects[i]
			}
		case "request.answer":
			if p.RequestID != "" {
				unanswered = append(unanswered, p.RequestID)
			}
		case "subagent.send":
			if err := s.recoverChildSend(ctx, l, sess, e, &w); err != nil {
				return err
			}
		}
	}

	// What can still be answered stays open, and the session keeps waiting on the person for
	// it. Nothing either harness has open survives its process: Claude Code's permission
	// prompts are control requests on its stdin, Codex's are JSON-RPC calls from its
	// app-server, and both resume only the conversation. A question's answer still means
	// something as a message in that conversation; an approval, a plan or a tool server's
	// form does not (the call it was for is gone), so those are closed, with a notice.
	var keep *PendingRef
	var lost []*Request
	for _, r := range pending {
		item, err := s.store.Item(ctx, r.ItemID)
		if err != nil {
			return err
		}
		if parkable(r) && item != nil && item.ParentItemID == nil {
			// A parent question can still be answered by sending a parent message.
			// A child request belongs to the native process that opened it.
			r.Answer = AnswerMessage
			if keep == nil {
				keep = &PendingRef{ID: r.ID, Kind: r.Kind, CreatedAt: r.CreatedAt}
			}
		} else {
			r.Status, r.Answer = RequestExpired, AnswerNone
			r.Resolution = &Resolution{By: "host", At: now}
			if item != nil {
				item.Status, item.EndedAt = ItemInterrupted, &now
				w.Changes = append(w.Changes, item)
			}
			lost = append(lost, r)
		}
		w.Changes = append(w.Changes, r)
	}
	if len(lost) > 0 {
		l.itemOrd++
		w.Changes = append(w.Changes, &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: lost[0].TurnID, Ordinal: l.itemOrd, Type: "notice",
			Status: ItemCompleted, StartedAt: now, EndedAt: &now, Body: body(map[string]string{"text": noticeRequestsLost(lost), "tone": "danger"})})
	}
	// An answer recorded as given but perhaps never delivered: the request it was for is gone
	// with the process, so the card says it was not applied rather than showing it as done.
	for _, id := range unanswered {
		r, err := s.store.Request(ctx, id)
		if err != nil {
			return err
		}
		if r == nil {
			continue
		}
		r.Status, r.Answer = RequestExpired, AnswerNone
		if item, err := s.store.Item(ctx, r.ItemID); err != nil {
			return err
		} else if item != nil {
			item.Status = ItemInterrupted
			w.Changes = append(w.Changes, item)
		}
		w.Changes = append(w.Changes, r)
	}

	scheduleUnknown := sess.LastError != nil && sess.LastError.Class == "outcome_unknown"
	namedRecovery := scheduleUnknown
	var resume *Turn  // the turn that was cut short and is worth continuing
	var resend func() // the active turn's prompt, which never left
	if sess.ActiveTurnID != nil {
		turn, err := s.store.Turn(ctx, *sess.ActiveTurnID)
		if err != nil {
			return err
		}
		if turn != nil {
			var named int
			if err := s.store.db.QueryRowContext(ctx, "SELECT count(*) FROM schedule_runs WHERE turn_id=?", turn.ID).Scan(&named); err != nil {
				return err
			}
			notice := ""
			deferred := false
			switch {
			case named > 0:
				namedRecovery = true
				if turn.Status == TurnStarting && start != nil && start.Status == EffectPending {
					// It never reached the harness. Dispatch only after current grants are installed.
					deferred = true
					turn.Status, turn.EndedAt = TurnQueued, nil
				} else {
					scheduleUnknown = true
					notice = "The host restarted during this scheduled run. Check its conversation and external results before retrying."
					turn.Failure = &Failure{Class: "outcome_unknown", Message: notice}
				}
			case turn.Status == TurnStarting && start != nil && start.Status == EffectPending:
				// The prompt never reached the harness, so nothing can have happened: it is
				// handed over again, in the write that cancels the first attempt.
				in, err := s.turnInput(ctx, turn)
				if err != nil {
					return err
				}
				resend = s.startTurn(&w, sess.ID, turn.ID, in)
			case len(unanswered) > 0:
				notice = noticeAnswerLost
			case turn.Status == TurnStarting:
				// Handed over, or perhaps handed over, but the harness never said it started.
				notice = noticeMaybeSent
			default:
				ok, err := s.continuable(ctx, sess, turn, len(pending))
				if err != nil {
					return err
				}
				if ok {
					resume = turn
				}
			}
			if resend == nil {
				if !deferred {
					turn.Status, turn.EndedAt = TurnInterrupted, &now
				}
				w.Changes = append(w.Changes, turn)
			}
			if notice != "" {
				l.itemOrd++
				w.Changes = append(w.Changes, &Item{ID: newID("itm"), SessionID: sess.ID, TurnID: turn.ID, Ordinal: l.itemOrd, Type: "notice",
					Status: ItemCompleted, StartedAt: now, EndedAt: &now, Body: body(map[string]string{"text": notice, "tone": "danger"})})
			}
		}
	}
	for _, item := range open {
		if item.Type == "request" {
			continue // handled with its request above
		}
		item.Status, item.EndedAt = ItemInterrupted, &now
		w.Changes = append(w.Changes, item)
	}
	sess.PendingRequest = keep
	sess.retireAll()
	if resend == nil {
		// Waiting, with no turn, while a question is left to answer: the session still needs
		// the person, and says so.
		sess.ActiveTurnID, sess.Status = nil, StatusIdle
		if keep != nil {
			sess.Status = StatusWaiting
		}
	}
	if scheduleUnknown {
		sess.LastError = &Failure{Class: "outcome_unknown", Message: "A scheduled run was interrupted by a host restart. Check its results before continuing."}
		if keep == nil {
			sess.Status = StatusFailed
		}
	}
	w.Changes = append(w.Changes, touch(sess))
	if _, err := s.commit(ctx, w); err != nil {
		l.loaded = false
		return err
	}
	if namedRecovery {
		return nil
	}
	if resend != nil {
		l.effects.push(resend)
		return nil
	}
	if resume == nil && len(queued) == 0 {
		return nil
	}

	// A second write, so the interruption and the pick-up are two things a client sees.
	var w2 Write
	var run func()
	if resume == nil {
		// A message that was waiting behind the turn cut short.
		if run, err = s.startQueued(ctx, sess, &w2); err != nil {
			return err
		}
	} else {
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
	if len(w2.Changes) == 0 {
		return nil
	}
	if _, err := s.commit(ctx, w2); err != nil {
		l.loaded = false
		return err
	}
	if run != nil {
		l.effects.push(run)
	}
	return nil
}

// ContinuationPrompt is what a harness is told when a turn is picked up after a restart. The
// caution in it is the point: nothing in flight is ever replayed.
const ContinuationPrompt = "Your previous turn stopped before it finished. Anything it started, such as a command, may " +
	"have completed or may still be running. Before redoing anything that changes state, check that it did " +
	"not already happen and is not still running; if you cannot tell, say so rather than redo it. Then carry on."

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
