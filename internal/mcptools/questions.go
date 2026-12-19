package mcptools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// QuestionTools are the tools for questions a named agent files in the person's Inbox. They
// are offered only while the account's Inbox switch is on.
var QuestionTools = []string{"question_ask", "question_withdraw", "question_answer", "questions_list", "question_read"}

// ErrInboxOff is the answer to a question tool while the account's Inbox switch is off.
var ErrInboxOff = Linked(AnchorLabs, errors.New("Inbox is not turned on for this account. Turn on Inbox in the Outpost web app, under Preferences → Labs."))

// QuestionOption is one choice of a question.
type QuestionOption struct {
	ID          string `json:"id" jsonschema:"your own short id for this option, unique in its question (1 to 40 characters); the answer names it"`
	Label       string `json:"label" jsonschema:"what the person picks, 1 to 80 characters"`
	Description string `json:"description,omitempty" jsonschema:"what you will do if it is chosen, up to 300 characters"`
}

// QuestionPart is one question on a card that holds several.
type QuestionPart struct {
	ID          string           `json:"id" jsonschema:"your own short id for this question, unique on the card"`
	Header      string           `json:"header" jsonschema:"one or two words for its tab, up to 12 characters"`
	Text        string           `json:"text" jsonschema:"the question, up to 300 characters"`
	Options     []QuestionOption `json:"options" jsonschema:"2 to 4 options"`
	Recommended string           `json:"recommended,omitempty" jsonschema:"the id of the option you recommend"`
	FreeText    *bool            `json:"freeText,omitempty" jsonschema:"may the person answer this one in their own words alone; true when left out"`
}

// QuestionAskInput is question_ask's request.
type QuestionAskInput struct {
	Key           string           `json:"key" jsonschema:"your own stable name for this decision (1 to 120 characters), such as renew-wildcard-cert. One open question per key: asking again under it updates that question and never files a second"`
	Title         string           `json:"title" jsonschema:"the question in one line, 1 to 200 characters"`
	Body          string           `json:"body,omitempty" jsonschema:"what the person needs to decide well, as Markdown up to 32 KiB: local image paths, mermaid and svg diagrams are drawn. Stays on this machine"`
	Resume        string           `json:"resume,omitempty" jsonschema:"a note to your future self, up to 4 KiB: what you were doing and what you will do for each option. It comes back to you with the answer, so write it for a reader who remembers nothing of this turn. The person does not see it"`
	Options       []QuestionOption `json:"options,omitempty" jsonschema:"2 to 4 options, for one question. Leave out when sending questions"`
	Recommended   string           `json:"recommended,omitempty" jsonschema:"the id of the option you recommend"`
	FreeText      *bool            `json:"freeText,omitempty" jsonschema:"may the person answer in their own words alone; true when left out"`
	Questions     []QuestionPart   `json:"questions,omitempty" jsonschema:"only for 2 to 4 questions that must be answered together, in place of options, recommended and freeText. Decisions that do not depend on each other go in separate calls"`
	Message       string           `json:"message,omitempty" jsonschema:"optional line for the lock screen, 1 to 200 characters. The only text that leaves this machine: no secrets, private data or command output"`
	Alert         string           `json:"alert,omitempty" jsonschema:"now (the default) alerts the person. none files the question quietly, for a decision that can wait for your next summary"`
	Supersedes    []string         `json:"supersedes,omitempty" jsonschema:"keys of your other open questions that this one replaces; they are closed"`
	AskAgainAfter string           `json:"askAgainAfter,omitempty" jsonschema:"a time, such as 2026-12-20T09:00:00Z: if the question is still open then, the person is alerted once more. Left out, nothing asks again. Outpost never answers for the person"`
}

