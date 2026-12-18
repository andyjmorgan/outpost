// Package localmcp is the machine's on-device Outpost MCP server, outpost-local: the same tool
// registry as the public MCP service (internal/mcptools), served to sessions on this machine, with no sign-in.
//
// A session's harness starts `outpost-host mcp --socket <path>`, a stdio bridge to a
// per-user unix socket (mode 0600 in a 0700 directory) the running agent serves. Windows 10 and
// later have unix sockets too; there the socket is in the state directory under the user's
// profile, whose access control list stands in for the modes. Nothing secret
// is passed in its arguments or environment: who is calling comes from the operating system.
// The caller guard is best effort: the socket's peer must descend from a session process this
// agent spawned (its ancestry, from the kernel), so a terminal or anything else the user runs is
// refused and the refusal logged. (On Windows the kernel names the caller through
// SIO_AF_UNIX_GETPEERPID, and its ancestry comes from a process snapshot: see openurl.)
// Processes running as the same user are the user's responsibility; when this agent tracks no
// spawns the guard is only the socket's permissions, and it says so once.
//
// Calls it makes run on this machine as the local caller (rpc.LocalCaller): everything an
// owner's browser may do bar the account's own settings, always allowed, whatever the
// outside-app MCP setting says.
package localmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/openurl"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/usersock"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/mcptools"
)

// Scopes are what the local caller holds: all but admin (the account's settings: trust,
// grants, MCP).
var Scopes = []string{peer.ScopeView, peer.ScopeSteer, peer.ScopeFiles, peer.ScopeTerminal}

// SessionHint prefixes the spawn hint of a session process (the agent's harness CLIs); only
// processes under one may connect.
const SessionHint = "session:"

// Server is the on-device MCP server.
type Server struct {
	Router   *rpc.Router
	DeviceID string
	// Hello describes this machine (its name, system and version) for machines_list.
	Hello func() wire.HostHelloParams
	// Spawns knows the processes this agent started (nil: the guard is the socket alone).
	Spawns *openurl.Service
	// Enabled reports the server's switch (directory.snapshot's localMcp). Off: refused.
	Enabled func() bool
	// Grok is configured in the host environment. OpenCode, Pi and usage_read follow the account directory.
	Grok bool
	// Directory lists the account's other machines; Dialer opens a channel to one of them (nil:
	// this machine alone).
	Directory *peer.Directory
	Dialer    func(ctx context.Context, deviceID, sessionID string) (mcptools.Conn, error)
	// Owner is the account this machine is enrolled to (whoami).
	Owner string
	// GitHub lists the account's GitHub repositories or a repository's branches through the
	// control plane (github.list; nil: not here).
	GitHub func(ctx context.Context, p wire.GithubListParams) (json.RawMessage, error)
	// Groups makes one of the account's groups calls through the control plane (groups.list,
	// groups.create, groups.rename, groups.member; nil: not here). A refusal is its *wire.Error.
	Groups         func(ctx context.Context, method string, params any) (json.RawMessage, error)
	NotifyOperator func(context.Context, wire.HostNotifyOperatorParams) error
	NotifyInbox    func(context.Context, wire.HostNotifyOperatorParams, *string, *string) error
	Handoff        func(context.Context, string, func(wire.Session, func() error) error) error
	// SessionReply is the account's Session replies switch (directory.snapshot's sessionReply):
	// on, session_start takes reply. ReplyStall is how long a started session may show no
	// progress before its caller hears it has stalled (zero: mcptools' default).
	SessionReply func() bool
	ReplyStall   time.Duration
	// WebURL is the web app's origin, for links to chats.
	WebURL  string
	Version string
	Logf    func(format string, args ...any)

	refused  atomic.Int64
	degraded sync.Once
	ln       net.Listener
	path     string
	// life ends when Serve's context does: reply watches outlive the call that started them.
	life atomic.Pointer[context.Context]
}

// Refusals is how many callers the guard has refused since the agent started.
func (s *Server) Refusals() int64 { return s.refused.Load() }

