package session

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// QuestionAnswerCapability says the machine takes the question.answer and question.drop
// commands and tells the asking agent the outcome.
const QuestionAnswerCapability = "questions.answer"

// The commands that close a question for the person.
const (
	questionAnswerOp = "question.answer"
	questionDropOp   = "question.drop"
)

// Steps answering adds to a question's history.
const (
	questionAnswered  = "answered"
	questionDropped   = "dropped"
	questionDelivered = "delivered"
)

// Limits on an answer, and on the block that carries it to the agent.
const (
	// QuestionMaxNoteBytes bounds the note sent with an answer, or the answer itself where
	// it is given in words alone.
	QuestionMaxNoteBytes = 16 << 10
	// QuestionMaxPartTextRunes bounds a typed answer to one question on a card of several.
	QuestionMaxPartTextRunes = 500
	// The block cuts the question's body text and the person's note; question_read has the
	// whole of each.
	answerBodyTextBytes = 2 << 10
	answerNoteBytes     = 4 << 10
	// answerTurnBytes is the most answer text one turn carries. More waits in a turn behind.
	answerTurnBytes = 64 << 10
	answerCut       = "[cut: question_read has the rest]"
	// answerTrigger is the trigger of a turn made to deliver answers.
	answerTrigger = "answer"
)

// QuestionChoice is an option that was chosen, with its label as it read then.
type QuestionChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// QuestionPartAnswer answers one question on a card of several.
type QuestionPartAnswer struct {
	ID     string          `json:"id"`
	Option *QuestionChoice `json:"option,omitempty"`
	Text   string          `json:"text,omitempty"`
}

// QuestionResolution is how the person, or a delegate, closed a question. By, Via and
// ClientID come from the key the command arrived under, never from its arguments.
type QuestionResolution struct {
	Option   *QuestionChoice      `json:"option,omitempty"`
	Answers  []QuestionPartAnswer `json:"answers,omitempty"`
	Text     string               `json:"text,omitempty"`
	By       string               `json:"by"` // user | delegate
	Via      string               `json:"via,omitempty"`
	ClientID string               `json:"clientId,omitempty"`
	At       time.Time            `json:"at"`
}

func (c *QuestionChoice) wire() *wire.QuestionChoice {
	if c == nil {
		return nil
	}
	return &wire.QuestionChoice{ID: c.ID, Label: c.Label}
}

func (r *QuestionResolution) wire() *wire.QuestionResolution {
	if r == nil {
		return nil
	}
	out := &wire.QuestionResolution{Option: r.Option.wire(), Text: wire.Opt(r.Text), By: r.By, Via: wire.Opt(r.Via),
		ClientID: wire.Opt(r.ClientID), At: wire.Time(r.At)}
	for _, a := range r.Answers {
		out.Answers = append(out.Answers, wire.QuestionPartAnswer{ID: a.ID, Option: a.Option.wire(), Text: wire.Opt(a.Text)})
	}
	return out
}

// valid checks a resolution read from a backup against the question it closes.
func (r *QuestionResolution) valid(q InboxQuestion) bool {
	if r == nil {
		return true
	}
	if (r.By != "user" && r.By != "delegate") || r.At.IsZero() || len(r.Text) > QuestionMaxNoteBytes || len(r.Via) > 256 ||
		len(r.ClientID) > 256 || len(r.Answers) > QuestionMaxParts {
		return false
	}
	choice := func(c *QuestionChoice) bool {
		return c == nil || (c.ID != "" && utf8.RuneCountInString(c.ID) <= QuestionMaxIDRunes && utf8.RuneCountInString(c.Label) <= QuestionMaxLabelRunes)
	}
	if !choice(r.Option) {
		return false
	}
	for _, a := range r.Answers {
		if a.ID == "" || utf8.RuneCountInString(a.ID) > QuestionMaxIDRunes || !choice(a.Option) || utf8.RuneCountInString(a.Text) > QuestionMaxPartTextRunes {
			return false
		}
	}
	return q.State == QuestionAnswered || q.State == QuestionDropped
}

// questionWrite is a question closed in a Write, with the steps that say how: applied in the
// same transaction as the turn that tells the agent.
type questionWrite struct {
	question *InboxQuestion // nil when only steps are added
	id       string
	steps    []questionStep
	// timing, in place of question, snoozes a waiting question or brings it back.
	timing *questionTiming
	// handing, in place of question, hands a waiting question to an agent or takes it back.
	handing *questionHanding
}

