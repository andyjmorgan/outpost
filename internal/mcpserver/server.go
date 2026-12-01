// Package mcpserver is Outpost's MCP service. It reaches machines the way a browser does,
// through the relay and a Noise channel, with a key a trusted browser granted it for a while.
// The service is the one place that sees plaintext for these calls; the relay still does not.
package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flynn/noise"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Config is the service's settings.
type Config struct {
	// Issuer is the OpenID Connect issuer claude.ai signs in with; Audience is what tokens must
	// carry (the server's own audience, since the token is forwarded to it).
	Issuer   string
	Audience string
	Scopes   []string
	// RequiredScope must be in every token, and is what an unauthenticated caller is told to ask
	// for. mcp:outpost in the lab: its mappers put this service's URL and the server's audience in
	// the token.
	RequiredScope string
	// PublicURL is this service's external origin; the protected resource is PublicURL + /mcp.
	PublicURL string
	// Outpost is the server's base URL for the API and the relay; WebURL is where a person
	// opens the approval page.
	Outpost string
	WebURL  string
	Keys    *Keys
	Version string
	// GrantName is what machines list the key as.
	GrantName string
	// Verify replaces token verification, for tests; Issuer is then not contacted.
	Verify func(ctx context.Context, token string) (Identity, error)
}

// Identity is what a verified token says about the caller.
type Identity struct {
	Subject  string
	Client   string // azp
	Session  string // sid
	Name     string
	Email    string
	Username string
	Scopes   []string
	Expiry   time.Time
}

// Server is the MCP service.
type Server struct {
	cfg      Config
	verifier *oidc.IDTokenVerifier
	http     *http.Client

	// Which connections said, when they opened, that they can send the user to a link
	// themselves. The service holds no session, so this is remembered here; lost on a restart,
	// after which a connection gets the link in the tool's answer until it opens again.
	mu      sync.Mutex
	elicits map[string]bool

	// extend adds tools to each server built, for tests.
	extend func(*mcp.Server)
}

// maxElicits bounds what is remembered; past it the memory starts over.
const maxElicits = 10000

func (u user) connection() string { return u.Subject + "\x00" + u.Client + "\x00" + u.grantID() }

// remember records, from a connection's opening message, whether it takes links itself.
func (s *Server) remember(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if p, ok := req.GetParams().(*mcp.InitializeParams); ok && method == "initialize" && p != nil {
			if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
				if u, ok := extra.TokenInfo.Extra["user"].(user); ok {
					takes := p.Capabilities != nil && p.Capabilities.Elicitation != nil && p.Capabilities.Elicitation.URL != nil
					name := ""
					if p.ClientInfo != nil {
						name = p.ClientInfo.Name + " " + p.ClientInfo.Version
					}
					log.Printf("mcp: %q opened (protocol %s, takes approval links itself: %t)", name, p.ProtocolVersion, takes)
					s.mu.Lock()
					if s.elicits == nil || len(s.elicits) >= maxElicits {
						s.elicits = map[string]bool{}
					}
					s.elicits[u.connection()] = takes
					s.mu.Unlock()
				}
			}
		}
		return next(ctx, method, req)
	}
}

// approvalKey names the question in a call that is asked again with its answer.
const approvalKey = "approve"

// currentProtocol is the first protocol version on which a server asks by answering with the
// question (input_required), and the client asks the call again with the answer.
const currentProtocol = "2026-07-28"

// approval is what a tool does when no machine it asked has approved this connection. A client
// that can send the person to a link itself is told to (URL-mode elicitation: the link goes to
// the person, not through the model). On the current protocol that is a question in the answer,
// and the client calls again once the person is back; on an older one it is the error made for
// it. For any other client both are nil, and the tool puts the link in its answer. The same
// when the call is already the one asked again: a person who came back without approving is
// not sent round a second time.
func (s *Server) approval(u user, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	key, err := s.key(u)
	if err != nil {
		return nil, err
	}
	return s.elicitApproval(u, req, s.approveURL(u, key), ClientID(key))
}

func (s *Server) elicitApproval(u user, req *mcp.CallToolRequest, link, keyID string) (*mcp.CallToolResult, error) {
	// A newer client states what it can do with each request; an older one said so once, when
	// it opened.
	takes, current := false, false
	if req != nil {
		if caps := req.ClientCapabilities(); caps != nil && caps.Elicitation != nil && caps.Elicitation.URL != nil {
			takes = true
		}
		current = req.ProtocolVersion() >= currentProtocol
		if req.Params != nil {
			if _, again := req.Params.InputResponses[approvalKey]; again {
				return nil, nil
			}
		}
	}
	if !takes {
		s.mu.Lock()
		takes = s.elicits[u.connection()]
		s.mu.Unlock()
	}
	if !takes {
		return nil, nil
	}
	ask := &mcp.ElicitParams{
		Mode:          "url",
		Message:       "Choose which of your machines " + s.cfg.GrantName + " may reach, and for how long.",
		URL:           link,
		ElicitationID: "outpost-grant-" + keyID,
	}
	if current {
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{approvalKey: ask}}, nil
	}
	return nil, mcp.URLElicitationRequiredError([]*mcp.ElicitParams{ask})
}

// New discovers the issuer's keys.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.GrantName == "" {
		cfg.GrantName = "Claude (MCP)"
	}
	if cfg.Verify != nil {
		return &Server{cfg: cfg, http: &http.Client{Timeout: 15 * time.Second}}, nil
	}
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering %s: %w", cfg.Issuer, err)
	}
	return &Server{cfg: cfg, verifier: provider.Verifier(&oidc.Config{SkipClientIDCheck: true}),
		http: &http.Client{Timeout: 15 * time.Second}}, nil
}

