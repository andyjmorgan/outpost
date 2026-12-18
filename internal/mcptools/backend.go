// Package mcptools is Outpost's one MCP tool registry. The public MCP service (claude.ai,
// laptops; internal/mcpserver) and each machine's on-device server (outpost-host mcp, for its
// named agents) serve the same tools from here, each through its own Backend: the public one
// reaches machines over the relay with the account's MCP key, the on-device one answers on the
// machine itself. Each tool is tagged with where it is served (Place), so moving a tool is a
// one-line change and the two never drift.
package mcptools

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Place says which servers carry a tool.
type Place int

const (
	// Public tools are served only by the public MCP service.
	Public Place = 1 << iota
	// Device tools are served only by a machine's on-device server.
	Device
	// Both servers carry the tool.
	Both = Public | Device
)

// Caller is whoever a Backend says made a tool call; only the Backend looks inside.
type Caller any

// Conn is an open line to one machine: the methods of the host wire.
type Conn interface {
	Call(ctx context.Context, method string, params, result any) error
	Close()
}

// Host is a machine as a Backend lists it.
type Host struct {
	ID           string `json:"hostId"`
	Name         string `json:"name"`
	DisplayName  string `json:"displayName"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agentVersion"`
	Online       bool   `json:"online"`
	HostKey      string `json:"hostKey"`
}

// relayHost is the name the tools grew up with.
type relayHost = Host

// Backend is what the tools need from the server serving them.
type Backend interface {
	// Caller names who made the call (an error: not signed in).
	Caller(req *mcp.CallToolRequest) (Caller, error)
	// Access is what the caller's account allows MCP to do.
	Access(ctx context.Context, u Caller) (Access, error)
	// Hosts lists the machines the caller can reach.
	Hosts(ctx context.Context, u Caller) ([]Host, error)
	// Dial opens a line to one of them. With a nil Conn, access says why (AccessOffline, …).
	Dial(ctx context.Context, u Caller, h Host) (c Conn, access string, err error)
	// KeyID is the id machines list the caller's key under (whoami).
	KeyID(u Caller) (string, error)
	// Identity is the caller's account, as far as the backend knows it (whoami).
	Identity(u Caller) WhoAmI
	// GitHubGet reads one of the account's GitHub discovery endpoints (path and query).
	GitHubGet(ctx context.Context, u Caller, path string, out any) error
	// GroupsList, GroupCreate, GroupRename and GroupMember reach the account's groups on
	// Activity (docs/contract.md, section 10b). The server's refusals are *GroupError.
	GroupsList(ctx context.Context, u Caller) (wire.GroupsListResult, error)
	GroupCreate(ctx context.Context, u Caller, requestKey, name string) (wire.ActivityGroup, error)
	GroupRename(ctx context.Context, u Caller, id, name, revision string) (wire.ActivityGroup, error)
	// GroupMember puts a session in a group, or with groupID "" takes it out of its group.
	GroupMember(ctx context.Context, u Caller, hostID, sessionID, groupID string) error
}

// errUnsupported: the backend has no way to do this.
var errUnsupported = errors.New("not available here")

// Tools serves the registry through one Backend.
type Tools struct {
	b Backend
	// NotifyOperator queues a push through this machine's authenticated relay connection.
	NotifyOperator func(ctx context.Context, message *string, kind string) error
	// NotifyInbox persists a durable E2EE Inbox note (with optional title/body) and notifies
	// the operator. When nil, notify_operator falls back to NotifyOperator.
	NotifyInbox func(ctx context.Context, message *string, kind string, title, body *string) error
	// Handoff runs a transfer for the attributed local session and arranges to
	// complete it only after the current turn finishes successfully.
	Handoff func(context.Context, func(wire.Session, func() error) error) error
	// LocalTarget returns this machine's ID and the calling session's ID when outpost-local
	// attributed the caller to a tracked session process on this machine.
	LocalTarget func() (machine, session string, ok bool)
	// Reply serves session_start's reply (outpost-local only; nil: not offered).
	Reply *ReplyWatch
	// WebURL is the web app's origin, for links to chats.
	WebURL string
	// Version is the serving program's version.
	Version string
	// Via is how an answer given through this server is recorded on the machine.
	Via string
}

// New returns the tools served through b.
func New(b Backend, webURL, version, via string) *Tools {
	return &Tools{b: b, WebURL: webURL, Version: version, Via: via}
}

func (s *Tools) hosts(ctx context.Context, u Caller) ([]Host, error) { return s.b.Hosts(ctx, u) }

func (s *Tools) dial(ctx context.Context, u Caller, h Host) (Conn, string, error) {
	return s.b.Dial(ctx, u, h)
}

func (s *Tools) access(ctx context.Context, u Caller) (Access, error) { return s.b.Access(ctx, u) }