type questionStep struct {
	typ    string
	by     questionActor
	detail string
}

func (qw questionWrite) apply(ctx context.Context, tx queryer, now time.Time) error {
	if q := qw.question; q != nil {
		resolution := ""
		if q.Resolution != nil {
			raw, err := json.Marshal(q.Resolution)
			if err != nil {
				return err
			}
			resolution = string(raw)
		}
		// Only the question as it was read is closed: two answers racing end with one
		// resolution, and an answer never lands on a version the agent has since changed.
		res, err := tx.ExecContext(ctx, `UPDATE inbox_questions SET state=?, resolution=?, updated_at=?, closed_at=? WHERE id=? AND revision=? AND state IN ('open','snoozed')`,
			q.State, resolution, ts(q.UpdatedAt), ts(q.UpdatedAt), q.ID, q.Revision)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var open int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM inbox_questions WHERE id=? AND state IN ('open','snoozed')`, q.ID).Scan(&open); err != nil {
				return err
			}
			if open > 0 {
				return &Error{Code: "conflict", Message: "the question changed since it was read: read it again before answering", Reason: "revision"}
			}
			return &Error{Code: "conflict", Message: "this question is already closed", Reason: "closed"}
		}
	}
	if qw.timing != nil {
		if err := qw.timing.apply(ctx, tx, qw.id, now); err != nil {
			return err
		}
	} else if qw.handing != nil {
		if err := qw.handing.apply(ctx, tx, qw.id, now); err != nil {
			return err
		}
	} else if qw.question == nil {
		// A step for a question that has since gone (its retention) is not kept.
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM inbox_questions WHERE id=?`, qw.id).Scan(&n); err != nil || n == 0 {
			return err
		}
	}
	for _, step := range qw.steps {
		if err := addQuestionEvent(ctx, tx, qw.id, now, step.typ, step.by, step.detail); err != nil {
			return err
		}
	}
	return nil
}

// answerTag is the block an answer reaches the agent in. Only the machine writes it.
const answerTag = "outpost-answer"

var answerTagPattern = regexp.MustCompile(`(?i)<(\s*/?\s*` + answerTag + `)`)

// GuardAnswerTag makes text that is not the machine's own unable to open or close an
// outpost-answer block: an agent must be able to tell the person's answer from anything
// another agent, a wake or a prompt says. Every text accepted into a turn passes through it.
func GuardAnswerTag(text string) string {
	if !strings.Contains(strings.ToLower(text), answerTag) {
		return text
	}
	return answerTagPattern.ReplaceAllString(text, "&lt;$1")
}

var (
	fencedPicture = regexp.MustCompile("(?is)```[ \t]*(mermaid|svg)[^\n]*\n.*?(```|\\z)")
	inlineSVG     = regexp.MustCompile(`(?is)<svg\b.*?(</svg\s*>|\z)`)
	mdImage       = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	htmlImage     = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	blankRun      = regexp.MustCompile(`\n{3,}`)
)

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// questionBodyText is a question's Markdown body as an agent reads it in an answer: the
// words, with each image and diagram taken out and counted. The machine makes it, no model.
func questionBodyText(body string) string {
	diagrams, images := 0, 0
	count := func(n *int) func(string) string {
		return func(string) string { *n++; return "" }
	}
	text := fencedPicture.ReplaceAllStringFunc(body, count(&diagrams))
	text = inlineSVG.ReplaceAllStringFunc(text, count(&diagrams))
	text = mdImage.ReplaceAllStringFunc(text, count(&images))
	text = htmlImage.ReplaceAllStringFunc(text, count(&images))
	text = strings.TrimSpace(blankRun.ReplaceAllString(text, "\n\n"))
	text = cutText(text, answerBodyTextBytes)
	var left []string
	if images > 0 {
		left = append(left, counted(images, "image", "images"))
	}
	if diagrams > 0 {
		left = append(left, counted(diagrams, "diagram", "diagrams"))
	}
	if len(left) > 0 {
		note := "[" + strings.Join(left, " and ") + " left out]"
		if text == "" {
			return note
		}
		return text + " " + note
	}
	return text
}

// cutText keeps at most max bytes of text, on a rune boundary, and says so when it cut.
func cutText(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := text[:max]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimRight(cut, " \n") + " " + answerCut
}

func answerAttr(b *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	value = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, value)), " ")
	value = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(value)
	fmt.Fprintf(b, ` %s="%s"`, name, value)
}

