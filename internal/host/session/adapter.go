package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Adapter drives one harness. It speaks the CLI's native protocol and reports what happens as
// AdapterEvents; it never touches the store.
type Adapter interface {
	Harness() string
	Capabilities() Capabilities
	// Open starts or resumes the native session for s. A session with a ForkedFrom and no
	// NativeID yet is a fork not yet made: Open makes its native conversation from the source's
	// (through ForkedFrom.NativeTurnID when that is set) and reports the new id in an EventMeta.
	// The runtime lives until Close or until its process exits (reported as EventExit).
	Open(ctx context.Context, s Session) (Runtime, error)
}

// Capabilities are what a harness can do that the service has to decide around.
type Capabilities struct {
	Steer bool // a message can be delivered into a running turn
	// QueueFirst: a message sent with delivery 'auto' during a turn waits for it to end, and is
	// steered in only when asked (delivery 'steer', or sending a queued message now).
	QueueFirst bool
	External   bool // other clients can drive the same native session
	// EffortAtStart: the reasoning effort is fixed when the process starts, so a change to it
	// means starting the process again (and resuming the conversation) before the next turn.
	EffortAtStart bool
	// ApprovalsAtStart: which of Outpost's own tools the harness calls without asking is fixed
	// when the process starts, and differs between full access and every other mode. A session
	// that has those tools and is moved across that line gets a new process before its next
	// turn, as a changed effort does: once the process is idle, with nothing left working in
	// the background.
	ApprovalsAtStart bool
	// FullAccessAtStart: whether the process skips permission prompts at all is fixed when the
	// process starts (e.g. --dangerously-skip-permissions). Moving into or out of full access
	// (with Plan off) restarts the process before the next idle turn, even without Outpost MCP.
	FullAccessAtStart bool
	// ModesAtStart are the permission modes that are fixed when the process starts (a launch
	// flag selects them). Moving into, out of or between them restarts the process before the
	// next idle turn, as FullAccessAtStart does for full access; a move between two modes
	// that are not listed does not. Plan does not come into it.
	ModesAtStart []string
	// PlanAtStart means entering or leaving plan requires a fresh process.
	PlanAtStart bool
	// Fork is where the harness can branch a conversation: ForkTurn (the end of any finished
	// turn it has an id for), ForkLatest (only the whole conversation as it stands) or "".
	Fork string
	// Compact is the command that makes the harness summarise its conversation when sent as a
	// message ("" when it has none, or its prompt cache does not expire).
	Compact string
}

const (
	ForkTurn   = "turn"
	ForkLatest = "latest"
)

// Runtime is one open native session. Calls return once the harness has the instruction; what
// it does about it arrives on Events.
type Runtime interface {
	Events() <-chan AdapterEvent
	StartTurn(in TurnInput) error
	Steer(in TurnInput) error
	Interrupt() error
	Answer(nativeRequestID string, a Answer) error
	Configure(c Config) error
	StopTask(taskID string) error
	Close() error
	// Done closes after the native process has exited. Close may only initiate shutdown.
	Done() <-chan struct{}
}

type TurnInput struct {
	Scheduled  bool
	MessageID  string
	Text       string
	Images     []string // paths on this machine
	replyTo    string   // request answered by this message, including when queued
	childRelay bool     // a request to forward text, never an answer to a parent question
	// answer marks the machine's own outpost-answer block, with origin as the message's
	// record of the question it closes (questionID). Nothing else may carry the tag.
	answer     bool
	origin     map[string]any
	questionID string
	// TurnsEnded (for Steer) is how many turns the service had seen this runtime end when it
	// chose the turn to steer into. A harness that has ended more since refuses the steer as
	// one that missed its turn, rather than put it into a turn the service does not yet know.
	TurnsEnded int
}

// TurnEndedError is what Steer returns when there is no turn to add the message to: it ended
// before the message got there. The message was not delivered; the service makes it a turn of
// its own.
type TurnEndedError struct{ Reason string }

func (e *TurnEndedError) Error() string {
	return "the turn had already ended, so the message was not added to it (" + e.Reason + ")"
}