// SocketPath is where an agent with state in stateDir serves the on-device MCP server: under the
// user's runtime directory on Linux ($XDG_RUNTIME_DIR/outpost), their caches on macOS, and the
// state directory otherwise. The name carries a hash of stateDir, so two agents of one user
// (an install and one under test) never share a socket.
func SocketPath(stateDir string) string { return usersock.Path(stateDir, "mcp") }

// Command is the command line a harness runs to reach the server at path.
func Command(binary, path string) []string { return []string{binary, "mcp", "--socket", path} }

// Listen opens the socket at path. A socket another live agent serves is left alone (an
// error); a stale one is replaced.
func (s *Server) Listen(path string) error {
	ln, err := usersock.Listen(path)
	if err != nil {
		return err
	}
	s.ln, s.path = ln, path
	return nil
}

// Launch is the command line a session's harness adds to reach this server (binary is this
// agent's executable), or nil while the server's switch is off: the harness then keeps today's
// configuration.
func (s *Server) Launch(binary string) []string {
	if s.path == "" || s.Enabled != nil && !s.Enabled() {
		return nil
	}
	return Command(binary, s.path)
}

// Path is the socket Listen opened.
func (s *Server) Path() string { return s.path }

// Serve accepts callers until ctx ends, then removes the socket.
func (s *Server) Serve(ctx context.Context) {
	s.life.Store(&ctx)
	go func() {
		<-ctx.Done()
		s.ln.Close()
		_ = os.Remove(s.path)
	}()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logf("outpost-local: accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handle(ctx, c)
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// ErrOff: the server's switch is off.
var ErrOff = errors.New("Outpost on this machine (outpost-local) is turned off by the Outpost server")

// Check is the caller guard: it says who the connecting process runs under, or why it is
// refused. Every refusal is logged and counted.
func (s *Server) Check(c net.Conn) (string, error) {
	if s.Enabled != nil && !s.Enabled() {
		return "", ErrOff
	}
	if s.Spawns == nil {
		s.degraded.Do(func() {
			s.logf("outpost-local: this agent tracks no session processes, so the caller guard is only the socket's permissions (same user)")
		})
		return "same user", nil
	}
	pid, err := s.Spawns.PeerOf(c)
	if err != nil {
		s.refuse(0, nil, err)
		return "", err
	}
	hint, chain, err := s.Spawns.Attribute(pid)
	if err == nil && !strings.HasPrefix(hint, SessionHint) {
		err = fmt.Errorf("%w: the caller runs under %s, not a session", openurl.ErrRefused, hint)
	}
	if err != nil {
		s.refuse(pid, chain, err)
		return "", err
	}
	return hint, nil
}

func (s *Server) refuse(pid int, chain []int, err error) {
	n := s.refused.Add(1)
	s.logf("outpost-local: refused a caller (pid %d, ancestry %v): %v (%d refused since start)", pid, chain, err, n)
}

func (s *Server) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	who, err := s.Check(c)
	if err != nil {
		// Tell the harness why, as an MCP client would read it, then hang up.
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32001, "message": "outpost-local refused this caller: " + err.Error()}})
		_, _ = c.Write(append(msg, '\n'))
		return
	}
	tools := s.tools(who)
	srv := tools.Server(mcptools.Device, nil)
	// The switch is checked on every call too: turning it off stops connections already open.
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" && s.Enabled != nil && !s.Enabled() {
				return nil, ErrOff
			}
			result, err := next(ctx, method, req)
			// Existing connections may list tools again after a Labs change.
			// Session.Handoff checks the switch again before any work.
			if list, ok := result.(*mcp.ListToolsResult); ok && list != nil &&
				(tools.Handoff == nil || s.Directory == nil || !s.Directory.AgentMigrationEnabled()) {
				list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return t.Name == "session_handoff" })
			}
			// The question tools are offered only while the account's Inbox is on.
			if list, ok := result.(*mcp.ListToolsResult); ok && list != nil && !s.inboxOn() {
				list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return slices.Contains(mcptools.QuestionTools, t.Name) })
			}
			// Without Session replies, session_start reads as it did before reply.
			if list, ok := result.(*mcp.ListToolsResult); ok && list != nil && !s.replyOn() {
				for i, t := range list.Tools {
					if t.Name == "session_start" {
						list.Tools[i] = withoutProperty(t, "reply")
					}
				}
			}
			return result, err
		}
	})
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := srv.Run(cctx, &mcp.IOTransport{Reader: c, Writer: nopClose{c}}); err != nil && !errors.Is(err, io.EOF) && cctx.Err() == nil {
		s.logf("outpost-local: a session for %s ended: %v", who, err)
	}
}

