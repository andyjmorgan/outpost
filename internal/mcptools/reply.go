package mcptools

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// ReplyWatch is session_start's reply on outpost-local (docs/contract.md, section 13): the
// calling session hears once, as an agent-message, when the session it started finishes its
// first assignment, fails or stalls. The watch runs in the caller's own agent, which polls the
// started session wherever it is (this machine or another the account reaches) and delivers to
// the caller on this machine. It is kept in memory: an agent restart forgets it.
type ReplyWatch struct {
	// Enabled is the account's Session replies switch (Labs). Off, reply is refused and
	// outpost-local leaves it out of session_start's schema.
	Enabled func() bool
	// Go runs a watch for as long as the agent runs; ctx ends when the agent stops.
	Go func(run func(ctx context.Context))
	// Poll is how often the started session is read (default 15s).
	Poll time.Duration
	// Stall is how long a session may go on working (or waiting on the user) without visible
	// progress before the caller is told it has stalled (default 30m).
	Stall time.Duration
	// Limit is how long a watch lasts at most (default 24h); then it ends quietly.
	Limit time.Duration
	// Logf, when set, hears what a watch could not do.
	Logf func(format string, args ...any)
}

// The outcomes a reply reports, as the block's outcome attribute.
const (
	OutcomeDone    = "done"
	OutcomeFailed  = "failed"
	OutcomeStalled = "stalled"
)

const (
	defaultReplyPoll  = 15 * time.Second
	defaultReplyStall = 30 * time.Minute
	defaultReplyLimit = 24 * time.Hour
	// replyMaxText is the longest final text a reply carries, in runes.
	replyMaxText = 2000
)

// errReplyOff: reply was asked for where it is not on.
var errReplyOff = errors.New("reply needs Session replies, turned on in Outpost Preferences → Labs, and a session calling through outpost-local")

// replyOn says whether this server may take a reply now.
func (s *Tools) replyOn() bool {
	return s.Reply != nil && s.Reply.Go != nil && s.Reply.Enabled != nil && s.Reply.Enabled() && s.LocalTarget != nil
}

// replyTarget is a watch: the started session and the caller it reports to.
type replyTarget struct {
	u                       Caller
	machine, machineName    string
	session                 string
	callerMachine, callerID string
}

// watchReply starts a watch on a session just started for the calling session.
func (s *Tools) watchReply(u Caller, h relayHost, session string) {
	callerMachine, callerID, ok := s.LocalTarget()
	if !ok || callerMachine == "" || callerID == "" {
		return
	}
	t := replyTarget{u: u, machine: h.ID, machineName: h.Name, session: session, callerMachine: callerMachine, callerID: callerID}
	s.Reply.Go(func(ctx context.Context) { s.runReply(ctx, t) })
}

// replyState is what a watch has seen of the started session.
type replyState struct {
	sawActive bool
	mark      string
	markedAt  time.Time
	sent      map[string]bool
}

// observation is one look at the started session.
type observation struct {
	title, status, lastError, waitingOn, finalText string
	prs                                            []string
	progress                                       string // changes whenever the session visibly moves
	gone                                           bool
}

func (s *Tools) runReply(ctx context.Context, t replyTarget) {
	poll, stall, limit := s.Reply.Poll, s.Reply.Stall, s.Reply.Limit
	if poll <= 0 {
		poll = defaultReplyPoll
	}
	if stall <= 0 {
		stall = defaultReplyStall
	}
	if limit <= 0 {
		limit = defaultReplyLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	st := replyState{sent: map[string]bool{}, markedAt: time.Now()}
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		o, err := s.observe(ctx, t)
		if err != nil {
			// The machine may be away for a while; try again next time.
			continue
		}
		outcome, text, end := st.judge(o, time.Now(), stall)
		if outcome != "" && !st.sent[outcome] {
			st.sent[outcome] = true
			if !s.deliverReply(ctx, t, o, outcome, text) {
				return // the caller is gone: nobody to wake
			}
		}
		if end {
			return
		}
	}
}

// judge decides what, if anything, one look means: an outcome to report, its text, and whether
// the watch is over. Each outcome is reported once; done and failed end the watch.
func (st *replyState) judge(o observation, now time.Time, stall time.Duration) (outcome, text string, end bool) {
	if o.gone {
		return OutcomeFailed, "The session is gone: it was deleted or its machine no longer has it.", true
	}
	if o.progress != st.mark {
		st.mark, st.markedAt = o.progress, now
	}
	switch o.status {
	case string(wire.SessionStatusFailed):
		return OutcomeFailed, failedText(o), true
	case string(wire.SessionStatusIdle):
		if o.lastError != "" {
			return OutcomeFailed, failedText(o), true
		}
		if st.sawActive || o.finalText != "" {
			return OutcomeDone, doneText(o), true
		}
	case string(wire.SessionStatusRunning), string(wire.SessionStatusStarting), string(wire.SessionStatusWaiting):
		st.sawActive = true
		if now.Sub(st.markedAt) >= stall {
			return OutcomeStalled, stalledText(o, now.Sub(st.markedAt)), false
		}
	}
	return "", "", false
}

func doneText(o observation) string {
	var b strings.Builder
	b.WriteString("The session finished its assignment.")
	if o.finalText != "" {
		b.WriteString("\n\n")
		b.WriteString(o.finalText)
	}
	if len(o.prs) > 0 {
		b.WriteString("\n\nPull requests:")
		for _, p := range o.prs {
			b.WriteString("\n")
			b.WriteString(p)
		}
	}
	return b.String()
}