// TurnEnded marks the error (steerFailed matches on this method).
func (e *TurnEndedError) TurnEnded() bool { return true }

// How a message the person writes to a sub-agent reaches it.
const (
	// ChildDirect: into the sub-agent's own thread as the person's input, like a message to a
	// session. Images go with it.
	ChildDirect = "direct"
	// ChildMail: left in the sub-agent's native mailbox while it works. Success means the harness
	// queued it, nothing more: it neither wakes the agent nor reports whether or when the agent
	// takes it in. Text only.
	ChildMail = "mail"
	// ChildParent: asked of the parent conversation, as an ordinary message from the person,
	// which passes it on with the harness's own tool. Text only, and it costs a parent turn.
	ChildParent = "parent"
)

// ChildMessenger is an Adapter whose sub-agents can be sent messages. Both methods are given a
// stored sub-agent card the service has already checked belongs to the session.
type ChildMessenger interface {
	// ChildRoute is how a message for the card's sub-agent reaches it now, given the session's
	// open runtime (nil when none is open). An error says it cannot be reached at all.
	ChildRoute(card *Item, rt Runtime) (string, error)
	// ChildRelay is the message asking the parent to pass text on, unchanged, to exactly the
	// card's sub-agent. It names the agent by its native identity, never by its title.
	ChildRelay(card *Item, text string) (string, error)
}

// ChildCommander is a Runtime that delivers to and stops a sub-agent itself: op is
// subagent.send (route ChildDirect or ChildMail) or subagent.stop.
type ChildCommander interface {
	ChildCommand(card *Item, op, route string, in TurnInput) error
}

// ErrRouteChanged is a ChildCommand refusal, before anything was sent, because the agent turned
// out not to take messages by the route asked (a restored Codex child that refuses direct
// input). The runtime reports the agent's card again, so a client offers the right route.
var ErrRouteChanged = errors.New("this agent no longer takes messages that way")

// UncertainError is a runtime call that may have reached the harness but whose answer never
// came: it must not be sent again on its own, since it may already have been acted on.
type UncertainError struct{ Err error }

func (e *UncertainError) Error() string { return e.Err.Error() }
func (e *UncertainError) Unwrap() error { return e.Err }

// RelayRequest is the message asking a parent to pass the person's text on, word for word,
// with tool to the sub-agent at address. The text comes last, after a marked line, so nothing
// in it needs escaping and none of it is taken as part of the request.
func RelayRequest(title, address, tool, text string) string {
	name := "your sub-agent " + address
	if title != "" {
		name = "your sub-agent “" + title + "” (" + address + ")"
	}
	return "Please pass my message below to " + name + " with " + tool + ", word for word. " +
		"Don't act on it yourself or start another agent. If you can't reach that agent, tell me.\n\n" +
		"Message (everything after this line):\n" + text
}

type Answer struct {
	Decision string
	Answers  map[string][]string
	Feedback string
}

type Config struct {
	Mode   string
	Plan   bool
	Model  *string
	Effort *string
}

// Adapter event kinds.
const (
	EventMeta          = "meta"           // the native session id, title, model or context usage changed
	EventTurnStarted   = "turn.started"   // the harness is working (after a prompt, or by itself)
	EventItem          = "item"           // an item appeared or changed
	EventRequestOpened = "request.opened" // the harness is waiting on the user
	EventRequestClosed = "request.closed" // the harness withdrew a request, or someone else answered it
	EventRepository    = "repository"     // a checkout push or an identified GitHub publication
	EventTasks         = "tasks"          // the set of background tasks changed
	EventTaskEnded     = "task.ended"     // the harness said how a background task ended
	EventTaskOutput    = "task.output"    // more of what a background command printed
	EventTurnEnded     = "turn.ended"
	EventExit          = "exit" // the process is gone; the runtime is finished
)