type nopClose struct{ io.Writer }

func (nopClose) Close() error { return nil }

// Bind the return address to the process which opened this stdio connection.
func (s *Server) tools(who string) *mcptools.Tools {
	sessionID, attributed := strings.CutPrefix(who, SessionHint)
	if !attributed {
		sessionID = ""
	}
	t := mcptools.New(backend{s: s, sessionID: sessionID}, s.WebURL, s.Version, mcptools.LocalName)
	if sessionID != "" && s.DeviceID != "" {
		if s.Handoff != nil {
			t.Handoff = func(ctx context.Context, send func(wire.Session, func() error) error) error {
				return s.Handoff(ctx, sessionID, send)
			}
		}
		t.LocalTarget = func() (string, string, bool) { return s.DeviceID, sessionID, true }
		t.Reply = &mcptools.ReplyWatch{Enabled: s.replyOn, Go: s.goWatch, Stall: s.ReplyStall, Logf: s.Logf}
	}
	if s.NotifyInbox != nil || s.NotifyOperator != nil {
		t.NotifyInbox = func(ctx context.Context, message *string, kind string, title, body *string) error {
			p := wire.HostNotifyOperatorParams{Message: message, Kind: wire.Ptr(wire.NoticeKind(kind))}
			if attributed && wire.IsOpaqueSessionID(sessionID) {
				p.SessionID = &sessionID
			} else if message != nil || title != nil || body != nil {
				return errors.New("cannot link this notification to an identified Outpost session")
			}
			if s.NotifyInbox != nil {
				return s.NotifyInbox(ctx, p, title, body)
			}
			return s.NotifyOperator(ctx, p)
		}
	}
	return t
}

func (s *Server) replyOn() bool { return s.SessionReply != nil && s.SessionReply() }

// inboxOn is the account's Inbox switch (directory.snapshot's inbox).
func (s *Server) inboxOn() bool { return s.Directory != nil && s.Directory.InboxEnabled() }

// goWatch runs a reply watch until the agent stops.
func (s *Server) goWatch(run func(ctx context.Context)) {
	ctx := context.Background()
	if p := s.life.Load(); p != nil {
		ctx = *p
	}
	go run(ctx)
}

// withoutProperty is a copy of t whose input schema lacks the named property.
func withoutProperty(t *mcp.Tool, name string) *mcp.Tool {
	raw, err := json.Marshal(t.InputSchema)
	if err != nil {
		return t
	}
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil {
		return t
	}
	if props, ok := schema["properties"].(map[string]any); ok {
		delete(props, name)
	}
	if req, ok := schema["required"].([]any); ok {
		schema["required"] = slices.DeleteFunc(req, func(v any) bool { return v == name })
	}
	cp := *t
	cp.InputSchema = schema
	return &cp
}

// backend serves the tools on this machine.
type backend struct {
	s         *Server
	sessionID string
}

// local is the one caller: a session on this machine.
type local struct{}

func (backend) Caller(*mcp.CallToolRequest) (mcptools.Caller, error) { return local{}, nil }

// Access: local traffic is always allowed, full-access sessions included, whatever the
// outside-app MCP setting says.
func (b backend) Access(context.Context, mcptools.Caller) (mcptools.Access, error) {
	return mcptools.Access{Enabled: true, Steer: true, Grok: b.s.Grok, OpenCode: b.s.Directory != nil && b.s.Directory.OpenCodeEnabled(),
		Pi: b.s.Directory != nil && b.s.Directory.PiEnabled(), Inbox: b.s.inboxOn(), MCPUsage: true}, nil
}

