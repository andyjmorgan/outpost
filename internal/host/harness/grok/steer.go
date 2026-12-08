package grok

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// A message goes into a running turn with _x.ai/interject, which Grok answers at once with
// {status: "queued"}. What becomes of it is Grok's to decide:
//
//   - it is read at the model's next step, in the same turn, which goes on for it even when
//     the answer was already being written. Nothing says so;
//   - in the moment a turn is stopping it is put in Grok's queue instead, as an entry called
//     remote-turn-<uuid>, and run once the turn is over as a turn of its own;
//   - with no turn running, that turn of its own starts at once.
//
// Such a turn has no session/prompt and no answer to one. Its updates carry its name as their
// prompt id, and a turn_completed notification ends it.
const remoteTurn = "remote-turn-"

// steer is a message sent into a turn.
type steer struct {
	id, text string
	remote   string // the turn of its own that Grok queued it as, when it did
}

// Steer takes text only: _x.ai/interject has nowhere to put an image, and ignores one sent
// with it. A message with images is handed back, to be the next turn with its images.
func (f *flavour) Steer(rt *acp.Runtime, in session.TurnInput, _ []acp.Object) error {
	if len(in.Images) > 0 {
		return &session.TurnEndedError{Reason: "Grok takes images only with the message that starts a turn"}
	}
	st := &steer{id: in.MessageID, text: in.Text}
	var err error
	rt.Do(func(s *acp.State) {
		// Noted before it is sent: Grok may say what it did with it before it answers.
		if err = s.Steerable(in); err == nil {
			f.steers = append(f.steers, st)
		}
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := rt.Call(ctx, "_x.ai/interject", object{"sessionId": rt.SessionID(), "text": in.Text}, nil); err != nil {
		rt.Do(func(*acp.State) {
			f.steers = slices.DeleteFunc(f.steers, func(s *steer) bool { return s == st })
		})
		return explain(err)
	}
	return nil
}

// queued reads _x.ai/queue/changed for steered messages Grok has put in its queue.
func (f *flavour) queued(params json.RawMessage) {
	var p struct {
		Entries []struct{ ID, Text string }
	}
	_ = json.Unmarshal(params, &p)
	for _, e := range p.Entries {
		if !strings.HasPrefix(e.ID, remoteTurn) || slices.ContainsFunc(f.steers, func(s *steer) bool { return s.remote == e.ID }) {
			continue
		}
		// The entry does not say which message it is, only what it says.
		if i := slices.IndexFunc(f.steers, func(s *steer) bool { return s.remote == "" && s.text == e.Text }); i >= 0 {
			f.steers[i].remote = e.ID
		}
	}
}

// missedSteers settles the messages steered into the turn that is ending, and returns the ids
// of those Grok is about to answer in a turn of its own.
func (f *flavour) missedSteers(t *acp.Turn) []string {
	var ids []string
	for _, st := range f.steers {
		// One Grok did not queue was read in the turn, or is one the turn ended too soon to
		// say anything about: if Grok starts a turn for it, that turn is shown as Grok's own.
		// So is the turn of one queued behind a turn the person stopped, which Grok still runs.
		if st.remote == "" || t.Interrupted {
			continue
		}
		ids = append(ids, st.id)
		f.owed[st.remote] = true
	}
	f.steers = nil
	return ids
}

// remoteUpdate is called for each update of a turn Grok started by itself for a steered
// message. With no turn open it opens one: every update after it is then that turn's.
func (f *flavour) remoteUpdate(s *acp.State, id string) {
	delete(f.owed, id)
	if s.BeginTurn() {
		f.remote = id
	}
}

// remoteEnded ends the turn remoteUpdate opened. A turn of Grok's own that ran inside one the
// person started (a message sent while it was running) ends with that one's prompt.
func (f *flavour) remoteEnded(s *acp.State, id, reason string, u *tokens, e *acp.RPCError) {
	if f.owed[id] {
		// It said nothing before it ended, and the service is waiting for it to start.
		f.remoteUpdate(s, id)
	}
	if f.remote != id {
		return
	}
	f.remote = ""
	switch {
	case e != nil:
		s.EndTurn(session.TurnFailed, failure(e), u.session())
	case reason == "end_turn":
		s.EndTurn(session.TurnCompleted, nil, u.session())
	case reason == "cancelled":
		s.EndTurn(session.TurnInterrupted, nil, u.session())
	default:
		s.EndTurn(session.TurnFailed, &session.Failure{Class: "provider", Message: "Grok stopped: " + reason}, u.session())
	}
}