// QuestionFiled is question_ask's and question_withdraw's answer.
type QuestionFiled struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	State    string `json:"state" jsonschema:"open, snoozed, answered, dropped, withdrawn or superseded"`
	Revision int64  `json:"revision"`
	Created  bool   `json:"created" jsonschema:"true when this call opened a question; false when the open one under the key was left as it is or updated"`
	Note     string `json:"note,omitempty"`
}

// QuestionWithdrawInput is question_withdraw's request.
type QuestionWithdrawInput struct {
	ID  string `json:"id,omitempty" jsonschema:"the question's id, from question_ask"`
	Key string `json:"key,omitempty" jsonschema:"or its key: your open question under it"`
}

// QuestionsInput is questions_list's request.
type QuestionsInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"only this machine (id or name); every machine when left out"`
	State   string `json:"state,omitempty" jsonschema:"open (the default): questions still waiting. all: closed ones still kept too"`
}

// Question is one row of questions_list, and question_read's answer.
type Question struct {
	Machine      string               `json:"machine"`
	MachineID    string               `json:"machineId"`
	ID           string               `json:"id"`
	Agent        string               `json:"agent,omitempty" jsonschema:"the named agent that asked"`
	Session      string               `json:"session" jsonschema:"that agent's chat"`
	Key          string               `json:"key"`
	State        string               `json:"state" jsonschema:"open, snoozed, answered, dropped, withdrawn or superseded"`
	Revision     int64                `json:"revision"`
	Title        string               `json:"title"`
	Body         string               `json:"body,omitempty" jsonschema:"question_read only"`
	Resume       string               `json:"resume,omitempty" jsonschema:"question_read only, and only for the agent that asked: its note to itself"`
	Options      []QuestionOption     `json:"options,omitempty"`
	Recommended  string               `json:"recommended,omitempty"`
	FreeText     bool                 `json:"freeText"`
	Questions    []QuestionPart       `json:"questions,omitempty" jsonschema:"when the card holds several questions"`
	SupersededBy string               `json:"supersededBy,omitempty" jsonschema:"the question that replaced this one"`
	AskedAt      time.Time            `json:"askedAt"`
	UpdatedAt    time.Time            `json:"updatedAt"`
	ClosedAt     *time.Time           `json:"closedAt,omitempty"`
	AskAgainAt   *time.Time           `json:"askAgainAt,omitempty" jsonschema:"while it waits: when the user is alerted once more"`
	SnoozedUntil *time.Time           `json:"snoozedUntil,omitempty" jsonschema:"with snoozed: when it comes back"`
	HandedTo     *QuestionHandedTo    `json:"handedTo,omitempty" jsonschema:"while it waits: the named agent the user handed this question to, which may answer, drop or snooze it for them"`
	Resolution   *QuestionOutcome     `json:"resolution,omitempty" jsonschema:"with answered and dropped: what was decided, and by whom"`
	History      []wire.QuestionEvent `json:"history,omitempty" jsonschema:"question_read only: each step, oldest first"`
}

// QuestionHandedTo is the named agent the user handed a question to.
type QuestionHandedTo struct {
	MachineID string `json:"machineId"`
	Session   string `json:"session"`
	Name      string `json:"name"`
	You       bool   `json:"you,omitempty" jsonschema:"true when that agent is you: question_answer will take your answer"`
}

// ChosenOption is an option that was chosen.
type ChosenOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// QuestionPartOutcome is the answer to one question on a card of several.
type QuestionPartOutcome struct {
	ID     string        `json:"id"`
	Option *ChosenOption `json:"option,omitempty"`
	Text   string        `json:"text,omitempty"`
}

// QuestionOutcome is how a question was closed. The machine sets by and via from the key
// the answer arrived under.
type QuestionOutcome struct {
	Option  *ChosenOption         `json:"option,omitempty" jsonschema:"the option chosen; absent when dropped or answered in words alone"`
	Answers []QuestionPartOutcome `json:"answers,omitempty" jsonschema:"one per question, for a card of several"`
	Text    string                `json:"text,omitempty" jsonschema:"the note with the answer, or the answer itself where no option was chosen"`
	By      string                `json:"by" jsonschema:"user: the person themselves, which the answer sent to the asking agent writes as by=operator. delegate: an agent or MCP client acting for them, named in via"`
	Via     string                `json:"via,omitempty"`
	At      time.Time             `json:"at"`
}

// QuestionPartAnswer answers one question on a card of several.
type QuestionPartAnswer struct {
	ID     string `json:"id" jsonschema:"the question's id on the card"`
	Option string `json:"option,omitempty" jsonschema:"the id of the option chosen"`
	Text   string `json:"text,omitempty" jsonschema:"or an answer in words, up to 500 characters, where that question allows free text"`
}

// QuestionAnswerInput is question_answer's request.
type QuestionAnswerInput struct {
	Machine  string               `json:"machine" jsonschema:"the machine id (or name) the question is on, from questions_list"`
	ID       string               `json:"id" jsonschema:"the question id"`
	Action   string               `json:"action,omitempty" jsonschema:"answer (the default), drop to close it unanswered, or snooze to put it aside"`
	Until    string               `json:"until,omitempty" jsonschema:"for snooze: the time the question comes back, such as 2026-12-20T09:00:00Z. Left out, a snoozed question comes back now"`
	Revision int64                `json:"revision,omitempty" jsonschema:"the revision you read with question_read; an answer is refused when the question changed since"`
	Option   string               `json:"option,omitempty" jsonschema:"the id of the option the user chose, for one question"`
	Answers  []QuestionPartAnswer `json:"answers,omitempty" jsonschema:"one per question, for a card that holds several"`
	Text     string               `json:"text,omitempty" jsonschema:"the user's note to go with the answer, or the answer itself where free text is allowed and no option is chosen"`
}

// Questions is questions_list's answer.
type Questions struct {
	Questions []Question `json:"questions"`
	// Skipped lists machines that were not asked, and why.
	Skipped []Machine `json:"skipped,omitempty"`
}

// QuestionReadInput is question_read's request.
type QuestionReadInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the question is on, from questions_list"`
	ID      string `json:"id" jsonschema:"the question id"`
}