func (b backend) Hosts(context.Context, mcptools.Caller) ([]mcptools.Host, error) {
	h := mcptools.Host{ID: b.s.DeviceID, Name: b.s.DeviceID, Online: true}
	if b.s.Hello != nil {
		hello := b.s.Hello()
		h.OS, h.Arch, h.AgentVersion = hello.OS, hello.Arch, hello.AgentVersion
		if hello.Hostname != "" {
			h.Name = hello.Hostname
		}
	}
	hosts := []mcptools.Host{h}
	// The account's other machines, reached machine to machine at the level each gives this
	// one. Whether one is online, and whether a browser has confirmed it, shows when it is
	// dialled.
	if d := b.s.Directory; d != nil && b.s.Dialer != nil {
		if _, on := d.Switches(); on {
			for _, sib := range d.Named() {
				hosts = append(hosts, mcptools.Host{ID: sib.DeviceID, Name: sib.Name, Online: true})
			}
		}
	}
	return hosts, nil
}

func (b backend) Dial(ctx context.Context, _ mcptools.Caller, h mcptools.Host) (mcptools.Conn, string, error) {
	if h.ID == b.s.DeviceID {
		return b.s.dialFor(b.sessionID), mcptools.AccessGranted, nil
	}
	if b.s.Dialer == nil {
		return nil, mcptools.AccessError, peer.ErrSiblingOff
	}
	c, err := b.s.Dialer(ctx, h.ID, b.sessionID)
	if errors.Is(err, peer.ErrSiblingOffline) {
		return nil, mcptools.AccessOffline, err
	}
	if err != nil {
		return nil, mcptools.AccessError, err
	}
	return c, mcptools.AccessGranted, nil
}

// KeyID: other machines know this one by its device id.
func (b backend) KeyID(mcptools.Caller) (string, error) {
	return rpc.CallerLocal + ":" + b.s.DeviceID, nil
}

func (b backend) Identity(mcptools.Caller) mcptools.WhoAmI {
	return mcptools.WhoAmI{Subject: b.s.Owner}
}