// user is who a request is from, taken from the verified token.
type user struct {
	Token    string
	Subject  string
	Client   string // the OAuth client the token was issued to (azp)
	Session  string // the sign-in session (sid), or "" when the token has none
	Name     string
	Email    string
	Username string
}

func (u user) grantID() string {
	if u.Session != "" {
		return u.Session
	}
	return "account"
}

func (s *Server) verify(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	if s.cfg.Verify != nil {
		id, err := s.cfg.Verify(ctx, token)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
		}
		u := user{Token: token, Subject: id.Subject, Client: id.Client, Session: id.Session, Name: id.Name, Email: id.Email, Username: id.Username}
		return &auth.TokenInfo{UserID: id.Subject, Scopes: id.Scopes, Expiration: id.Expiry, Extra: map[string]any{"user": u}}, nil
	}
	t, err := s.verifier.Verify(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
	}
	var c struct {
		Azp      string `json:"azp"`
		Scope    string `json:"scope"`
		Sid      string `json:"sid"`
		Name     string `json:"name"`
		Email    string `json:"email"`
		Username string `json:"preferred_username"`
	}
	if err := t.Claims(&c); err != nil {
		return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
	}
	if !slices.Contains(t.Audience, s.cfg.Audience) {
		return nil, fmt.Errorf("%w: token audience %v does not include %q", auth.ErrInvalidToken, t.Audience, s.cfg.Audience)
	}
	if t.Subject == "" || c.Azp == "" {
		return nil, fmt.Errorf("%w: token has no subject or client", auth.ErrInvalidToken)
	}
	u := user{Token: token, Subject: t.Subject, Client: c.Azp, Session: c.Sid, Name: c.Name, Email: c.Email, Username: c.Username}
	return &auth.TokenInfo{UserID: t.Subject, Scopes: strings.Fields(c.Scope), Expiration: t.Expiry, Extra: map[string]any{"user": u}}, nil
}

func (s *Server) key(u user) (noise.DHKey, error) {
	return s.cfg.Keys.For(u.Subject, u.Client, u.grantID())
}

func userOf(req *mcp.CallToolRequest) (user, error) {
	if req.Extra == nil || req.Extra.TokenInfo == nil {
		return user{}, errors.New("not signed in")
	}
	u, ok := req.Extra.TokenInfo.Extra["user"].(user)
	if !ok {
		return user{}, errors.New("not signed in")
	}
	return u, nil
}

// approveURL is the page where a trusted browser grants this sign-in's key. It is a fragment,
// so the key and session id never reach a server log.
func (s *Server) approveURL(u user, key noise.DHKey) string {
	q := url.Values{"key": {hex.EncodeToString(key.Public)}, "id": {u.grantID()}, "name": {s.cfg.GrantName}}
	return strings.TrimSuffix(s.cfg.WebURL, "/") + "/grant#" + q.Encode()
}

// Path is where MCP is served, as Bifrost does.
const Path = "/mcp"

// Handler serves MCP at /mcp, its RFC 9728 metadata (at the root and the path-suffixed
// well-known), and health.
func (s *Server) Handler() http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp() }, &mcp.StreamableHTTPOptions{Stateless: true})
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Path+"/grant-identity", s.grantIdentity)
	ok := func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") }
	mux.HandleFunc("GET /livez", ok)
	mux.HandleFunc("GET /readyz", ok)
	mux.HandleFunc("GET /healthz", ok)
	const metadata = "/.well-known/oauth-protected-resource"
	prm := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource: s.cfg.PublicURL + Path, ResourceName: "Outpost", AuthorizationServers: []string{s.cfg.Issuer},
		ScopesSupported: s.cfg.Scopes, BearerMethodsSupported: []string{"header"}})
	mux.Handle(metadata, prm)
	mux.Handle(metadata+Path, prm)
	// The one scope a token must carry is also what the challenge asks for (Bifrost's mcp:gateway).
	var required []string
	if s.cfg.RequiredScope != "" {
		required = []string{s.cfg.RequiredScope}
	}
	mux.Handle(Path, auth.RequireBearerToken(s.verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: s.cfg.PublicURL + metadata + Path, Scopes: required, ClockSkew: 30 * time.Second})(h))
	return logged(mux)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logged writes one line per request, health checks aside: what was asked, by what, and how it
// went. Never the token or a body.
func logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "z") {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(sw, r)
		log.Printf("http: %s %s %d in %s (%s, signed in: %t, protocol %q)", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond),
			r.UserAgent(), r.Header.Get("Authorization") != "", r.Header.Get("Mcp-Protocol-Version"))
	})
}

// withIcons gives a tool its picture.
func withIcons(t *mcp.Tool) *mcp.Tool {
	t.Icons = toolIcons(t.Name)
	return t
}

func readOnly() *mcp.ToolAnnotations {
	f := false
	return &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &f, OpenWorldHint: &f}
}

// acts marks a tool that changes something on the user's machines. destructive is for one whose
// effect may not be undone: an approval lets the agent do whatever it asked to.
func acts(destructive bool) *mcp.ToolAnnotations {
	t := true
	return &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &t}
}