func wireOptions(in []QuestionOption) []wire.QuestionOption {
	return wire.Each(in, func(o QuestionOption) wire.QuestionOption {
		return wire.QuestionOption{ID: o.ID, Label: o.Label, Description: wire.Opt(o.Description)}
	})
}

func readOptions(in []wire.QuestionOption) []QuestionOption {
	return wire.Each(in, func(o wire.QuestionOption) QuestionOption {
		return QuestionOption{ID: o.ID, Label: o.Label, Description: wire.Val(o.Description, "")}
	})
}

// questionRow is a machine's question as the tools answer it.
func (s *Tools) questionRow(h relayHost, q wire.Question) (Question, error) {
	out := Question{Machine: h.Name, MachineID: h.ID, ID: q.ID, Agent: wire.Val(q.AgentName, ""), Session: q.SessionID, Key: q.Key,
		State: string(q.State), Revision: q.Revision, Title: q.Title, Body: wire.Val(q.Body, ""), Resume: wire.Val(q.Resume, ""),
		Options: readOptions(q.Options), Recommended: wire.Val(q.Recommended, ""), FreeText: q.FreeText,
		SupersededBy: wire.Val(q.SupersededBy, ""), History: q.History}
	for _, p := range q.Questions {
		out.Questions = append(out.Questions, QuestionPart{ID: p.ID, Header: p.Header, Text: p.Text, Options: readOptions(p.Options),
			Recommended: wire.Val(p.Recommended, ""), FreeText: p.FreeText})
	}
	if d := q.Delegate; d != nil {
		out.HandedTo = &QuestionHandedTo{MachineID: d.HostID, Session: d.SessionID, Name: d.Name}
		if s.LocalTarget != nil {
			machine, session, ok := s.LocalTarget()
			out.HandedTo.You = ok && machine == d.HostID && session == d.SessionID
		}
	}
	var err error
	if r := q.Resolution; r != nil {
		choice := func(c *wire.QuestionChoice) *ChosenOption {
			if c == nil {
				return nil
			}
			return &ChosenOption{ID: c.ID, Label: c.Label}
		}
		res := &QuestionOutcome{Option: choice(r.Option), Text: wire.Val(r.Text, ""), By: r.By, Via: wire.Val(r.Via, "")}
		for _, a := range r.Answers {
			res.Answers = append(res.Answers, QuestionPartOutcome{ID: a.ID, Option: choice(a.Option), Text: wire.Val(a.Text, "")})
		}
		if res.At, err = readTime(r.At); err != nil {
			return Question{}, err
		}
		out.Resolution = res
	}
	if out.AskedAt, err = readTime(q.AskedAt); err != nil {
		return Question{}, err
	}
	if out.UpdatedAt, err = readTime(q.UpdatedAt); err != nil {
		return Question{}, err
	}
	if out.ClosedAt, err = readTimePtr(q.ClosedAt); err != nil {
		return Question{}, err
	}
	if out.AskAgainAt, err = readTimePtr(q.AskAgainAt); err != nil {
		return Question{}, err
	}
	if out.SnoozedUntil, err = readTimePtr(q.SnoozedUntil); err != nil {
		return Question{}, err
	}
	return out, nil
}

