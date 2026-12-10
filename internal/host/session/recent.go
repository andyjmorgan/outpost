package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// The newest end of a session as a short account of it, for a client that is not a browser.
// session.recent is for a key that may only look: what was said, and a line for each thing
// done. session.read is for a key that may steer, and adds what the look-only one leaves out:
// what commands printed, what tools were given and answered, and what the agent thought. A key
// that can steer can have the agent show it all of that anyway, so keeping it back would only
// make it steer blind.
//
// Neither tells a login link a CLI opened: that is for the person, in their own browser. Both
// choose what they tell item by item, so a new kind of item stays out until someone decides.

const (
	recentDefault = 10
	recentMax     = 50
	// recentScan is how far back messages are looked for.
	recentScan = 600
	// recentText bounds one entry. A long reply keeps its start and its end, where what it
	// did and what it concluded usually are.
	recentText = 4000
	recentHead = 1500
)

// RecentEntry is one thing said or done, oldest first in a Recent.
type RecentEntry struct {
	// Kind is user (what the person sent), assistant (what the agent said), step (one thing
	// the agent did, as a line), request (something it asked the person, and the answer),
	// notice, or in session.read thought.
	Kind   string    `json:"kind"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	Status string    `json:"status,omitempty"` // a step's: running, completed, failed…
	// Detail is the rest of a step, in session.read only: what a command printed, what a tool
	// was given and answered, a change as a diff.
	Detail string `json:"detail,omitempty"`
	// Clipped says the middle of a long text was left out.
	Clipped bool `json:"clipped,omitempty"`
}

// RecentRequest is what a session is waiting on the person for.
type RecentRequest struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Tool is what the agent wants to use, when the request is about a tool.
	Tool    string   `json:"tool,omitempty"`
	Command string   `json:"command,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	// Plan is the plan to approve, for a request of that kind.
	Plan string `json:"plan,omitempty"`
	// Detail is the whole of what is asked about, in session.read only.
	Detail string `json:"detail,omitempty"`
	// AnswerBy says how it can be answered: live (request.answer reaches the agent as it
	// waits), message (only by sending the session a message), or none.
	AnswerBy  string     `json:"answerBy,omitempty"`
	Options   []Option   `json:"options,omitempty"`
	Questions []Question `json:"questions,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

// Recent is session.recent's answer.
type Recent struct {
	Session *Session       `json:"session"`
	Waiting *RecentRequest `json:"waitingOn"`
	Entries []RecentEntry  `json:"entries"`
	// HasMore says the session goes back further than Entries.
	HasMore bool `json:"hasMore"`
}

func clip(s string) (string, bool) {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= recentText {
		return s, false
	}
	return string(r[:recentHead]) + "\n…\n" + string(r[len(r)-(recentText-recentHead):]), true
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// recentEntry is an item as an entry, or false for one that is not told: anything not named
// here, so a new kind of item stays out until someone decides it may be read this way.
func recentEntry(item *Item, full bool) (RecentEntry, bool) {
	var b struct {
		Text      string          `json:"text"`
		Command   string          `json:"command"`
		Output    string          `json:"output"`
		Query     string          `json:"query"`
		Name      string          `json:"name"`
		Title     string          `json:"title"`
		Prompt    string          `json:"prompt"`
		Result    string          `json:"result"`
		Error     string          `json:"error"`
		Input     json.RawMessage `json:"input"`
		Path      string          `json:"path"`
		Objective string          `json:"objective"`
		Status    string          `json:"status"`
		End       string          `json:"end"`
		Changes   []struct {
			Path string `json:"path"`
			Diff string `json:"diff"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(item.Body, &b)
	e := RecentEntry{At: item.StartedAt}
	switch item.Type {
	case "user_message":
		e.Kind = "user"
		e.Text, e.Clipped = clip(b.Text)
	case "assistant_message":
		e.Kind = "assistant"
		e.Text, e.Clipped = clip(b.Text)
	case "reasoning":
		if !full {
			return RecentEntry{}, false
		}
		e.Kind = "thought"
		e.Text, e.Clipped = clip(b.Text)
	case "notice":
		e.Kind = "notice"
		e.Text = firstLine(b.Text)
	case "command":
		e.Kind, e.Status, e.Text = "step", item.Status, "Ran "+firstLine(b.Command)
	case "file_change":
		paths := make([]string, 0, len(b.Changes))
		for _, c := range b.Changes {
			paths = append(paths, c.Path)
		}
		e.Kind, e.Status, e.Text = "step", item.Status, firstLine("Edited "+strings.Join(paths, ", "))
	case "web_search":
		e.Kind, e.Status, e.Text = "step", item.Status, "Searched for "+firstLine(b.Query)
	case "tool":
		e.Kind, e.Status, e.Text = "step", item.Status, "Used "+firstLine(b.Name)
	case "image_generation":
		e.Kind, e.Status, e.Text = "step", item.Status, "Generated an image"
		if b.Path != "" {
			e.Text += ": " + b.Path
		}
	case "subagent":
		e.Kind, e.Status, e.Text = "step", item.Status, firstLine("Sub-agent: "+b.Title)
	case "goal":
		// The goal's own state, in the agent's word for it: the item's status is its turn's.
		e.Kind, e.Status, e.Text = "step", item.Status, firstLine("Goal ("+strings.ReplaceAll(b.Status, "_", " ")+"): "+b.Objective)
	case "goal_end":
		e.Kind, e.Text = "notice", "Goal "+strings.ReplaceAll(b.End, "_", " ")+"."
	case "compaction":
		e.Kind, e.Text = "notice", "The conversation was compacted."
		switch item.Status {
		case ItemRunning:
			e.Text = "Compacting the conversation…"
		case ItemCompleted:
		default:
			e.Text = "The conversation was not compacted."
		}
	default:
		return RecentEntry{}, false
	}
	if full {
		detail := ""
		switch item.Type {
		case "command":
			detail = b.Command
			if b.Output != "" {
				detail += "\n\n" + b.Output
			}
		case "file_change":
			for _, c := range b.Changes {
				if c.Diff != "" {
					detail += c.Path + "\n" + c.Diff + "\n"
				}
			}
		case "tool":
			if len(b.Input) > 0 && string(b.Input) != "null" {
				detail = string(b.Input)
			}
			if b.Output != "" {
				detail += "\n\n" + b.Output
			}
		case "subagent":
			detail = b.Prompt
			if b.Result != "" {
				detail += "\n\n" + b.Result
			}
		}
		if b.Error != "" {
			detail += "\n\n" + b.Error
		}
		e.Detail, _ = clip(detail)
	}
	if strings.TrimSpace(e.Text) == "" {
		return RecentEntry{}, false
	}
	return e, true
}