func optionLine(b *strings.Builder, indent string, o InboxQuestionOption, recommended string, chosen *QuestionChoice) {
	fmt.Fprintf(b, "%s- %s: %s", indent, o.ID, o.Label)
	if o.Description != "" {
		fmt.Fprintf(b, ". %s", o.Description)
	}
	if o.ID == recommended {
		b.WriteString(" [recommended]")
	}
	if chosen != nil && chosen.ID == o.ID {
		b.WriteString(" [chosen]")
	}
	b.WriteString("\n")
}

// answerBlock is what the asking agent is told when its question closes. It stands on its
// own: a question can wait for days, and by then the agent may remember nothing of asking.
// Every word in it is the agent's own, kept when it asked, or the answerer's note; the tag
// cannot be opened or closed from inside either.
func answerBlock(q InboxQuestion) string {
	res := q.Resolution
	if res == nil {
		res = &QuestionResolution{}
	}
	outcome, who := q.State, "operator"
	if res.By == "delegate" {
		who = "delegate"
	}
	var b strings.Builder
	b.WriteString("<" + answerTag)
	answerAttr(&b, "question", q.ID)
	answerAttr(&b, "key", q.Key)
	answerAttr(&b, "outcome", outcome)
	answerAttr(&b, "by", who)
	if who == "delegate" {
		answerAttr(&b, "via", res.Via)
	}
	answerAttr(&b, "asked", ts(q.AskedAt))
	answerAttr(&b, "at", ts(res.At))
	b.WriteString(">\n")

	var in strings.Builder
	fmt.Fprintf(&in, "Question: %s\n", q.Title)
	if q.State == QuestionDropped {
		in.WriteString("\nDropped: nobody will answer this question. Stop waiting for it.\n")
	}
	if q.Resume != "" {
		fmt.Fprintf(&in, "\nYour note to yourself when you asked:\n%s\n", strings.TrimSpace(q.Resume))
	}
	if text := questionBodyText(q.Body); text != "" {
		fmt.Fprintf(&in, "\nThe question as you wrote it, text only:\n%s\n", text)
	}
	answerer := "The person's"
	if who == "delegate" {
		answerer = "The delegate's"
	}
	note := cutText(strings.TrimSpace(res.Text), answerNoteBytes)
	if len(q.Parts) == 0 {
		in.WriteString("\nOptions:\n")
		for _, o := range q.Options {
			optionLine(&in, "", o, q.Recommended, res.Option)
		}
		if q.State == QuestionAnswered {
			in.WriteString("\n")
			switch {
			case res.Option != nil:
				fmt.Fprintf(&in, "Chosen: %s (%s)\n", res.Option.ID, res.Option.Label)
				if note != "" {
					fmt.Fprintf(&in, "%s note: %s\n", answerer, note)
				}
			default:
				fmt.Fprintf(&in, "No option was chosen. %s answer, in their own words: %s\n", answerer, note)
			}
		}
	} else {
		answers := map[string]QuestionPartAnswer{}
		for _, a := range res.Answers {
			answers[a.ID] = a
		}
		in.WriteString("\nQuestions:\n")
		for i, p := range q.Parts {
			fmt.Fprintf(&in, "%d. %s (%s): %s\n", i+1, p.ID, p.Header, p.Text)
			a, answered := answers[p.ID]
			for _, o := range p.Options {
				optionLine(&in, "   ", o, p.Recommended, a.Option)
			}
			switch {
			case !answered:
			case a.Option != nil:
				fmt.Fprintf(&in, "   Chosen: %s (%s)\n", a.Option.ID, a.Option.Label)
			default:
				fmt.Fprintf(&in, "   No option was chosen. In their own words: %s\n", a.Text)
			}
		}
		if q.State == QuestionAnswered && note != "" {
			fmt.Fprintf(&in, "\n%s note: %s\n", answerer, note)
		}
	}
	fmt.Fprintf(&in, "\nThe full question, with its charts and images: question_read %s\n", q.ID)
	b.WriteString(GuardAnswerTag(in.String()))
	b.WriteString("</" + answerTag + ">")
	return b.String()
}