func (s *Server) mcp() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "outpost", Title: "Outpost", Version: s.cfg.Version, WebsiteURL: s.cfg.WebURL, Icons: serverIcons()}, &mcp.ServerOptions{
		Instructions: "Outpost reaches coding sessions on the user's own machines. A machine answers only once the user " +
			"approves this connection in the Outpost web app. The user is normally sent there directly; when a tool's answer " +
			"carries needs_approval and an approveUrl instead, give the user that link. " +
			"Reading is free. Answering a session's request, sending it a message or stopping it acts on the user's machine: do those as the user asks, not on your own judgement.",
	})
	srv.AddReceivingMiddleware(s.remember)
	if s.extend != nil {
		s.extend(srv)
	}
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "whoami", Title: "Who am I", Annotations: readOnly(),
		Description: "The signed-in Outpost account, this connection's key, and the link that approves it on machines."}), s.whoami)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "machines_list", Title: "List machines", Annotations: readOnly(),
		Description: "The user's machines: whether each is online, and whether it has approved this connection."}), s.machinesList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "sessions_list", Title: "List sessions", Annotations: readOnly(),
		Description: "Coding sessions (Claude Code, Codex) on the user's machines: title, folder, status, and whether one is waiting on the user. " +
			"Pass machine to ask one machine; otherwise every online machine that approved this connection is asked."}), s.sessionsList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_read", Title: "Read a session", Annotations: readOnly(),
		Description: "The newest end of one coding session, to tell how it is getting on: its status, what it is waiting on the user for, " +
			"and the last few things said, each followed by one line per step the agent has taken since, including what it asked the user and how that was answered. " +
			"When waitingOn is set the session does nothing until that is answered: session_answer answers it. " +
			"Take machineId and id from sessions_list. With steer access each step also carries what came of it (what a command printed, " +
			"what a tool answered) and the agent's thinking is included; with view access only, it is the messages and one line per step."}), s.sessionRead)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "folders_list", Title: "List folders", Annotations: readOnly(),
		Description: "The folders the user's sessions have worked in on each machine, most recent first: where a new session is most likely wanted. " +
			"A folder not listed can still be used with session_start by its full path."}), s.foldersList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_wake", Title: "Schedule a named agent wake", Annotations: acts(false),
		Description: "Register or cancel the next wake for a named agent on an approved machine, then end the current turn. Outpost resumes its permanent conversation when due, including after downtime. The latest registration replaces the previous one. Needs steer access."}), s.agentWake)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_create", Title: "Create a named agent", Annotations: acts(false),
		Description: "Create a named agent on an approved home machine with a permanent chat and standing instructions. Needs steer access. The chat starts idle in Ask mode. Use the returned chat URL to open it, or use session_send with its machine and session IDs to assign work."}), s.agentCreate)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_start", Title: "Start a session", Annotations: acts(false),
		Description: "Start a new coding session on one of the user's machines: an agent (Claude Code or Codex) in a folder, with a first prompt. Needs steer access. " +
			"The agent then works on the user's machine with the permissions given, so start what the user asked for, where they asked. " +
			"permissions decides how much it may do unasked: ask (asks before commands and edits; the default here), accept-edits, auto, or full-access (never asks). " +
			"Pass branch to give the session a git worktree of its own on a new branch, leaving the folder's checkout untouched. " +
			"Answers with the new session; follow it with session_read."}), s.sessionStart)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_answer", Title: "Answer a session", Annotations: acts(true),
		Description: "Answer what a session is waiting on the user for: a request for permission, a question, or a plan to approve. Needs steer access. " +
			"This decides for the user, on their machine: accepting lets the coding agent run the command, change the files or use the tool it asked about, " +
			"and accept_session lets it do the like for the rest of the session without asking. So answer only as the user has told you to, for this request; " +
			"show them what is asked (session_read's waitingOn) and ask when they have not said. Declining is always safe. " +
			"The answer is recorded as given through this connection, not by the user directly. The first answer wins: if someone answered already, you are told what was decided."}), s.sessionAnswer)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_send", Title: "Send a session a message", Annotations: acts(false),
		Description: "Send a coding session a message, as the user would type it: the next instruction, or a correction while it works. Needs steer access. " +
			"The agent acts on it on the user's machine with whatever permissions the session has, so send what the user asked you to say. " +
			"While the session is working the message is queued, or steers the turn under way where the agent supports that."}), s.sessionSend)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_stop", Title: "Stop a session's turn", Annotations: acts(false),
		Description: "Stop what a session is doing now, as the Stop button does. Needs steer access. The session stays, with everything done so far; nothing is undone."}), s.sessionStop)
	return srv
}

// WhoAmI is whoami's answer.
type WhoAmI struct {
	Subject    string `json:"subject"`
	Name       string `json:"name,omitempty"`
	Email      string `json:"email,omitempty"`
	Username   string `json:"username,omitempty"`
	GrantID    string `json:"grantId" jsonschema:"the sign-in session this connection's key belongs to"`
	KeyID      string `json:"keyId" jsonschema:"the id machines list this connection's key under"`
	ApproveURL string `json:"approveUrl" jsonschema:"open in the Outpost web app to let machines answer this connection"`
}

func (s *Server) whoami(_ context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, WhoAmI, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	key, err := s.key(u)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	return nil, WhoAmI{Subject: u.Subject, Name: u.Name, Email: u.Email, Username: u.Username, GrantID: u.grantID(),
		KeyID: ClientID(key), ApproveURL: s.approveURL(u, key)}, nil
}

// relayHost is a row of the server's GET /api/v1/hosts.
type relayHost struct {
	ID           string `json:"hostId"`
	Name         string `json:"name"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agentVersion"`
	Online       bool   `json:"online"`
	HostKey      string `json:"hostKey"`
}

