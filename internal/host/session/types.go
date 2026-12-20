// Package session is the host's record of coding sessions and the one contract every client
// uses to watch and drive them (docs/contract.md). A harness adapter speaks the CLI's native
// protocol; this package turns what it reports into sessions, turns, items and requests, keeps
// them in SQLite, and publishes each change as a sequenced event.
package session

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Harnesses.
const (
	HarnessAntigravity = "antigravity"
	HarnessClaude      = "claude"
	HarnessCodex       = "codex"
	HarnessGrok        = "grok"
	HarnessOpenCode    = "opencode"
	HarnessPi          = "pi"
)

// Session status: the state of its latest turn. Whether a CLI process is alive is not status.
const (
	StatusIdle     = "idle"
	StatusStarting = "starting"
	StatusRunning  = "running"
	StatusWaiting  = "waiting" // on the user: an approval or a question
	StatusFailed   = "failed"
)

// Turn status.
const (
	TurnQueued      = "queued"
	TurnStarting    = "starting"
	TurnRunning     = "running"
	TurnWaiting     = "waiting"
	TurnCompleted   = "completed"
	TurnInterrupted = "interrupted"
	TurnFailed      = "failed"
)

// Item status.
const (
	ItemRunning     = "running"
	ItemWaiting     = "waiting"
	ItemCompleted   = "completed"
	ItemFailed      = "failed"
	ItemInterrupted = "interrupted"
	ItemDeclined    = "declined" // the user said no
	ItemBlocked     = "blocked"  // a rule, classifier or hook refused it without asking
)

// Request status, and how an answer can be delivered.
const (
	RequestPending   = "pending"
	RequestResolved  = "resolved"
	RequestExpired   = "expired"
	RequestCancelled = "cancelled"

	AnswerLive    = "live"    // a callback in the running process
	AnswerMessage = "message" // reply by sending a normal message
	AnswerNone    = "none"
)

// Permission modes understood by the host. An adapter may restrict them.
const (
	ModeAsk         = "ask"
	ModeAcceptEdits = "accept-edits"
	ModeAuto        = "auto"
	ModeFullAccess  = "full-access"
)

// Event types. Every event carries the whole entity as it now stands.
const (
	EventSessionUpdated     = "session.updated"
	EventSessionTagsChanged = "session.tags.changed"
	EventSessionRemoved     = "session.removed"
	EventTurnUpdated        = "turn.updated"
	EventTurnRemoved        = "turn.removed"
	EventItemUpdated        = "item.updated"
	EventRequestUpdated     = "request.updated"
)

type Git struct {
	Repo     string  `json:"repo"`
	Branch   *string `json:"branch"`
	Worktree *string `json:"worktree"`
}

type Failure struct {
	Class   string     `json:"class"` // usage_limit | provider | transport | start | permission | unknown
	Message string     `json:"message"`
	ResetAt *time.Time `json:"resetAt,omitempty"`
}

// Error makes a Failure an error an adapter can return from Open: the turn that needed the
// session then fails with this class and message, not as a lost connection.
func (f *Failure) Error() string { return f.Message }

type ContextUsage struct {
	Used   int64 `json:"used"`
	Window int64 `json:"window"`
}

type Usage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Reasoning  int64 `json:"reasoning"`
}

type PendingRef struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
}

