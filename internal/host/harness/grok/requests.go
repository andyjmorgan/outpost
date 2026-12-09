package grok

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpform"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// ask is one of the requests Grok makes with its own extensions: a question, a plan to approve,
// a tool server's form.
type ask struct {
	// unseen is the answer when nobody will see the request: it is a sub-agent's, no turn is
	// open, the turn ended first, or it cannot be shown. A request with no answer holds its turn
	// for ever, so each has the answer that is safest for a person who never saw it.
	unseen object
	// open is the request as the person sees it, and how their answer becomes Grok's. A nil
	// request cannot be shown: notice then says what happened instead.
	open func(params json.RawMessage) (open *session.RequestOpen, answer func(session.Answer) (object, error), notice string)
}

var asks = map[string]ask{
	// The question goes unanswered; Grok carries on without the answer.
	"_x.ai/ask_user_question": {object{"outcome": "cancelled"}, question},
	// Approving would let a plan nobody read be built. Asking for a revision has Grok present it
	// again in the same turn. Abandoning builds nothing, ends the turn and leaves plan mode; the
	// next turn goes back into it if the session is still set to plan.
	"_x.ai/exit_plan_mode": {object{"outcome": "abandoned"}, plan},
	"_x.ai/mcp/elicit":     {object{"outcome": "cancel"}, elicitation},
}