// inbox checks the account allows the tools (MCP on) and has its Inbox switch on.
func (s *Tools) inbox(ctx context.Context, u Caller) error {
	a, err := s.Gate(ctx, u, false)
	if err != nil {
		return err
	}
	if !a.Inbox {
		return ErrInboxOff
	}
	return nil
}

// asking opens a line to this machine for the session calling: a question is filed and
// withdrawn only by the agent that asks, which the machine tells from the calling process.
func (s *Tools) asking(ctx context.Context, req *mcp.CallToolRequest) (Conn, error) {
	if s.LocalTarget == nil {
		return nil, errUnsupported
	}
	machine, session, ok := s.LocalTarget()
	if !ok || machine == "" || session == "" {
		return nil, errors.New("this call could not be linked to a named agent's chat on this machine")
	}
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, err
	}
	if err := s.inbox(ctx, u); err != nil {
		return nil, err
	}
	c, _, out, err := s.reachGated(ctx, u, machine)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fmt.Errorf("this machine did not answer (%s)", cmp(out.Error, out.Access))
	}
	return c, nil
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func filed(res wire.QuestionsAskResult, note string) QuestionFiled {
	return QuestionFiled{ID: res.ID, Key: res.Key, State: string(res.State), Revision: res.Revision, Created: res.Created, Note: note}
}