// answerOrigin is what a client draws an answer's row from. Only the machine sets it: a
// message that merely contains the tag stays ordinary text.
func answerOrigin(q InboxQuestion) map[string]any {
	res := q.Resolution
	origin := map[string]any{"kind": "question", "outcome": q.State, "questionId": q.ID, "key": q.Key, "title": q.Title,
		"by": res.By, "at": ts(res.At)}
	if res.Via != "" {
		origin["via"] = res.Via
	}
	if res.Option != nil {
		origin["option"] = res.Option
	}
	if res.Text != "" {
		origin["text"] = cutText(res.Text, answerNoteBytes)
	}
	if len(res.Answers) > 0 {
		headers := map[string]InboxQuestionPart{}
		for _, p := range q.Parts {
			headers[p.ID] = p
		}
		answers := make([]map[string]any, 0, len(res.Answers))
		for _, a := range res.Answers {
			one := map[string]any{"id": a.ID, "header": headers[a.ID].Header, "question": headers[a.ID].Text}
			if a.Option != nil {
				one["option"] = a.Option
			}
			if a.Text != "" {
				one["text"] = a.Text
			}
			answers = append(answers, one)
		}
		origin["answers"] = answers
	}
	return origin
}

// questionArgs are the arguments of question.answer and question.drop.
type questionArgs struct {
	QuestionID string `json:"questionId"`
	Revision   int64  `json:"revision"`
	Option     string `json:"option"`
	Answers    []struct {
		ID     string `json:"id"`
		Option string `json:"option"`
		Text   string `json:"text"`
	} `json:"answers"`
	Text string `json:"text"`
}

func choose(options []InboxQuestionOption, id, where string) (*QuestionChoice, error) {
	for _, o := range options {
		if o.ID == id {
			return &QuestionChoice{ID: o.ID, Label: o.Label}, nil
		}
	}
	return nil, errf("invalid", "%q is not one of %s options", id, where)
}

// resolveQuestion checks an answer against the question as it stands and makes its record.
func resolveQuestion(q InboxQuestion, a questionArgs) (*QuestionResolution, string, error) {
	res := &QuestionResolution{Text: strings.TrimSpace(a.Text)}
	if len(res.Text) > QuestionMaxNoteBytes {
		return nil, "", errf("invalid", "the note is over %d KiB", QuestionMaxNoteBytes>>10)
	}
	if len(q.Parts) == 0 {
		if len(a.Answers) > 0 {
			return nil, "", errf("invalid", "this question takes one option, not answers")
		}
		if a.Option == "" {
			if !q.FreeText {
				return nil, "", errf("invalid", "choose one of this question's options")
			}
			if res.Text == "" {
				return nil, "", errf("invalid", "an answer needs an option or some text")
			}
			return res, "in their own words", nil
		}
		choice, err := choose(q.Options, a.Option, "this question's")
		if err != nil {
			return nil, "", err
		}
		res.Option = choice
		return res, choice.Label, nil
	}
	if a.Option != "" {
		return nil, "", errf("invalid", "this card holds several questions: answer each in answers")
	}
	given := map[string]int{}
	for i, one := range a.Answers {
		if _, twice := given[one.ID]; twice {
			return nil, "", errf("invalid", "question %q is answered twice", one.ID)
		}
		given[one.ID] = i
	}
	if len(given) != len(q.Parts) {
		return nil, "", errf("invalid", "every question on the card needs an answer: this one holds %d", len(q.Parts))
	}
	var labels []string
	for _, p := range q.Parts {
		i, ok := given[p.ID]
		if !ok {
			return nil, "", errf("invalid", "question %q has no answer", p.ID)
		}
		one := QuestionPartAnswer{ID: p.ID, Text: strings.TrimSpace(a.Answers[i].Text)}
		switch option := a.Answers[i].Option; {
		case option != "" && one.Text != "":
			return nil, "", errf("invalid", "question %q takes an option or text, not both; a note for the whole card goes in text", p.ID)
		case option != "":
			choice, err := choose(p.Options, option, fmt.Sprintf("question %q's", p.ID))
			if err != nil {
				return nil, "", err
			}
			one.Option = choice
			labels = append(labels, choice.Label)
		case one.Text == "":
			return nil, "", errf("invalid", "question %q has no answer", p.ID)
		case !p.FreeText:
			return nil, "", errf("invalid", "choose one of question %q's options", p.ID)
		case utf8.RuneCountInString(one.Text) > QuestionMaxPartTextRunes:
			return nil, "", errf("invalid", "the answer to question %q is over %d characters", p.ID, QuestionMaxPartTextRunes)
		default:
			labels = append(labels, "in their own words")
		}
		res.Answers = append(res.Answers, one)
	}
	return res, strings.Join(labels, "; "), nil
}