func (b backend) GitHubGet(ctx context.Context, _ mcptools.Caller, path string, out any) error {
	if b.s.GitHub == nil {
		return errors.New("GitHub is not reachable from this machine")
	}
	u, err := url.Parse(path)
	if err != nil {
		return err
	}
	var p wire.GithubListParams
	switch u.Path {
	case "/api/v1/github/repos":
		p = wire.GithubListParams{Kind: wire.KindRepos, Query: wire.Ptr(u.Query().Get("q"))}
	case "/api/v1/github/branches":
		p = wire.GithubListParams{Kind: wire.KindBranches, Repo: wire.Ptr(u.Query().Get("repo"))}
	default:
		return fmt.Errorf("no GitHub listing at %s", u.Path)
	}
	raw, err := b.s.GitHub(ctx, p)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (b backend) GroupsList(ctx context.Context, _ mcptools.Caller) (wire.GroupsListResult, error) {
	var out wire.GroupsListResult
	err := b.groups(ctx, wire.MethodGroupsList, wire.GroupsListParams{}, &out)
	return out, err
}

func (b backend) GroupCreate(ctx context.Context, _ mcptools.Caller, requestKey, name string) (wire.ActivityGroup, error) {
	var out wire.ActivityGroup
	err := b.groups(ctx, wire.MethodGroupsCreate, wire.GroupsCreateParams{RequestKey: requestKey, Name: name}, &out)
	return out, err
}

func (b backend) GroupRename(ctx context.Context, _ mcptools.Caller, id, name, revision string) (wire.ActivityGroup, error) {
	var out wire.ActivityGroup
	err := b.groups(ctx, wire.MethodGroupsRename, wire.GroupsRenameParams{ID: id, Name: name, Revision: revision}, &out)
	return out, err
}

func (b backend) GroupMember(ctx context.Context, _ mcptools.Caller, hostID, sessionID, groupID string) error {
	return b.groups(ctx, wire.MethodGroupsMember, wire.GroupsMemberParams{HostID: hostID, SessionID: sessionID, GroupID: wire.Opt(groupID)}, nil)
}

// groups makes one groups call over this machine's connection to the control plane, which
// answers for the account the machine is enrolled to.
func (b backend) groups(ctx context.Context, method string, params, out any) error {
	if b.s.Groups == nil {
		return errors.New("groups are not reachable from this machine")
	}
	raw, err := b.s.Groups(ctx, method, params)
	var rpcErr *wire.Error
	switch {
	case errors.As(err, &rpcErr) && rpcErr.Code == wire.CodeMethodNotFound:
		return errors.New("this Outpost server does not keep groups yet")
	case errors.As(err, &rpcErr) && rpcErr.Code > 0:
		ge := &mcptools.GroupError{Status: rpcErr.Code, Message: rpcErr.Message}
		if rpcErr.Code == 409 && rpcErr.Data != nil {
			var current wire.ActivityGroup
			if data, merr := json.Marshal(rpcErr.Data); merr == nil && json.Unmarshal(data, &current) == nil {
				ge.Current = &current
			}
		}
		return ge
	}
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Dial opens a line to this machine's own methods as the local caller: a pair of endpoints
// joined in memory, as a browser's channel would join them over the relay.
func (s *Server) Dial() mcptools.Conn { return s.dialFor("") }

func (s *Server) dialFor(sessionID string) mcptools.Conn {
	ctx, cancel := context.WithCancel(context.Background())
	caller := rpc.LocalSessionCaller(s.DeviceID, sessionID, Scopes)
	// host.info is the channel's own answer, not a routed method: answer it here as a
	// browser's channel would.
	info := wire.HostInfoResult{HostID: s.DeviceID, ClientID: caller.ClientID, Scopes: caller.Scopes}
	if s.Hello != nil {
		info.Host = wire.Ptr(s.Hello())
	}
	lc := &localConn{cancel: cancel, info: info}
	lc.srv = rpc.NewEndpoint(ctx, s.Router, func(m *wire.Message) error {
		lc.cli.Dispatch(m)
		return nil
	})
	lc.cli = rpc.NewEndpoint(ctx, nil, func(m *wire.Message) error {
		lc.srv.Dispatch(m)
		return nil
	})
	lc.srv.Who = func() rpc.Caller { return caller }
	lc.srv.Allow = func(method string) error {
		if scope := peer.ScopeFor(method); !caller.Has(scope) {
			return wire.Errorf(peer.CodeForbidden, "outpost-local may not use %s (it needs the %q scope)", method, scope)
		}
		return nil
	}
	lc.srv.Logf = s.Logf
	go lc.srv.Run()
	go lc.cli.Run()
	return lc
}

type localConn struct {
	srv, cli *rpc.Endpoint
	cancel   context.CancelFunc
	once     sync.Once
	info     wire.HostInfoResult
}

func (c *localConn) Call(ctx context.Context, method string, params, out any) error {
	if method == wire.MethodHostInfo {
		if out == nil {
			return nil
		}
		raw, err := json.Marshal(c.info)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	resp, err := c.cli.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if out != nil && resp != nil {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

func (c *localConn) Close() {
	c.once.Do(func() {
		c.cancel()
		c.srv.Mux.Close()
		c.cli.Mux.Close()
	})
}

// Bridge is `outpost-host mcp`: it joins stdio to the socket at path until either side ends.
func Bridge(path string, stdin io.Reader, stdout io.Writer) error {
	c, err := net.Dial("unix", path)
	if err != nil {
		return fmt.Errorf("outpost-local is not running here (%s): %w", path, err)
	}
	defer c.Close()
	go func() {
		_, _ = io.Copy(c, stdin)
		// No more requests: the server answers what is in flight, then hangs up.
		if uc, ok := c.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
	}()
	// The bridge ends when the server hangs up.
	_, err = io.Copy(stdout, c)
	return err
}