func (s *Tools) questionAsk(ctx context.Context, req *mcp.CallToolRequest, in QuestionAskInput) (*mcp.CallToolResult, QuestionFiled, error) {
	c, err := s.asking(ctx, req)
	if err != nil {
		return nil, QuestionFiled{}, err
	}
	defer c.Close()
	p := wire.QuestionsAskParams{Key: in.Key, Title: in.Title, Body: wire.Opt(in.Body), Resume: wire.Opt(in.Resume),
		Options: wireOptions(in.Options), Recommended: wire.Opt(in.Recommended), FreeText: in.FreeText,
		Message: wire.Opt(in.Message), Alert: wire.Opt(in.Alert), Supersedes: in.Supersedes, AskAgainAfter: wire.Opt(strings.TrimSpace(in.AskAgainAfter))}
	for _, part := range in.Questions {
		p.Questions = append(p.Questions, wire.QuestionPart{ID: part.ID, Header: part.Header, Text: part.Text,
			Options: wireOptions(part.Options), Recommended: wire.Opt(part.Recommended), FreeText: part.FreeText})
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	var res wire.QuestionsAskResult
	if err := c.Call(ctx, wire.MethodQuestionsAsk, p, &res); err != nil {
		return nil, QuestionFiled{}, err
	}
	note := "A question is already open under this key, so no second one was filed. It was updated with what you sent; its revision rises when what the person sees changed."
	if res.Created {
		note = "Filed in the person's Outpost Inbox. Do not wait for it: end your turn or carry on with other work. Their answer arrives later as a message in this chat."
	}
	return nil, filed(res, note), nil
}

func (s *Tools) questionWithdraw(ctx context.Context, req *mcp.CallToolRequest, in QuestionWithdrawInput) (*mcp.CallToolResult, QuestionFiled, error) {
	if strings.TrimSpace(in.ID) == "" && strings.TrimSpace(in.Key) == "" {
		return nil, QuestionFiled{}, errors.New("give the question's id or its key")
	}
	c, err := s.asking(ctx, req)
	if err != nil {
		return nil, QuestionFiled{}, err
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	var res wire.QuestionsAskResult
	if err := c.Call(ctx, wire.MethodQuestionsWithdraw, wire.QuestionsWithdrawParams{ID: wire.Opt(in.ID), Key: wire.Opt(in.Key)}, &res); err != nil {
		return nil, QuestionFiled{}, err
	}
	note := ""
	if res.State != wire.QuestionStateWithdrawn {
		note = "It was already closed, and stays as it is."
	}
	return nil, filed(res, note), nil
}

// noQuestions reports a machine whose Outpost is from before questions.
func noQuestions(err error) bool {
	return agentsTooOld(err) || err != nil && strings.Contains(strings.ToLower(err.Error()), "method not found")
}

func (s *Tools) questionsList(ctx context.Context, req *mcp.CallToolRequest, in QuestionsInput) (*mcp.CallToolResult, Questions, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Questions{}, err
	}
	if err := s.inbox(ctx, u); err != nil {
		return nil, Questions{}, err
	}
	state := cmp(in.State, "open")
	if state != "open" && state != "all" {
		return nil, Questions{}, errors.New("state is open or all")
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, Questions{}, err
	}
	if in.Machine != "" {
		h, err := pick(hosts, in.Machine)
		if err != nil {
			return nil, Questions{}, err
		}
		hosts = []relayHost{h}
	}
	type asked struct {
		rows    []Question
		skipped *Machine
	}
	results := each(hosts, func(h relayHost) asked {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, access, err := s.dial(ctx, u, h)
		if c == nil {
			m := &Machine{ID: h.ID, Name: h.Name, Online: h.Online, Access: access}
			if err != nil {
				m.Error = err.Error()
			}
			return asked{skipped: m}
		}
		defer c.Close()
		var res wire.QuestionsListResult
		err = c.Call(ctx, wire.MethodQuestionsList, wire.QuestionsListParams{State: &state}, &res)
		if noQuestions(err) {
			err = fmt.Errorf("the Outpost agent on %s is too old to keep questions; update it", h.Name)
		}
		var rows []Question
		for _, q := range res.Questions {
			if err != nil {
				break
			}
			var row Question
			row, err = s.questionRow(h, q)
			rows = append(rows, row)
		}
		if err != nil {
			return asked{skipped: &Machine{ID: h.ID, Name: h.Name, Online: true, Access: AccessError, Error: err.Error()}}
		}
		return asked{rows: rows}
	})
	out := Questions{Questions: []Question{}}
	for _, r := range results {
		out.Questions = append(out.Questions, r.rows...)
		if r.skipped != nil {
			out.Skipped = append(out.Skipped, *r.skipped)
		}
	}
	slices.SortStableFunc(out.Questions, func(a, b Question) int { return b.AskedAt.Compare(a.AskedAt) })
	return nil, out, nil
}

func (s *Tools) questionRead(ctx context.Context, req *mcp.CallToolRequest, in QuestionReadInput) (*mcp.CallToolResult, Question, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Question{}, err
	}
	if err := s.inbox(ctx, u); err != nil {
		return nil, Question{}, err
	}
	c, h, out, err := s.reachGated(ctx, u, in.Machine)
	if err != nil {
		return nil, Question{}, err
	}
	if c == nil {
		return nil, Question{}, fmt.Errorf("%s did not answer (%s)", h.Name, cmp(out.Error, out.Access))
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	var res wire.Question
	if err := c.Call(ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: in.ID}, &res); err != nil {
		if noQuestions(err) {
			err = fmt.Errorf("the Outpost agent on %s is too old to keep questions; update it", h.Name)
		}
		return nil, Question{}, err
	}
	row, err := s.questionRow(h, res)
	return nil, row, err
}