func (s *Server) hosts(ctx context.Context, u user) ([]relayHost, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Outpost+"/api/v1/hosts", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+u.Token)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("outpost answered %d listing machines", resp.StatusCode)
	}
	var out struct {
		Hosts []relayHost `json:"hosts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	for i := range out.Hosts {
		if out.Hosts[i].Name == "" {
			out.Hosts[i].Name = out.Hosts[i].ID
		}
	}
	return out.Hosts, nil
}

// Access is what a machine says about this connection.
const (
	AccessGranted       = "granted"
	AccessNeedsApproval = "needs_approval"
	AccessOffline       = "offline"
	AccessError         = "error"
)

// dial opens a channel to one machine with this sign-in's key.
func (s *Server) dial(ctx context.Context, u user, h relayHost, scope string) (*client.Conn, string, error) {
	if !h.Online {
		return nil, AccessOffline, nil
	}
	hostKey, err := hex.DecodeString(h.HostKey)
	if err != nil || len(hostKey) != 32 {
		return nil, AccessError, errors.New("the machine has not announced its key")
	}
	key, err := s.key(u)
	if err != nil {
		return nil, AccessError, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	opts := client.Options{Server: s.cfg.Outpost, Token: u.Token, HostID: h.ID, HostKey: hostKey, Static: key, Pattern: "KK"}
	c, err := client.Dial(ctx, opts)
	var ce *client.CloseError
	if errors.As(err, &ce) && (ce.Reason == sc.ReasonUnknownClient || ce.Reason == sc.ReasonGrantExpired || ce.Reason == sc.ReasonRevoked) {
		opts.Pattern = "IK"
		if pending, err := client.Dial(ctx, opts); err == nil {
			recordGrantRequest(ctx, pending, u, scope)
			pending.Close()
		}
		return nil, AccessNeedsApproval, nil
	}
	if err != nil {
		return nil, AccessError, err
	}
	return c, AccessGranted, nil
}

// Machine is one row of machines_list.
type Machine struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	OS           string   `json:"os,omitempty"`
	AgentVersion string   `json:"agentVersion,omitempty"`
	Online       bool     `json:"online"`
	Access       string   `json:"access" jsonschema:"granted, needs_approval, offline or error"`
	Scopes       []string `json:"scopes,omitempty" jsonschema:"what this connection may do on the machine"`
	Error        string   `json:"error,omitempty"`
}

// Machines is machines_list's answer.
type Machines struct {
	Machines   []Machine `json:"machines"`
	ApproveURL string    `json:"approveUrl,omitempty" jsonschema:"set when a machine has not approved this connection"`
}

// perHost bounds everything done with one machine in a tool call, so a machine that stalls after
// its handshake cannot hold back the others' answers.
const perHost = 15 * time.Second

// each runs fn on every host concurrently, in order of the hosts.
func each[T any](hosts []relayHost, fn func(relayHost) T) []T {
	out := make([]T, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Go(func() { out[i] = fn(h) })
	}
	wg.Wait()
	return out
}

func (s *Server) machinesList(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, Machines, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, Machines{}, err
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, Machines{}, err
	}
	out := Machines{Machines: each(hosts, func(h relayHost) Machine {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		m := Machine{ID: h.ID, Name: h.Name, OS: h.OS, AgentVersion: h.AgentVersion, Online: h.Online}
		c, access, err := s.dial(ctx, u, h, peer.ScopeView)
		m.Access = access
		if err != nil {
			m.Error = err.Error()
		}
		if c != nil {
			defer c.Close()
			var info struct {
				Scopes []string `json:"scopes"`
			}
			if err := c.Call(ctx, peer.MethodHostInfo, nil, &info); err != nil {
				m.Access, m.Error = AccessError, err.Error()
			}
			m.Scopes = info.Scopes
		}
		return m
	})}
	if slices.ContainsFunc(out.Machines, func(m Machine) bool { return m.Access == AccessNeedsApproval }) {
		// Nothing has approved it yet: ask, rather than list machines that will not answer.
		if !slices.ContainsFunc(out.Machines, func(m Machine) bool { return m.Access == AccessGranted }) {
			if ask, err := s.approval(u, req); ask != nil || err != nil {
				return ask, Machines{}, err
			}
		}
		key, _ := s.key(u)
		out.ApproveURL = s.approveURL(u, key)
	}
	return nil, out, nil
}

// pick finds one machine: by exact id first, then by a name that only one machine has.
func pick(hosts []relayHost, want string) (relayHost, error) {
	for _, h := range hosts {
		if h.ID == want {
			return h, nil
		}
	}
	var named []relayHost
	for _, h := range hosts {
		if strings.EqualFold(h.Name, want) {
			named = append(named, h)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return relayHost{}, fmt.Errorf("no machine %q; machines_list shows them", want)
	}
	return relayHost{}, fmt.Errorf("%d machines are called %q; pass one's id from machines_list", len(named), want)
}

// SessionsInput is sessions_list's request.
type SessionsInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"a machine id or name from machines_list; empty for every machine"`
	// Archived includes archived sessions.
	Archived bool `json:"archived,omitempty" jsonschema:"include archived sessions"`
}

