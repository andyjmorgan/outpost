package antigravity

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/harness/mcpform"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Antigravity's ask_question sends an ACP form with two fields per question.
// Offer the usual question controls and translate the answers back to that form.
// Leave other tools and unfamiliar schemas to the standard ACP handler.
func (f *flavour) Request(s *acp.State, id json.RawMessage, method string, params json.RawMessage) bool {
	if method != "elicitation/create" || !s.Asking() {
		return false
	}
	var p struct {
		SessionID, ToolCallID, Mode, Message string
		RequestedSchema                      json.RawMessage
	}
	if json.Unmarshal(params, &p) != nil || (p.SessionID != "" && p.SessionID != s.SessionID()) ||
		(p.Mode != "" && p.Mode != "form") || s.ToolName(p.ToolCallID) != "ask_question" {
		return false
	}
	form, ok := mcpform.Parse(p.RequestedSchema)
	if !ok {
		return false
	}
	qs := pairedQuestions(form.Questions)
	if len(qs) == 0 {
		return false
	}
	open := &session.RequestOpen{Kind: "question", Title: cmp.Or(p.Message, "Gemini has a question"), Answer: session.AnswerLive,
		Questions: qs, Options: []session.Option{{Decision: "accept", Label: "Answer"}, {Decision: "decline", Label: "Skip"}}}
	s.OpenRequest(id, open, func(a session.Answer) (object, error) {
		switch a.Decision {
		case "accept":
			return object{"action": "accept", "content": form.Content(questionFields(qs, a.Answers))}, nil
		case "decline", "cancel":
			return object{"action": a.Decision}, nil
		}
		return nil, fmt.Errorf("unknown Gemini answer %q", a.Decision)
	}, object{"action": "cancel"})
	return true
}

func pairedQuestions(fields []session.Question) []session.Question {
	if len(fields)%2 != 0 {
		return nil
	}
	byID := make(map[string]session.Question, len(fields))
	for _, field := range fields {
		if !field.Optional || field.Default != nil || field.Input != "" {
			return nil
		}
		byID[field.ID] = field
	}
	// Form fields are sorted by name. Read q2 before q10.
	qs := make([]session.Question, len(fields)/2)
	for i := range qs {
		id := fmt.Sprintf("q%d", i+1)
		q, other := byID[id], byID[id+"_other"]
		if len(q.Options) == 0 || !other.FreeText {
			return nil
		}
		q.FreeText, q.Optional = true, false
		qs[i] = q
	}
	return qs
}

// Only displayed labels are picks. A typed "1" is free text even when the
// first option has "1" as its underlying form value.
func questionFields(qs []session.Question, answers map[string][]string) map[string][]string {
	fields := map[string][]string{}
	for _, q := range qs {
		for _, v := range answers[q.ID] {
			key := q.ID
			if !slices.ContainsFunc(q.Options, func(o session.QuestionOption) bool { return o.Label == v }) {
				key += "_other"
			}
			fields[key] = append(fields[key], v)
		}
	}
	return fields
}
