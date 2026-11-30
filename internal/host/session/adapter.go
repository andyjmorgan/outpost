package session

import (
	"context"
	"encoding/json"
)

// Adapter drives one harness. It speaks the CLI's native protocol and reports what happens as
// AdapterEvents; it never touches the store.
type Adapter interface {
	Harness() string
	Capabilities() Capabilities
	// Open starts or resumes the native session for s. The runtime lives until Close or until
	// its process exits (reported as EventExit).
	Open(ctx context.Context, s Session) (Runtime, error)
}

// Capabilities are what a harness can do that the service has to decide around.
type Capabilities struct {
	Steer    bool // a message can be delivered into a running turn
	External bool // other clients can drive the same native session
	// EffortAtStart: the reasoning effort is fixed when the process starts, so a change to it
	// means starting the process again (and resuming the conversation) before the next turn.
	EffortAtStart bool
}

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
}

type TurnInput struct {
	MessageID string
	Text      string
	Images    []string // paths on this machine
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
	EventTasks         = "tasks"          // the set of background tasks changed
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

	// EventItem
	Item *ItemUpdate

	// EventRequestOpened
	Request *RequestOpen

	// EventRequestClosed
	RequestKey string
	Outcome    string // cancelled | resolved

	// EventTasks
	Tasks []BackgroundTask

	// EventTurnEnded, EventExit
	Status  string // completed | interrupted | failed
	Failure *Failure
	Usage   *Usage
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
	Key       string
	Kind      string
	Title     string
	Detail    json.RawMessage
	Options   []Option
	Questions []Question
	Answer    string // AnswerLive unless the adapter says otherwise
}