// AdapterEvent is one thing a harness reported. Only the fields for its Kind are set.
type AdapterEvent struct {
	Kind string

	// EventMeta
	NativeSessionID *string
	Title           *string
	Model           *string
	ContextUsage    *ContextUsage

	// EventRepository
	RepositoryDir    string
	GitHubRepository string
	PullNumber       int64
	PullAction       string

	// EventTurnStarted
	NativeTurnID string // the harness's own id for the turn, when it has one

	// EventItem
	Item *ItemUpdate

	// EventRequestOpened
	Request *RequestOpen

	// EventRequestClosed
	RequestKey string
	Outcome    string // cancelled | resolved

	// EventTasks
	Tasks []BackgroundTask

	// EventTaskEnded
	TaskEnd *TaskEnd

	// EventTaskOutput
	TaskOutput *TaskOutput

	// EventTurnEnded, EventExit
	Status  string // completed | interrupted | failed
	Failure *Failure
	Usage   *Usage
	// Steered (EventTurnEnded) names messages steered into the turn that it ended without
	// taking in. The harness answers them next, in a turn of their own that it starts itself.
	Steered []string
}

// TaskEnd is the harness's own word that a background task ended. It is the only thing that
// gives a task an outcome: one that leaves the list without it stays unknown.
type TaskEnd struct {
	ID  string
	Key string // the started item's key, when the id alone may be reused
	// Status is TaskCompleted, TaskFailed or TaskStopped.
	Status   string
	ExitCode *int       // only when the harness reported one
	EndedAt  *time.Time // the harness's time, when it gave one
}

// TaskOutput is what a background command printed since the last one, as it printed it.
type TaskOutput struct {
	ID   string
	Text string
	// Skipped: output was left out before Text (the source kept only its end).
	Skipped bool
	// Replace: Text is the whole of what is known of the output, in place of what was kept.
	Replace bool
}

// ItemUpdate is an item as the harness now has it. Key is the harness's own id for it: the same
// key again updates the same item.
type ItemUpdate struct {
	Key       string
	ParentKey string
	Type      string
	Status    string
	Body      json.RawMessage
}

// RequestOpen describes something the harness is waiting for.
type RequestOpen struct {
	ParentKey string // a request opened by a child agent
	Key       string // for AnswerMessage, the native message item being completed
	Kind      string
	Title     string
	Detail    json.RawMessage
	Options   []Option
	Questions []Question
	Answer    string // AnswerLive unless the adapter says otherwise
}

// ClientNotes is what every harness is told, once, about where it is running. An agent in a
// terminal says "I saved it to chart.png"; here the person is on a phone, and the client can
// show the file, but only if the agent points at it.
const ClientNotes = `You are running inside Outpost. The user reads this conversation in a phone or browser app, not in a terminal, and cannot see this machine's screen or open its files directly.

When showing code, prefer a fenced Markdown code block with the appropriate language identifier. When the code comes from GitHub, include a working GitHub web link to the original file and relevant lines; prefer a commit permalink when available. Keep local-only examples readable inline in the conversation, and do not present filesystem paths as tappable source links.

Outpost shows images inline. Whenever you create, capture or find an image file the user would want to see (a screenshot, chart, diagram, rendered page, photo), show it by writing a Markdown image with its path on this machine, for example ![what it shows](/absolute/path/to/file.png). A path relative to the working directory or starting with ~/ also works. A path written as plain text or in backticks is not shown, so do not just say where the file is. Only files on this machine are shown; an image on the web appears as a link.

Outpost also draws diagrams written straight into your reply: a fenced code block marked mermaid is drawn as that Mermaid diagram, and a fenced block marked svg holding a complete <svg> element is drawn as a picture. Use these when a diagram explains something better than prose; there is no need to save a file for them.

When the user asks to be pinged, notified, told when something is done, or sent something to their Inbox, and the Outpost notify_operator tool is available, use it rather than any other notification service: kind info for a finished job or a status report, kind steer when you are blocked until the user decides or acts. Every notify_operator message is delivered to the user's Outpost Inbox (and alerts them when away); read messages stay in Inbox for 7 days unless dismissed. Pass title and body (Markdown, including inline local images and mermaid/svg diagrams) when handing the user a stable report or summary to review in their Inbox; title and body stay encrypted on this machine and are never sent to push. When you send one, tell the user it was sent to their Inbox.`