// planQuestion closes a named agent's question for the person, as answered or dropped, and
// queues the turn that tells the agent, all in w: an answer is never recorded without being
// delivered, or delivered twice.
func (s *Service) planQuestion(ctx context.Context, l *live, sess *Session, w *Write, op string, args json.RawMessage, may Allowed) ([]func(), *InboxQuestion, error) {
	var a questionArgs
	_ = json.Unmarshal(args, &a)
	q, err := s.store.Question(ctx, strings.TrimSpace(a.QuestionID))
	if err != nil {
		return nil, nil, err
	}
	if q == nil || q.SessionID != sess.ID {
		return nil, nil, errf("not_found", "no such question in this session")
	}
	// Named agents never answer each other: only the person's own apps, an MCP client the
	// person allowed to steer, or the one agent the person handed this question to close it.
	by, via, ok := questionDecider(*q, may)
	if !ok {
		return nil, nil, errNotTheDecider("answers or drops")
	}
	if sess.Agent == nil {
		return nil, nil, errf("conflict", "the agent that asked is gone")
	}
	if !q.Open() {
		return nil, nil, &Error{Code: "conflict", Message: "this question has already been " + q.State, Reason: "closed"}
	}
	now := time.Now().UTC()
	res, detail := &QuestionResolution{}, ""
	state, step := QuestionDropped, questionDropped
	if op == questionAnswerOp {
		if a.Revision != q.Revision {
			return nil, nil, &Error{Code: "conflict", Message: "the question changed since it was read: read it again before answering", Reason: "revision"}
		}
		if res, detail, err = resolveQuestion(*q, a); err != nil {
			return nil, nil, err
		}
		state, step = QuestionAnswered, questionAnswered
	}
	// Who decided comes from the key the command arrived under: neither a delegated key nor
	// the agent a question was handed to can pass its answer off as the person's.
	res.By, res.ClientID, res.At = "user", may.ClientID, now
	if via != "" {
		res.By, res.Via = "delegate", via
	}
	q.State, q.Resolution, q.UpdatedAt, q.ClosedAt = state, res, now, &now
	in := TurnInput{MessageID: newID("itm"), Text: answerBlock(*q), Scheduled: true, answer: true, origin: answerOrigin(*q), questionID: q.ID}
	w.questions = append(w.questions, questionWrite{question: q, id: q.ID, steps: []questionStep{{typ: step, by: by, detail: clipDetail(detail)}}})
	after, err := s.planSend(ctx, l, sess, w, in, "queue")
	if err != nil {
		return nil, nil, err
	}
	return after, q, nil
}

func clipDetail(s string) string {
	if len(s) <= 512 {
		return s
	}
	cut := s[:512]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// joinAnswerTurn is the queued turn a new answer goes into, if one waits with room: clearing
// ten questions in a minute costs the agent one or two turns, not ten.
func (s *Service) joinAnswerTurn(ctx context.Context, sessionID string, size int) (*Turn, error) {
	queued, err := s.store.TurnsWithStatus(ctx, sessionID, TurnQueued)
	if err != nil {
		return nil, err
	}
	for i := len(queued) - 1; i >= 0; i-- {
		if queued[i].Trigger != answerTrigger {
			continue
		}
		items, err := s.store.TurnMessages(ctx, queued[i].ID)
		if err != nil {
			return nil, err
		}
		held := 0
		for _, item := range items {
			held += len(messageText(item))
		}
		if held+size <= answerTurnBytes {
			return queued[i], nil
		}
		return nil, nil
	}
	return nil, nil
}

func messageText(item *Item) string {
	var b struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(item.Body, &b)
	return b.Text
}

// answersDelivered notes, on each question a turn answers, that the turn was handed to the
// agent.
func (s *Service) answersDelivered(ctx context.Context, w *Write, turnID string) error {
	items, err := s.store.TurnMessages(ctx, turnID)
	if err != nil {
		return err
	}
	for _, item := range items {
		var b struct {
			Origin struct {
				QuestionID string `json:"questionId"`
			} `json:"origin"`
		}
		_ = json.Unmarshal(item.Body, &b)
		if b.Origin.QuestionID != "" {
			w.questions = append(w.questions, deliveredStep(b.Origin.QuestionID))
		}
	}
	return nil
}

func deliveredStep(questionID string) questionWrite {
	return questionWrite{id: questionID, steps: []questionStep{{typ: questionDelivered, by: questionActor{Kind: "host"}}}}
}