func (f *flavour) Request(s *acp.State, id json.RawMessage, method string, params json.RawMessage) bool {
	a, ok := asks[method]
	if !ok && method != "session/request_permission" {
		return false
	}
	// A sub-agent's request, or one made with no turn open, has no turn of this session to be
	// shown in. Nothing is said of it in a turn that did not ask. Nor is one shown that arrives
	// once the person has stopped the turn: Grok may ask again before it winds the turn up (a
	// plan it was told to revise, say), and nobody is there to answer.
	var p struct {
		SessionID string `json:"sessionId"`
		Meta      struct {
			PromptID string `json:"promptId"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	// A turn of Grok's own may begin by asking: the request then opens it.
	if id := ownTurn(p.Meta.PromptID); id != "" {
		f.begin(s, id)
	}
	if method == "session/request_permission" {
		return f.permission(s, id, params)
	}
	if !s.Asking() || (p.SessionID != "" && p.SessionID != s.SessionID()) {
		s.Reply(id, a.unseen)
		return true
	}
	open, answer, notice := a.open(params)
	if open == nil {
		s.Reply(id, a.unseen)
		f.notice(s, notice, "warning")
		return true
	}
	// Grok numbers its requests, and the number is all its answer goes by. What the person
	// answers is this one showing of it: were a number ever used again in the turn (a plan
	// presented once more), an answer meant for the old card could not reach the new one.
	open.Key, open.Answer = "ask:"+wire.NewUUID(), session.AnswerLive
	s.OpenRequest(id, open, answer, a.unseen)
	return true
}

// question is _x.ai/ask_user_question: one or more questions, each with options to pick from.
// Grok takes any text for an answer, so every question can also be answered in the person's
// own words.
func question(params json.RawMessage) (*session.RequestOpen, func(session.Answer) (object, error), string) {
	var p struct {
		Questions []struct {
			Question    string
			MultiSelect bool `json:"multiSelect"`
			Options     []struct{ Label, Description string }
		}
	}
	if json.Unmarshal(params, &p) != nil || len(p.Questions) == 0 {
		return nil, nil, "Grok asked a question that Outpost could not read. It was told there was no answer."
	}
	open := &session.RequestOpen{Kind: "question", Title: "Grok has a question",
		Options: []session.Option{{Decision: "accept", Label: "Answer"}, {Decision: "decline", Label: "Skip"}}}
	for _, q := range p.Questions {
		// Grok reads each answer by its question's words, so two questions that say the same
		// can have one answer between them. They are asked once.
		if slices.ContainsFunc(open.Questions, func(asked session.Question) bool { return asked.Text == q.Question }) {
			continue
		}
		sq := session.Question{ID: fmt.Sprintf("q%d", len(open.Questions)), Text: q.Question, Multi: q.MultiSelect, FreeText: true}
		for _, o := range q.Options {
			sq.Options = append(sq.Options, session.QuestionOption{Label: o.Label, Description: o.Description})
		}
		open.Questions = append(open.Questions, sq)
	}
	asked := open.Questions
	return open, func(a session.Answer) (object, error) {
		switch a.Decision {
		case "accept":
		case "decline", "cancel":
			return object{"outcome": "cancelled"}, nil
		default:
			return nil, fmt.Errorf("unknown Grok answer %q", a.Decision)
		}
		// Grok wants each answer under the question's own text; under its id, it reads the
		// whole answer as declined. One choice is a string and several are a list.
		answers := object{}
		for _, q := range asked {
			switch given := a.Answers[q.ID]; {
			case len(given) == 0:
			case q.Multi:
				answers[q.Text] = given
			default:
				answers[q.Text] = strings.Join(given, ", ")
			}
		}
		if len(answers) == 0 {
			return object{"outcome": "cancelled"}, nil // an answer with nothing in it is none
		}
		return object{"outcome": "accepted", "answers": answers}, nil
	}, ""
}

// plan is _x.ai/exit_plan_mode: Grok has written a plan and asks to build it.
func plan(params json.RawMessage) (*session.RequestOpen, func(session.Answer) (object, error), string) {
	var p struct {
		PlanContent *string `json:"planContent"`
	}
	_ = json.Unmarshal(params, &p)
	open := &session.RequestOpen{Kind: "plan", Title: "Approve the plan", Options: []session.Option{
		{Decision: "accept", Label: "Approve"}, {Decision: "decline", Label: "Keep planning"}, {Decision: "cancel", Label: "Abandon the plan"}}}
	text := ""
	if p.PlanContent != nil {
		text = planText(*p.PlanContent)
	}
	if strings.TrimSpace(text) == "" {
		// Grok asks this way too when it only wants to stop planning, with no plan written.
		open.Title, text = "Leave plan mode?", "Grok asks to leave plan mode and start work. It has not written a plan."
	}
	open.Detail, _ = json.Marshal(object{"plan": text})
	return open, func(a session.Answer) (object, error) {
		switch a.Decision {
		case "accept":
			// Grok leaves plan mode by itself and builds. It takes no comments with an approval.
			return object{"outcome": "approved"}, nil
		case "decline":
			// Grok stays in plan mode and presents the plan again in the same turn.
			r := object{"outcome": "revise"}
			if a.Feedback != "" {
				r["feedback"] = a.Feedback
			}
			return r, nil
		case "cancel":
			return object{"outcome": "abandoned"}, nil
		}
		return nil, fmt.Errorf("unknown Grok answer %q", a.Decision)
	}, ""
}

// planText is a plan without the front matter Grok's plan files begin with (a name, an
// overview and the to-do list as YAML), which is for Grok and not for reading.
func planText(content string) string {
	rest, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		return content
	}
	if _, body, ok := strings.Cut(rest, "\n---\n"); ok {
		return strings.TrimLeft(body, "\n")
	}
	return content
}

// elicitation is _x.ai/mcp/elicit: a tool server asks the person for something mid-call. A form
// is shown. A link to open (URL mode) is not shown yet.
func elicitation(params json.RawMessage) (*session.RequestOpen, func(session.Answer) (object, error), string) {
	var p struct {
		Server  string          `json:"serverName"`
		Message string          `json:"message"`
		Mode    string          `json:"mode"`
		Schema  json.RawMessage `json:"requestedSchema"`
	}
	_ = json.Unmarshal(params, &p)
	from := cmp.Or(p.Server, "A tool server")
	if p.Mode != "" && p.Mode != "form" {
		return nil, nil, from + " asked to open a link, which Outpost cannot show for Grok yet. The request was cancelled."
	}
	fm, ok := mcpform.Parse(p.Schema)
	if !ok {
		// Accepting would send the server nothing in place of what it asked for.
		return nil, nil, from + " asked for input in a form Outpost cannot show. The request was cancelled."
	}
	open := &session.RequestOpen{Kind: "elicitation", Title: from + " needs something", Questions: fm.Questions,
		Options: []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}}
	open.Detail, _ = json.Marshal(object{"message": p.Message, "server": p.Server})
	return open, func(a session.Answer) (object, error) {
		switch a.Decision {
		case "accept":
			// Grok passes the content on unchecked: the form's types are kept here.
			return object{"outcome": "accept", "content": fm.Content(a.Answers)}, nil
		case "decline", "cancel":
			return object{"outcome": a.Decision}, nil
		}
		return nil, fmt.Errorf("unknown Grok answer %q", a.Decision)
	}, ""
}

// permission takes an approval a sub-agent asks for. It comes on the session that spawned the
// sub-agent, naming the sub-agent's own, and is shown under the sub-agent's item: one working in
// the background has no turn to be shown in. Any other approval is the open turn's, and the
// standard client's to show.
func (f *flavour) permission(s *acp.State, id, params json.RawMessage) bool {
	var p struct {
		ToolCall struct {
			Meta struct {
				From string `json:"x.ai/requestingSessionId"`
			} `json:"_meta"`
		} `json:"toolCall"`
	}
	_ = json.Unmarshal(params, &p)
	a := f.children[p.ToolCall.Meta.From]
	if a == nil || a.done {
		return false
	}
	f.finishText(s, a)
	return s.OpenPermission(id, params, a.key)
}