// Recent is the newest end of a session: its state, what it is waiting on, and the last limit
// things said, each followed by what was done after it. Steps a sub-agent took are left out.
// full is session.read: each step with what came of it, and what the agent thought.
func (s *Service) Recent(ctx context.Context, sessionID string, limit int, full bool) (*Recent, error) {
	sess, err := s.store.Session(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errf("not_found", "no such session")
	}
	if limit <= 0 {
		limit = recentDefault
	}
	limit = min(limit, recentMax)
	items, err := s.store.Items(ctx, sess.ID, 0, recentScan+1)
	if err != nil {
		return nil, err
	}
	out := &Recent{Session: sess, Entries: []RecentEntry{}, HasMore: len(items) > recentScan}
	// From the newest back, until limit things have been said. Steps between them come along,
	// so the last message is followed by what has happened since.
	said, start := 0, len(items)
	for i := len(items) - 1; i >= 0; i-- {
		if t := items[i].Type; t == "user_message" || t == "assistant_message" {
			if said == limit {
				out.HasMore = true
				break
			}
			said++
		}
		start = i
	}
	for _, item := range items[start:] {
		if item.ParentItemID != nil {
			continue
		}
		if item.Type == "request" {
			// What the agent asked the person, and what they said: without it a reader sees a
			// step and then an answer to a question it never saw.
			var b struct {
				RequestID string `json:"requestId"`
			}
			_ = json.Unmarshal(item.Body, &b)
			r, err := s.store.Request(ctx, b.RequestID)
			if err != nil {
				return nil, err
			}
			if r != nil {
				out.Entries = append(out.Entries, askedEntry(item, r, full))
			}
			continue
		}
		if e, ok := recentEntry(item, full); ok {
			out.Entries = append(out.Entries, e)
		}
	}
	if sess.PendingRequest != nil {
		r, err := s.store.Request(ctx, sess.PendingRequest.ID)
		if err != nil {
			return nil, err
		}
		if r != nil {
			out.Waiting = waitingOn(r, full)
		}
	}
	return out, nil
}