// questionAnswer answers or drops a question for the user, through a key that may steer or as
// the named agent the question was handed to. The machine decides which callers may, and
// records it as a delegate's, never as the person's own.
func (s *Tools) questionAnswer(ctx context.Context, req *mcp.CallToolRequest, in QuestionAnswerInput) (*mcp.CallToolResult, Question, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Question{}, err
	}
	op := map[string]string{"": "question.answer", "answer": "question.answer", "drop": "question.drop", "snooze": "question.snooze"}[in.Action]
	if op == "" {
		return nil, Question{}, errors.New("action is answer, drop or snooze")
	}
	until := strings.TrimSpace(in.Until)
	if until != "" {
		if op != "question.snooze" {
			return nil, Question{}, errors.New("until goes with action snooze")
		}
		if _, err := time.Parse(time.RFC3339, until); err != nil {
			return nil, Question{}, errors.New("until is a time, such as 2026-12-20T09:00:00Z")
		}
	}
	if strings.TrimSpace(in.ID) == "" {
		return nil, Question{}, errors.New("pass the question id, from questions_list")
	}
	if op == "question.answer" && in.Revision == 0 {
		return nil, Question{}, errors.New("pass revision, from question_read: read the question before answering it")
	}
	if err := s.inbox(ctx, u); err != nil {
		return nil, Question{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, h, early, err := s.reach(ctx, u, in.Machine, true)
	if err != nil {
		return nil, Question{}, err
	}
	if c == nil {
		return nil, Question{}, fmt.Errorf("%s did not answer (%s)", h.Name, cmp(early.Error, early.Access))
	}
	defer c.Close()
	tooOld := func(err error) error {
		if noQuestions(err) {
			return fmt.Errorf("the Outpost agent on %s is too old to keep questions; update it", h.Name)
		}
		return err
	}
	var q wire.Question
	if err := c.Call(ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: in.ID}, &q); err != nil {
		return nil, Question{}, tooOld(err)
	}
	args := map[string]any{"questionId": q.ID}
	if op == "question.answer" {
		args["revision"], args["option"], args["text"] = in.Revision, in.Option, in.Text
		if len(in.Answers) > 0 {
			args["answers"] = in.Answers
		}
	}
	if until != "" {
		args["until"] = until
	}
	if err := c.Call(ctx, wire.MethodCommand, command(q.SessionID, op, args), nil); err != nil {
		if needsSteer(err) {
			return nil, Question{}, readOnlyOn(h)
		}
		if strings.Contains(err.Error(), "unknown command") {
			return nil, Question{}, fmt.Errorf("the Outpost agent on %s is too old for this; update it", h.Name)
		}
		return nil, Question{}, err
	}
	if err := c.Call(ctx, wire.MethodQuestionsRead, wire.QuestionsReadParams{ID: in.ID}, &q); err != nil {
		return nil, Question{}, fmt.Errorf("done, but the question could not be read back: %w", err)
	}
	row, err := s.questionRow(h, q)
	return nil, row, err
}