func failedText(o observation) string {
	msg := "The session failed."
	if o.lastError != "" {
		msg = "The session failed: " + o.lastError
	}
	return msg
}

func stalledText(o observation, quiet time.Duration) string {
	d := quiet.Round(time.Minute)
	if o.status == string(wire.SessionStatusWaiting) || o.waitingOn != "" {
		what := o.waitingOn
		if what == "" {
			what = "a request"
		}
		return fmt.Sprintf("The session has been waiting on the user for %s: %s. session_read shows what it needs.", d, what)
	}
	return fmt.Sprintf("The session has made no visible progress for %s while still marked %s. It may be stuck; session_read shows where it is.", d, o.status)
}

// observe reads the started session once.
func (s *Tools) observe(ctx context.Context, t replyTarget) (observation, error) {
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, _, _, err := s.reachGated(ctx, t.u, t.machine)
	if c == nil {
		if err == nil {
			err = errors.New("the machine did not answer")
		}
		return observation{}, err
	}
	defer c.Close()
	var res wire.SessionRecent
	if err := c.Call(ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: t.session, Limit: wire.Ptr(int64(2))}, &res); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeNotFound {
			return observation{gone: true}, nil
		}
		return observation{}, err
	}
	return observationOf(res), nil
}

func observationOf(res wire.SessionRecent) observation {
	w := res.Session
	o := observation{title: wire.Val(w.Title, ""), status: string(w.Status)}
	if w.LastError != nil {
		o.lastError = oneLine(w.LastError.Message)
	}
	if p := w.Preparation; p != nil {
		switch p.Phase {
		case wire.PreparationPhaseFailed, wire.PreparationPhaseCancelled:
			o.status = string(wire.SessionStatusFailed)
			o.lastError = "the worktree could not be prepared: " + oneLine(wire.Val(p.Error, string(p.Phase)))
		default:
			// Still preparing: working, not done.
			if o.status == string(wire.SessionStatusIdle) {
				o.status = string(wire.SessionStatusStarting)
			}
		}
	}
	if w.Status == wire.SessionStatusIdle && (w.ActiveTurnID != nil || w.PendingRequest != nil) {
		o.status = string(wire.SessionStatusRunning)
	}
	if res.WaitingOn != nil {
		o.waitingOn = oneLine(res.WaitingOn.Title)
	}
	last := ""
	for _, e := range res.Entries {
		last = e.At + "|" + e.Kind + "|" + wire.Val(e.Status, "")
		if e.Kind == "assistant" {
			o.finalText = e.Text
		} else if e.Kind == "user" {
			o.finalText = "" // an answer is only final if nothing was said after it
		}
	}
	o.finalText = trimText(o.finalText)
	o.prs = prLinks(w.PullRequests, o.finalText)
	prep := ""
	if w.Preparation != nil {
		prep = string(w.Preparation.Phase) + wire.Val(w.Preparation.Operation, "") + fmt.Sprint(wire.Val(w.Preparation.Done, 0))
	}
	o.progress = strings.Join([]string{o.status, w.UpdatedAt, last, fmt.Sprint(len(res.Entries)), o.waitingOn, prep}, "\x00")
	return o
}

// trimText is the final text as a reply carries it: trimmed and capped.
func trimText(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > replyMaxText {
		s = strings.TrimSpace(string(r[:replyMaxText])) + "…"
	}
	return s
}

var prURL = regexp.MustCompile(`https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[0-9]+`)

// prLinks are the session's linked pull requests, then any the final text names, each once.
func prLinks(linked []wire.SessionPullRequest, text string) []string {
	var out []string
	for _, p := range linked {
		if p.Repo != "" && p.Number > 0 {
			out = append(out, fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number))
		}
	}
	for _, u := range prURL.FindAllString(text, -1) {
		out = append(out, u)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// deliverReply sends the caller one agent-message with an outcome, as session_send does. It
// reports false when the caller no longer exists (deleted, or marked complete), so the watch
// ends without waking anyone.
func (s *Tools) deliverReply(ctx context.Context, t replyTarget, o observation, outcome, text string) bool {
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, _, _, err := s.reachGated(ctx, t.u, t.callerMachine)
	if c == nil {
		s.replyLogf("session reply: cannot reach the caller %s to report %s on %s: %v", t.callerID, outcome, t.session, err)
		return true
	}
	defer c.Close()
	var caller wire.SessionRecent
	if err := c.Call(ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: t.callerID, Limit: wire.Ptr(int64(1))}, &caller); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeNotFound {
			return false
		}
		s.replyLogf("session reply: cannot read the caller %s: %v", t.callerID, err)
		return true
	}
	if caller.Session.ArchivedAt != nil {
		return false
	}
	msg := agentMessage(agentNote{From: o.title, Session: t.session, Machine: t.machineName, Outcome: outcome}, text)
	args := map[string]any{"messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12)), "text": msg}
	if err := c.Call(ctx, wire.MethodCommand, command(t.callerID, "turn.send", args), nil); err != nil {
		var rpcErr *wire.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeNotFound {
			return false
		}
		s.replyLogf("session reply: delivering %s on %s to %s: %v", outcome, t.session, t.callerID, err)
	}
	return true
}

func (s *Tools) replyLogf(format string, args ...any) {
	if s.Reply != nil && s.Reply.Logf != nil {
		s.Reply.Logf(format, args...)
	}
}