// Session is one row of sessions_list.
type Session struct {
	SetupPhase  string     `json:"setupPhase,omitempty" jsonschema:"worktree preparation stage while a setup or draft exists"`
	Machine     string     `json:"machine"`
	MachineID   string     `json:"machineId"`
	ID          string     `json:"id"`
	Harness     string     `json:"harness"`
	Title       string     `json:"title,omitempty"`
	Cwd         string     `json:"cwd"`
	Branch      string     `json:"branch,omitempty"`
	Model       string     `json:"model,omitempty"`
	Status      string     `json:"status" jsonschema:"idle, starting, running, waiting or failed"`
	NeedsYou    string     `json:"needsYou,omitempty" jsonschema:"the kind of request waiting on the user, if any"`
	LastError   string     `json:"lastError,omitempty"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	ArchivedAt  *time.Time `json:"archivedAt,omitempty"`
	BackgroundN int        `json:"backgroundTasks,omitempty"`
}

// Sessions is sessions_list's answer.
type Sessions struct {
	Sessions []Session `json:"sessions"`
	// Skipped lists machines that were not asked, and why.
	Skipped    []Machine `json:"skipped,omitempty"`
	ApproveURL string    `json:"approveUrl,omitempty"`
}

// hostSession is the part of the host's session row this tool reads (docs/contract.md, section 3).
type hostSession struct {
	Preparation *struct {
		Phase  string
		Branch string
		Error  string
	} `json:"preparation"`
	ID      string  `json:"id"`
	Harness string  `json:"harness"`
	Title   *string `json:"title"`
	Cwd     string  `json:"cwd"`
	Git     *struct {
		Repo   string  `json:"repo"`
		Branch *string `json:"branch"`
	} `json:"git"`
	Model          *string `json:"model"`
	Status         string  `json:"status"`
	PendingRequest *struct {
		Kind string `json:"kind"`
	} `json:"pendingRequest"`
	BackgroundTasks []json.RawMessage `json:"backgroundTasks"`
	LastError       *struct {
		Message string `json:"message"`
	} `json:"lastError"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	ArchivedAt *time.Time `json:"archivedAt"`
}

func (s *Server) sessionsList(ctx context.Context, req *mcp.CallToolRequest, in SessionsInput) (*mcp.CallToolResult, Sessions, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, Sessions{}, err
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, Sessions{}, err
	}
	if in.Machine != "" {
		h, err := pick(hosts, in.Machine)
		if err != nil {
			return nil, Sessions{}, err
		}
		hosts = []relayHost{h}
	}
	type result struct {
		sessions []Session
		skipped  *Machine
	}
	results := each(hosts, func(h relayHost) result {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, access, err := s.dial(ctx, u, h, peer.ScopeView)
		if c == nil {
			m := &Machine{ID: h.ID, Name: h.Name, Online: h.Online, Access: access}
			if err != nil {
				m.Error = err.Error()
			}
			return result{skipped: m}
		}
		defer c.Close()
		var res struct {
			Sub      string        `json:"sub"`
			Sessions []hostSession `json:"sessions"`
		}
		if err := c.Call(ctx, "sessions.watch", nil, &res); err != nil {
			return result{skipped: &Machine{ID: h.ID, Name: h.Name, Online: true, Access: AccessError, Error: err.Error()}}
		}
		_ = c.Call(ctx, "subscription.cancel", map[string]string{"sub": res.Sub}, nil)
		var out []Session
		for _, hs := range res.Sessions {
			if hs.ArchivedAt != nil && !in.Archived {
				continue
			}
			row := sessionRow(h, hs)
			out = append(out, row)
		}
		return result{sessions: out}
	})
	out := Sessions{Sessions: []Session{}}
	// Every machine asked is waiting on approval, or none answered and one is: ask for it.
	answered := slices.ContainsFunc(results, func(r result) bool { return r.skipped == nil })
	if !answered && slices.ContainsFunc(results, func(r result) bool { return r.skipped != nil && r.skipped.Access == AccessNeedsApproval }) {
		if ask, err := s.approval(u, req); ask != nil || err != nil {
			return ask, Sessions{}, err
		}
	}
	for _, r := range results {
		out.Sessions = append(out.Sessions, r.sessions...)
		if r.skipped != nil {
			out.Skipped = append(out.Skipped, *r.skipped)
			if r.skipped.Access == AccessNeedsApproval && out.ApproveURL == "" {
				key, _ := s.key(u)
				out.ApproveURL = s.approveURL(u, key)
			}
		}
	}
	slices.SortFunc(out.Sessions, func(a, b Session) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return nil, out, nil
}

// SessionReadInput is session_read's request.
type SessionReadInput struct {
	Machine  string `json:"machine" jsonschema:"the machine id (or name) the session is on, from sessions_list"`
	Session  string `json:"session" jsonschema:"the session id from sessions_list"`
	Messages int    `json:"messages,omitempty" jsonschema:"how many of the last messages to read; 10 when left out, 50 at most"`
}

// SessionEntry is one thing said or done in a session.
type SessionEntry struct {
	Kind    string    `json:"kind" jsonschema:"user, assistant, step, request (something the agent asked the user, and how it was answered), notice, or thought (the agent's thinking, with steer access)"`
	At      time.Time `json:"at"`
	Text    string    `json:"text"`
	Status  string    `json:"status,omitempty" jsonschema:"for a step: running, completed, failed, interrupted or declined; for a request: pending, resolved, expired or cancelled"`
	Detail  string    `json:"detail,omitempty" jsonschema:"with steer access, what came of a step: what a command printed, what a tool was given and answered, a change as a diff"`
	Clipped bool      `json:"clipped,omitempty" jsonschema:"the middle of a long text was left out"`
}