// requestDetail is the part of a request's detail that says what it is about.
type requestDetail struct {
	Tool    string   `json:"tool"`
	Command string   `json:"command"`
	Paths   []string `json:"paths"`
	Plan    string   `json:"plan"`
	Input   struct {
		Plan string `json:"plan"`
	} `json:"input"`
}

func waitingOn(r *Request, full bool) *RecentRequest {
	var d requestDetail
	_ = json.Unmarshal(r.Detail, &d)
	w := &RecentRequest{ID: r.ID, Kind: r.Kind, Title: r.Title, Tool: d.Tool, Command: firstLine(d.Command), Paths: d.Paths,
		Options: r.Options, Questions: r.Questions, AnswerBy: r.Answer, CreatedAt: r.CreatedAt}
	if plan := d.Plan + d.Input.Plan; r.Kind == "plan" && plan != "" {
		w.Plan, _ = clip(plan)
	}
	if full {
		w.Command, _ = clip(d.Command)
		if len(r.Detail) > 0 && string(r.Detail) != "null" {
			w.Detail, _ = clip(string(r.Detail))
		}
	}
	return w
}

// askedEntry is a request as an entry: what was asked, then how it was answered.
func askedEntry(item *Item, r *Request, full bool) RecentEntry {
	var d requestDetail
	_ = json.Unmarshal(r.Detail, &d)
	lines := []string{}
	if len(r.Questions) > 0 {
		for _, q := range r.Questions {
			lines = append(lines, "Asked: "+firstLine(q.Text))
		}
	} else {
		what := r.Title
		switch {
		case d.Command != "":
			what += ": " + firstLine(d.Command)
		case len(d.Paths) > 0:
			what += ": " + firstLine(strings.Join(d.Paths, ", "))
		case d.Tool != "":
			what += ": " + d.Tool
		}
		lines = append(lines, "Asked permission. "+what)
	}
	switch res := r.Resolution; {
	case r.Status == RequestPending:
		lines = append(lines, "Not answered yet.")
	case res == nil:
		lines = append(lines, "Ended without an answer ("+r.Status+").")
	default:
		for _, q := range r.Questions {
			if a := res.Answers[q.ID]; len(a) > 0 {
				lines = append(lines, "Answered: "+firstLine(strings.Join(a, ", ")))
			}
		}
		if len(res.Answers) == 0 || len(r.Questions) == 0 {
			label := res.Decision
			for _, o := range r.Options {
				if o.Decision == res.Decision {
					label = o.Label
				}
			}
			lines = append(lines, "Answered: "+label)
		}
		if res.Feedback != "" {
			lines = append(lines, "With the note: "+firstLine(res.Feedback))
		}
		switch {
		case res.Via != "":
			lines = append(lines, "(answered through "+res.Via+", not by the person directly)")
		case res.By != "" && res.By != "user":
			lines = append(lines, "(answered by the "+res.By+", not the person)")
		}
	}
	e := RecentEntry{Kind: "request", At: item.StartedAt, Status: r.Status, Text: strings.Join(lines, "\n")}
	if full && len(r.Detail) > 0 && string(r.Detail) != "null" {
		e.Detail, _ = clip(string(r.Detail))
	}
	return e
}