type BackgroundTask struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// The card of the tool call that started it, so a client can take you there.
	ItemID string `json:"itemId,omitempty"`
	// When it started, on this machine's clock.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// A sub-agent's type, how many tools it has used and the last of them.
	AgentType string `json:"agentType,omitempty"`
	Tools     int    `json:"tools,omitempty"`
	LastTool  string `json:"lastTool,omitempty"`
	// A command's latest line of output.
	Output string `json:"output,omitempty"`
	// What a background command runs and where, when the harness says.
	Command string `json:"command,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	// Status is running while the harness lists the task. A task that ends is moved to the
	// session's RecentTasks as completed, failed or stopped when the harness said so, and as
	// unknown when it only stopped listing it: leaving the list is not evidence of success.
	Status string `json:"status,omitempty"`
	// When it ended and its exit code, only when the harness reported them.
	EndedAt  *time.Time `json:"endedAt,omitempty"`
	ExitCode *int       `json:"exitCode,omitempty"`
	// CanStop: the harness can stop this one task (task.stop) without touching the others.
	CanStop bool `json:"canStop"`

	// For the adapter and the service: the started item's key, and the file a command writes to.
	Key        string `json:"-"`
	OutputFile string `json:"-"`
}

// Task statuses. Only TaskRunning is ever in a session's BackgroundTasks.
const (
	TaskRunning   = "running"
	TaskCompleted = "completed"
	TaskFailed    = "failed"
	TaskStopped   = "stopped"
	TaskUnknown   = "unknown"
)

// AgentProfile is the small, listable part of a named agent. Its permanent chat
// ID is its identity. The private document is stored separately from watch events.
type AgentProfile struct {
	Job             string     `json:"job"`
	IconURL         string     `json:"iconUrl"`
	IconColor       string     `json:"iconColor,omitempty"`
	FavoritedAt     *time.Time `json:"favoritedAt,omitempty"`
	HistoryThrough  int        `json:"historyThrough,omitempty"`
	PendingTimers   bool       `json:"pendingTimers,omitempty"`
	FavoriteCleared bool       `json:"favoriteCleared,omitempty"`
	Revision        string     `json:"revision"`
}

// Session is one conversation with a harness, in one folder on this machine.
type Session struct {
	Preparation *Preparation  `json:"preparation,omitempty"`
	ID          string        `json:"id"`
	Agent       *AgentProfile `json:"agent,omitempty"`
	MCPURL      string        `json:"-"` // filled only when opening a named agent
	// LocalMCP is the command line of the on-device Outpost MCP server (outpost-local), filled
	// when opening the session while it is on.
	LocalMCP      []string `json:"-"`
	RequireResume bool     `json:"-"` // a missing transcript would lose an established conversation
	Instructions  string   `json:"-"` // filled only when opening a named agent
	Harness       string   `json:"harness"`
	Profile       string   `json:"profile,omitempty"`
	NativeID      *string  `json:"nativeId"`
	Title         *string  `json:"title"`
	// TitleBy says where the title came from: "prompt" (the first thing asked), "harness" (the
	// agent named the conversation) or "user" (renamed by hand, which nothing overrides).
	TitleBy         string                    `json:"titleBy,omitempty"`
	Cwd             string                    `json:"cwd"`
	Git             *Git                      `json:"git"`
	Repositories    []wire.SessionRepository  `json:"repositories,omitzero"`
	PullRequests    []wire.SessionPullRequest `json:"pullRequests,omitempty"`
	Model           *string                   `json:"model"`
	Effort          *string                   `json:"effort"`
	Mode            string                    `json:"mode"`
	Plan            bool                      `json:"plan"`
	Status          string                    `json:"status"`
	ActiveTurnID    *string                   `json:"activeTurnId"`
	PendingRequest  *PendingRef               `json:"pendingRequest"`
	BackgroundTasks []BackgroundTask          `json:"backgroundTasks"`
	// RecentTasks are background commands that have ended, newest first, kept (with their
	// retained output, session.taskOutput) so they can still be looked at. At most
	// recentTaskLimit.
	RecentTasks  []BackgroundTask `json:"recentTasks,omitempty"`
	LastError    *Failure         `json:"lastError"`
	ContextUsage *ContextUsage    `json:"contextUsage"`
	External     bool             `json:"external"`
	CreatedAt    time.Time        `json:"createdAt"`
	UpdatedAt    time.Time        `json:"updatedAt"`
	ArchivedAt   *time.Time       `json:"archivedAt"`
	ReloadedAt   *time.Time       `json:"reloadedAt,omitempty"`
	// ForkedFrom is set on a session that was branched off another one.
	ForkedFrom *ForkedFrom `json:"forkedFrom,omitempty"`
	// Reminder is the owner's reminder about this session, while one is set.
	Reminder *Reminder `json:"reminder,omitempty"`
	// OwnedWorktree is the worktree this machine made for the session (tidy.go). Only the
	// host sets it, when it makes one: a client's git field never makes a session an owner.
	OwnedWorktree *wire.SessionOwnedWorktree `json:"ownedWorktree,omitempty"`
	// Unread is set when an idle worker session has output the owner has not seen yet, or was
	// manually marked unread. Never set for named agents or archived sessions.
	Unread             bool       `json:"unread,omitempty"`
	UnreadSeq          int64      `json:"unreadSeq,omitempty"`
	UnreadAt           *time.Time `json:"unreadAt,omitempty"`
	LastMessagePreview string     `json:"lastMessagePreview,omitempty"`
}

// ForkedFrom says where a forked session came from. The fork carries the source's conversation
// through the end of one turn. Its own native conversation is made from the source's the first
// time its agent is opened: until then the session has no NativeID, and that is what tells an
// adapter to fork rather than start or resume.
type ForkedFrom struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`            // the source's name when it was forked
	ItemID    string `json:"itemId,omitempty"` // the reply it was forked from, when one was named
	TurnID    string `json:"turnId"`           // the source's last turn carried over
	NativeID  string `json:"nativeId"`         // the source's native conversation
	// NativeTurnID is the harness's own id for that turn, when it can fork at a turn. Empty means
	// the native fork takes the source's whole conversation as it stands when it is made.
	NativeTurnID string `json:"nativeTurnId,omitempty"`
	// Inexact: the source had carried on by the time a whole-conversation fork was made, so the
	// agent remembers more than this session shows. A notice in the session says so.
	Inexact bool `json:"inexact,omitempty"`
}