// SessionWaiting is what a session needs from the user before it goes on.
type SessionWaiting struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind" jsonschema:"command, file_change, tool, question, elicitation or plan"`
	Title     string            `json:"title"`
	Tool      string            `json:"tool,omitempty" jsonschema:"the tool the agent wants to use"`
	Command   string            `json:"command,omitempty"`
	Paths     []string          `json:"paths,omitempty"`
	Plan      string            `json:"plan,omitempty" jsonschema:"the plan to approve, for a request of kind plan"`
	Detail    string            `json:"detail,omitempty" jsonschema:"with steer access, the whole of what is asked about"`
	AnswerBy  string            `json:"answerBy,omitempty" jsonschema:"live: the agent is waiting for a decision; message: it can only be answered by sending the session a message; none: it cannot be answered"`
	Options   []json.RawMessage `json:"options,omitempty"`
	Questions []json.RawMessage `json:"questions,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
}

// SessionRead is session_read's answer.
type SessionRead struct {
	Session   Session         `json:"session"`
	WaitingOn *SessionWaiting `json:"waitingOn,omitempty"`
	Entries   []SessionEntry  `json:"entries" jsonschema:"oldest first"`
	HasMore   bool            `json:"hasMore" jsonschema:"the session goes back further than entries"`
	Detail    string          `json:"detailLevel,omitempty" jsonschema:"full with steer access, summary with view access only"`
	// Access and ApproveURL are set instead of the rest when the machine did not answer.
	Access     string `json:"access,omitempty"`
	ApproveURL string `json:"approveUrl,omitempty"`
	Error      string `json:"error,omitempty"`
}

func sessionRow(h relayHost, hs hostSession) Session {
	row := Session{Machine: h.Name, MachineID: h.ID, ID: hs.ID, Harness: hs.Harness, Cwd: hs.Cwd, Status: hs.Status, UpdatedAt: hs.UpdatedAt,
		ArchivedAt: hs.ArchivedAt, BackgroundN: len(hs.BackgroundTasks)}
	if hs.Title != nil {
		row.Title = *hs.Title
	}
	if hs.Git != nil && hs.Git.Branch != nil {
		row.Branch = *hs.Git.Branch
	}
	if hs.Preparation != nil {
		row.SetupPhase, row.Branch, row.LastError = hs.Preparation.Phase, hs.Preparation.Branch, hs.Preparation.Error
	}
	if hs.Model != nil {
		row.Model = *hs.Model
	}
	if hs.PendingRequest != nil {
		row.NeedsYou = hs.PendingRequest.Kind
	}
	if hs.LastError != nil {
		row.LastError = hs.LastError.Message
	}
	return row
}

// reach opens a channel to the machine a session is on. When the machine does not answer, the
// channel is nil and what to tell the client comes back instead: a question that sends the
// person to approve, or an answer saying why.
func (s *Server) reach(ctx context.Context, req *mcp.CallToolRequest, u user, machine, scope string) (*client.Conn, relayHost, *mcp.CallToolResult, *SessionRead, error) {
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, relayHost{}, nil, nil, err
	}
	h, err := pick(hosts, machine)
	if err != nil {
		return nil, relayHost{}, nil, nil, err
	}
	c, access, err := s.dial(ctx, u, h, scope)
	if c != nil {
		return c, h, nil, nil, nil
	}
	out := &SessionRead{Entries: []SessionEntry{}, Access: access}
	if access == AccessNeedsApproval {
		ask, result, err := s.machineApproval(u, req, h, scope)
		return nil, h, ask, &result, err
	} else if err != nil {
		out.Error = err.Error()
	}
	return nil, h, nil, out, nil
}

// read asks the machine for the newest end of a session. A key that may steer reads in full.
// One that may only look, or an agent from before the full read, is refused that and gets the
// summary.
func (s *Server) read(ctx context.Context, c *client.Conn, h relayHost, session string, messages int) (SessionRead, error) {
	var res struct {
		Session   hostSession     `json:"session"`
		WaitingOn *SessionWaiting `json:"waitingOn"`
		Entries   []SessionEntry  `json:"entries"`
		HasMore   bool            `json:"hasMore"`
	}
	args := map[string]any{"sessionId": session, "limit": messages}
	level := "full"
	err := c.Call(ctx, "session.read", args, &res)
	if err != nil && (strings.Contains(err.Error(), "scope") || strings.Contains(err.Error(), "session.read")) {
		level = "summary"
		err = c.Call(ctx, "session.recent", args, &res)
	}
	if err != nil {
		// An agent from before either call refuses it by name, as one a grant may not make.
		if strings.Contains(err.Error(), "session.recent") || strings.Contains(strings.ToLower(err.Error()), "method not found") {
			return SessionRead{}, fmt.Errorf("the Outpost agent on %s is too old to read a session this way; update it", h.Name)
		}
		return SessionRead{}, err
	}
	if res.Entries == nil {
		res.Entries = []SessionEntry{}
	}
	return SessionRead{Session: sessionRow(h, res.Session), WaitingOn: res.WaitingOn, Entries: res.Entries, HasMore: res.HasMore, Detail: level}, nil
}

func (s *Server) sessionRead(ctx context.Context, req *mcp.CallToolRequest, in SessionReadInput) (*mcp.CallToolResult, SessionRead, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if in.Machine == "" || in.Session == "" {
		return nil, SessionRead{}, errors.New("pass the machine and the session id, both from sessions_list")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, h, ask, early, err := s.reach(ctx, req, u, in.Machine, peer.ScopeView)
	if c == nil {
		if early == nil {
			early = &SessionRead{}
		}
		return ask, *early, err
	}
	defer c.Close()
	out, err := s.read(ctx, c, h, in.Session, in.Messages)
	return nil, out, err
}

// ---- steering: what a grant with steer may do to a session ----

// steer sends one command to a session and answers with the session as it then stands, so the
// client sees what its command did without asking again.
func (s *Server) steer(ctx context.Context, req *mcp.CallToolRequest, machine, session, op string, args map[string]any) (*mcp.CallToolResult, SessionRead, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if machine == "" || session == "" {
		return nil, SessionRead{}, errors.New("pass the machine and the session id, both from sessions_list")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	c, h, ask, early, err := s.reach(ctx, req, u, machine, peer.ScopeSteer)
	if c == nil {
		if early == nil {
			early = &SessionRead{}
		}
		return ask, *early, err
	}
	defer c.Close()
	cmd := map[string]any{"id": "mcp-" + hex.EncodeToString(randomBytes(12)), "sessionId": session, "op": op, "args": args}
	if err := c.Call(ctx, "command", cmd, nil); err != nil {
		if needsSteer(err) {
			recordGrantRequest(ctx, c, u, peer.ScopeSteer)
			return s.machineApproval(u, req, h, peer.ScopeSteer)
		}
		return nil, SessionRead{}, err
	}
	// The command is committed; what it started shows a moment later.
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, session, 3)
	if err != nil {
		// It was done; only the look afterwards failed.
		return nil, SessionRead{Entries: []SessionEntry{}, Error: "done, but the session could not be read back: " + err.Error()}, nil
	}
	return nil, out, nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// SessionAnswerInput is session_answer's request.
type SessionAnswerInput struct {
	Machine  string              `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session  string              `json:"session" jsonschema:"the session id"`
	Request  string              `json:"request" jsonschema:"waitingOn.id from session_read: the request this answers, so an answer never lands on a later one"`
	Decision string              `json:"decision,omitempty" jsonschema:"one of the decisions in waitingOn.options, such as accept, accept_session, decline or cancel. For questions, accept sends the answers and decline refuses to answer"`
	Answers  map[string][]string `json:"answers,omitempty" jsonschema:"for questions: each question's id from waitingOn.questions, with the labels chosen (more than one only when the question says multi) or the user's own words when it takes free text"`
	Note     string              `json:"note,omitempty" jsonschema:"what to tell the agent with the answer, such as why a request was declined"`
}

func (s *Server) sessionAnswer(ctx context.Context, req *mcp.CallToolRequest, in SessionAnswerInput) (*mcp.CallToolResult, SessionRead, error) {
	if in.Request == "" {
		return nil, SessionRead{}, errors.New("pass request: waitingOn.id from session_read")
	}
	if in.Decision == "" {
		if len(in.Answers) == 0 {
			return nil, SessionRead{}, errors.New("pass a decision from waitingOn.options, or answers to its questions")
		}
		in.Decision = "accept"
	}
	return s.steer(ctx, req, in.Machine, in.Session, "request.answer", map[string]any{
		"requestId": in.Request, "decision": in.Decision, "answers": in.Answers, "feedback": in.Note, "via": s.cfg.GrantName})
}

// SessionSendInput is session_send's request.
type SessionSendInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Text    string `json:"text" jsonschema:"the message, in the user's words"`
}

func (s *Server) sessionSend(ctx context.Context, req *mcp.CallToolRequest, in SessionSendInput) (*mcp.CallToolResult, SessionRead, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, SessionRead{}, errors.New("a message needs text")
	}
	return s.steer(ctx, req, in.Machine, in.Session, "turn.send", map[string]any{"messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12)), "text": in.Text})
}

// SessionStopInput is session_stop's request.
type SessionStopInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
}

func (s *Server) sessionStop(ctx context.Context, req *mcp.CallToolRequest, in SessionStopInput) (*mcp.CallToolResult, SessionRead, error) {
	return s.steer(ctx, req, in.Machine, in.Session, "turn.interrupt", map[string]any{})
}