type Turn struct {
	ID             string     `json:"id"`
	SessionID      string     `json:"sessionId"`
	Ordinal        int        `json:"ordinal"`
	Status         string     `json:"status"`
	Trigger        string     `json:"trigger"`  // user | steer | background | continuation | scheduled
	NativeID       *string    `json:"nativeId"` // the harness's own id for the turn, when it has one
	ContinuationOf *string    `json:"continuationOf"`
	StartedAt      time.Time  `json:"startedAt"`
	EndedAt        *time.Time `json:"endedAt"`
	Usage          *Usage     `json:"usage"`
	Failure        *Failure   `json:"failure"`
}

// Item is one rendered row of a conversation. Body holds the fields of its Type.
type Item struct {
	ID           string          `json:"id"`
	SessionID    string          `json:"sessionId"`
	TurnID       string          `json:"turnId"`
	ParentItemID *string         `json:"parentItemId"`
	Ordinal      int             `json:"ordinal"`
	Type         string          `json:"type"`
	Status       string          `json:"status"`
	StartedAt    time.Time       `json:"startedAt"`
	EndedAt      *time.Time      `json:"endedAt"`
	NativeID     *string         `json:"nativeId"`
	Body         json.RawMessage `json:"body"`
}

type Option struct {
	Decision string `json:"decision"` // accept | accept_session | decline | cancel
	Label    string `json:"label"`
	Warning  string `json:"warning,omitempty"`
}

type Question struct {
	ID       string           `json:"id"`
	Text     string           `json:"text"`
	Header   string           `json:"header,omitempty"`
	Options  []QuestionOption `json:"options"`
	Multi    bool             `json:"multi"`
	FreeText bool             `json:"freeText"`
	// Optional says the question may be left unanswered (a form field the tool server does
	// not require). Without it every question needs an answer.
	Optional bool `json:"optional,omitempty"`
	// Default is the answer filled in before the person changes it: option labels, or the
	// text of a free-text answer. Nil is no default; empty is a default of none chosen.
	Default []string `json:"default,omitzero"`
	// Input says what a free-text answer must be: "number" or "integer". Empty is any text.
	Input string `json:"input,omitempty"`
}

type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type Resolution struct {
	Decision string              `json:"decision,omitempty"`
	Answers  map[string][]string `json:"answers,omitempty"`
	Feedback string              `json:"feedback,omitempty"`
	By       string              `json:"by"` // user | delegate | host | harness
	// Via names what answered for the person when By is delegate: a service they granted a key.
	Via string    `json:"via,omitempty"`
	At  time.Time `json:"at"`
}

// Request is something the harness is waiting on the user for.
type Request struct {
	ID         string          `json:"id"`
	SessionID  string          `json:"sessionId"`
	TurnID     string          `json:"turnId"`
	ItemID     string          `json:"itemId"`
	NativeID   string          `json:"-"`
	Kind       string          `json:"kind"` // command | file_change | tool | question | elicitation | plan
	Status     string          `json:"status"`
	Title      string          `json:"title"`
	Detail     json.RawMessage `json:"detail"`
	Options    []Option        `json:"options"`
	Questions  []Question      `json:"questions"`
	Answer     string          `json:"answer"`
	Resolution *Resolution     `json:"resolution"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// Event is one committed change: the entity as it now stands.
type Event struct {
	Seq       int64           `json:"seq"`
	At        time.Time       `json:"at"`
	CommandID *string         `json:"commandId"`
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	Entity    json.RawMessage `json:"entity"`
}

// Command is every mutation a client can ask for. ID is the client's idempotency key.
type Command struct {
	handoffTurn string          // automatic archive after this specific successful turn, never from the wire
	ID          string          `json:"id"`
	SessionID   string          `json:"sessionId,omitempty"`
	Op          string          `json:"op"`
	Args        json.RawMessage `json:"args,omitempty"`
}

// newID returns a time-ordered id (UUIDv7) with a prefix, so ids sort by creation.
func newID(prefix string) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	if _, err := rand.Read(b[6:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return prefix + "_" + hex.EncodeToString(b[:])
}

func ptr[T any](v T) *T { return &v }