// FoldersInput is folders_list's request.
type FoldersInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"a machine id or name; empty for every machine"`
}

// Folder is a place sessions have worked.
type Folder struct {
	Machine   string    `json:"machine"`
	MachineID string    `json:"machineId"`
	Folder    string    `json:"folder" jsonschema:"the full path: a repository's main folder when it is one"`
	Git       bool      `json:"git" jsonschema:"it is a git repository, so a session can have a branch of its own"`
	Agents    []string  `json:"agents" jsonschema:"the agents that have worked here: claude, codex"`
	Sessions  int       `json:"sessions"`
	LastUsed  time.Time `json:"lastUsed"`
}

// Folders is folders_list's answer.
type Folders struct {
	Folders    []Folder  `json:"folders"`
	Skipped    []Machine `json:"skipped,omitempty"`
	ApproveURL string    `json:"approveUrl,omitempty"`
}

func (s *Server) foldersList(ctx context.Context, req *mcp.CallToolRequest, in FoldersInput) (*mcp.CallToolResult, Folders, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, Folders{}, err
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, Folders{}, err
	}
	if in.Machine != "" {
		h, err := pick(hosts, in.Machine)
		if err != nil {
			return nil, Folders{}, err
		}
		hosts = []relayHost{h}
	}
	type result struct {
		folders []Folder
		skipped *Machine
	}
	results := each(hosts, func(h relayHost) result {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, access, err := s.dial(ctx, u, h, peer.ScopeView)
		if c == nil {
			m := &Machine{ID: h.ID, Name: h.Name, Online: h.Online, Access: access}
			if err != nil {
				m.Error = err.Error()
			}
			return result{skipped: m}
		}
		defer c.Close()
		var res struct {
			Sub      string        `json:"sub"`
			Sessions []hostSession `json:"sessions"`
		}
		if err := c.Call(ctx, "sessions.watch", nil, &res); err != nil {
			return result{skipped: &Machine{ID: h.ID, Name: h.Name, Online: true, Access: AccessError, Error: err.Error()}}
		}
		_ = c.Call(ctx, "subscription.cancel", map[string]string{"sub": res.Sub}, nil)
		byPath := map[string]*Folder{}
		for _, hs := range res.Sessions {
			path, git := hs.Cwd, false
			if hs.Git != nil && hs.Git.Repo != "" {
				path, git = hs.Git.Repo, true
			}
			f := byPath[path]
			if f == nil {
				f = &Folder{Machine: h.Name, MachineID: h.ID, Folder: path, Agents: []string{}}
				byPath[path] = f
			}
			f.Git = f.Git || git
			f.Sessions++
			if !slices.Contains(f.Agents, hs.Harness) {
				f.Agents = append(f.Agents, hs.Harness)
			}
			if hs.UpdatedAt.After(f.LastUsed) {
				f.LastUsed = hs.UpdatedAt
			}
		}
		out := make([]Folder, 0, len(byPath))
		for _, f := range byPath {
			slices.Sort(f.Agents)
			out = append(out, *f)
		}
		return result{folders: out}
	})
	out := Folders{Folders: []Folder{}}
	answered := slices.ContainsFunc(results, func(r result) bool { return r.skipped == nil })
	if !answered && slices.ContainsFunc(results, func(r result) bool { return r.skipped != nil && r.skipped.Access == AccessNeedsApproval }) {
		if ask, err := s.approval(u, req); ask != nil || err != nil {
			return ask, Folders{}, err
		}
	}
	for _, r := range results {
		out.Folders = append(out.Folders, r.folders...)
		if r.skipped != nil {
			out.Skipped = append(out.Skipped, *r.skipped)
			if r.skipped.Access == AccessNeedsApproval && out.ApproveURL == "" {
				key, _ := s.key(u)
				out.ApproveURL = s.approveURL(u, key)
			}
		}
	}
	slices.SortFunc(out.Folders, func(a, b Folder) int { return b.LastUsed.Compare(a.LastUsed) })
	return nil, out, nil
}

// SessionStartInput is session_start's request.
type SessionStartInput struct {
	Machine     string `json:"machine" jsonschema:"the machine id or name, from machines_list"`
	Agent       string `json:"agent" jsonschema:"claude (Claude Code) or codex"`
	Folder      string `json:"folder" jsonschema:"the full path of the folder to work in, such as one from folders_list"`
	Prompt      string `json:"prompt" jsonschema:"the first message, in the user's words: what the session is to do"`
	Name        string `json:"name,omitempty" jsonschema:"a title for the session; left out, it is named from the prompt"`
	Permissions string `json:"permissions,omitempty" jsonschema:"ask (the default), accept-edits, auto or full-access"`
	Plan        bool   `json:"plan,omitempty" jsonschema:"start in plan mode: the agent proposes a plan and waits for it to be approved (Claude Code only)"`
	Branch      string `json:"branch,omitempty" jsonschema:"give the session its own git worktree on a new branch of this name; the folder must be in a git repository"`
	From        string `json:"from,omitempty" jsonschema:"with branch: a local revision such as main, or 'published main' to fetch main's upstream before branching; defaults to the current commit"`
	Model       string `json:"model,omitempty" jsonschema:"a model id the agent offers; its default when left out"`
	Effort      string `json:"effort,omitempty" jsonschema:"reasoning effort, where the model takes one: low, medium, high…"`
}

var startModes = []string{"ask", "accept-edits", "auto", "full-access"}

func (s *Server) sessionStart(ctx context.Context, req *mcp.CallToolRequest, in SessionStartInput) (*mcp.CallToolResult, SessionRead, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, SessionRead{}, err
	}
	in.Agent, in.Folder = strings.ToLower(strings.TrimSpace(in.Agent)), strings.TrimSpace(in.Folder)
	switch {
	case in.Machine == "":
		return nil, SessionRead{}, errors.New("pass the machine, from machines_list")
	case in.Agent != "claude" && in.Agent != "codex":
		return nil, SessionRead{}, errors.New("agent is claude or codex")
	case !strings.HasPrefix(in.Folder, "/"):
		return nil, SessionRead{}, errors.New("folder is a full path, starting with /; folders_list shows the ones in use")
	case strings.TrimSpace(in.Prompt) == "":
		return nil, SessionRead{}, errors.New("a session needs a first prompt")
	}
	if in.Permissions == "" {
		// Unasked, a session started from here asks before it acts: the person is not watching it.
		in.Permissions = "ask"
	}
	if !slices.Contains(startModes, in.Permissions) {
		return nil, SessionRead{}, fmt.Errorf("permissions is one of %s", strings.Join(startModes, ", "))
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute) // a worktree of a large repository takes a while
	defer cancel()
	c, h, ask, early, err := s.reach(ctx, req, u, in.Machine, peer.ScopeSteer)
	if c == nil {
		if early == nil {
			early = &SessionRead{}
		}
		return ask, *early, err
	}
	defer c.Close()
	id := "ses_mcp-" + hex.EncodeToString(randomBytes(12))
	args := map[string]any{"sessionId": id, "harness": in.Agent, "cwd": in.Folder, "mode": in.Permissions, "plan": in.Plan,
		"prompt": in.Prompt, "messageId": "msg-mcp-" + hex.EncodeToString(randomBytes(12))}
	if in.Name = strings.TrimSpace(in.Name); in.Name != "" {
		args["title"] = in.Name
	}
	if in.Model != "" {
		args["model"] = in.Model
	}
	if in.Effort != "" {
		args["effort"] = in.Effort
	}
	if in.Branch = strings.TrimSpace(in.Branch); in.Branch != "" {
		args["worktree"] = map[string]any{"branch": in.Branch, "from": strings.TrimSpace(in.From), "background": true}
	}
	cmd := map[string]any{"id": "mcp-" + hex.EncodeToString(randomBytes(12)), "op": "session.start", "args": args}
	if err := c.Call(ctx, "command", cmd, nil); err != nil {
		if needsSteer(err) {
			recordGrantRequest(ctx, c, u, peer.ScopeSteer)
			return s.machineApproval(u, req, h, peer.ScopeSteer)
		}
		return nil, SessionRead{}, err
	}
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, id, 3)
	if err != nil {
		return nil, SessionRead{Session: Session{Machine: h.Name, MachineID: h.ID, ID: id}, Entries: []SessionEntry{}, Error: "started, but the session could not be read back: " + err.Error()}, nil
	}
	return nil, out, nil
}
