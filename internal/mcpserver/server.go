// Package mcpserver is Outpost's MCP service. It reaches machines the way a browser does,
// through the relay and a Noise channel, with one key per account that a trusted browser
// turned on in Preferences. The service is the one place that sees plaintext for these calls;
// the relay still does not.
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
	"github.com/andyjmorgan/outpost/internal/host/gitops"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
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
	// Outpost is the server's base URL for the API and the relay; WebURL is the web app.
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

	// extend adds tools to each server built, for tests.
	extend func(*mcp.Server)
}

// New discovers the issuer's keys.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.GrantName == "" {
		cfg.GrantName = peer.MCPName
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
	return s.cfg.Keys.For(u.Subject)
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

// Path is where MCP is served, as Bifrost does.
const Path = "/mcp"

// Handler serves MCP at /mcp, its RFC 9728 metadata (at the root and the path-suffixed
// well-known), and health.
func (s *Server) Handler() http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.mcp() }, &mcp.StreamableHTTPOptions{Stateless: true})
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path+"/key", s.publicKey)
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

// withIcons gives a tool its picture, and its title in the annotations too: clients from before
// the top-level title read the name to show from there.
func withIcons(t *mcp.Tool) *mcp.Tool {
	t.Icons = glyphIcons[t.Name]
	if t.Annotations != nil {
		t.Annotations.Title = t.Title
	}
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
	srv := mcp.NewServer(&mcp.Implementation{Name: "outpost", Title: "Outpost", Version: s.cfg.Version, WebsiteURL: s.cfg.WebURL, Icons: brandIcons}, &mcp.ServerOptions{
		Instructions: "Outpost reaches coding sessions on the user's own machines. The user turns this on, and decides whether it may " +
			"steer or only read, and whether sessions may be started in full access, under Preferences in the Outpost web app; a tool that is not allowed says so. " +
			"Reading is free. Answering a session's request, sending it a message or stopping it acts on the user's machine: do those as the user asks, not on your own judgement.",
	})
	if s.extend != nil {
		s.extend(srv)
	}
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "whoami", Title: "Who am I", Annotations: readOnly(),
		Description: "The signed-in Outpost account, the key machines know this service by, and whether the account allows MCP, steering and full-access sessions."}), s.whoami)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "machines_list", Title: "List machines", Annotations: readOnly(),
		Description: "The user's machines: whether each is online, and what this service may do there."}), s.machinesList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "sessions_list", Title: "List sessions", Annotations: readOnly(),
		Description: "Coding sessions (Claude Code, Codex) on the user's machines: title, folder, status, and whether one is waiting on the user. " +
			"Pass machine to ask one machine; otherwise every online machine is asked."}), s.sessionsList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_read", Title: "Read a session", Annotations: readOnly(),
		Description: "The newest end of one coding session, to tell how it is getting on: its status, what it is waiting on the user for, " +
			"and the last few things said, each followed by one line per step the agent has taken since, including what it asked the user and how that was answered. " +
			"When waitingOn is set the session does nothing until that is answered: session_answer answers it. " +
			"Take machineId and id from sessions_list. With steer access each step also carries what came of it (what a command printed, " +
			"what a tool answered) and the agent's thinking is included; with view access only, it is the messages and one line per step."}), s.sessionRead)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "folders_list", Title: "List folders", Annotations: readOnly(),
		Description: "The folders the user's sessions have worked in on each machine, most recent first: where a new session is most likely wanted. " +
			"A folder not listed can still be used with session_start by its full path."}), s.foldersList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "github_repos_list", Title: "List GitHub repositories", Annotations: readOnly(),
		Description: "List repositories accessible through the user's GitHub connection in Outpost Preferences → Integrations. Returns up to 100 recently pushed repositories, or up to 50 name matches with query. Use fullName as session_start's github and defaultBranch as its from. Needs Allow MCP, but not steering or an online machine."}), s.githubReposList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "github_branches_list", Title: "List GitHub branches", Annotations: readOnly(),
		Description: "List a GitHub repository's source branches through the user's GitHub connection in Outpost Preferences → Integrations, default branch first (up to 1000 branches). Use one as session_start's from; branch names the new branch to create. Needs Allow MCP, but not steering or an online machine."}), s.githubBranchesList)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_schedule", Title: "Manage a named agent schedule", Annotations: acts(false),
		Description: "Read, set or cancel a named agent's recurring assignment: every X hours from a first run, or daily at a local time in an IANA zone. Outpost runs it in the permanent chat and maintains recurrence even when the previous turn has finished. For a one-off run use agent_wake with a message. get also lists the pending wakes. Needs steer access."}), s.agentSchedule)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_wake", Title: "Schedule a named agent wake", Annotations: acts(false),
		Description: "Add or cancel a wake for a named agent on one of the user's machines, then end the current turn. With at (and an optional plain-text message of up to 4 KiB) it adds a wake and returns its id; an agent may have several. With cancel and an id it removes that wake; with cancel alone it removes them all. When due, including after downtime, Outpost resumes the permanent conversation with an outpost-notification block followed by the message. agent_schedule get lists pending wakes. Needs steer access."}), s.agentWake)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_profile", Title: "Read or edit a named agent's standing prompt", Annotations: acts(false),
		Description: "Read a named agent's profile and its exact standing prompt, or replace that prompt. get returns the name, job, harness, run settings, prompt and a revision. set takes the complete new prompt and the revision get returned; if the profile changed since, it is refused, so get again and reapply the edit. Only the prompt can change here: the name, job, harness and permission mode stay as the user set them in the Outpost web app. Edit the stored profile this way, not the AGENT.md file, which is only its copy. Needs steer access."}), s.agentProfile)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "agent_create", Title: "Create a named agent", Annotations: acts(false),
		Description: "Create a named agent on one of the user's machines, its home, with a permanent chat and standing instructions. Needs steer access. The chat starts idle in Ask mode. Use the returned chat URL to open it, or use session_send with its machine and session IDs to assign work."}), s.agentCreate)
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_start", Title: "Start a session", Annotations: acts(false),
		Description: "Start a new coding session on one of the user's machines: an agent (Claude Code or Codex) in a folder, with a first prompt. Needs steer access. " +
			"The agent then works on the user's machine with the permissions given, so start what the user asked for, where they asked. " +
			"permissions decides how much it may do unasked: ask (asks before commands and edits; the default here), accept-edits, auto, or full-access (never asks). " +
			"full-access is refused unless the user has turned on Allow full access in Outpost Preferences (whoami's fullAccess says whether they have): pick another mode then, or tell them. " +
			"Pass branch to give the session a git worktree of its own on a new branch, leaving the folder's checkout untouched. " +
			"To start from GitHub instead of a folder, pass github (owner/name), from (an existing source branch) and branch (a new branch name). " +
			"Find repositories and source branches with github_repos_list and github_branches_list. The host clones and fetches using the account's GitHub connection, then prepares a worktree in the background. " +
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
	mcp.AddTool(srv, withIcons(&mcp.Tool{Name: "session_complete", Title: "Mark a session complete", Annotations: acts(false),
		Description: "Mark a coding session complete, as the Complete button does, or reopen it with reopen: true. Needs steer access. " +
			"A complete session leaves the usual sessions_list (pass archived: true to see it) and its archivedAt is set; nothing in it is lost. " +
			"A named agent's permanent chat cannot be completed."}), s.sessionComplete)
	return srv
}

// WhoAmI is whoami's answer.
type WhoAmI struct {
	Subject  string `json:"subject"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	Username string `json:"username,omitempty"`
	KeyID    string `json:"keyId" jsonschema:"the id machines list this service's key under"`
	// MCP and Steer are the account's Outpost MCP setting (Preferences).
	MCP        bool `json:"mcp" jsonschema:"the account allows Outpost MCP"`
	Steer      bool `json:"steer" jsonschema:"the account allows steering; otherwise sessions can only be read"`
	FullAccess bool `json:"fullAccess" jsonschema:"the account allows starting sessions in full-access mode"`
}

func (s *Server) whoami(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, WhoAmI, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	key, err := s.key(u)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	a, err := s.access(ctx, u)
	if err != nil {
		return nil, WhoAmI{}, err
	}
	return nil, WhoAmI{Subject: u.Subject, Name: u.Name, Email: u.Email, Username: u.Username, KeyID: ClientID(key), MCP: a.Enabled, Steer: a.Steer, FullAccess: a.FullAccess}, nil
}

// relayHost is a row of the server's GET /api/v1/hosts.
type relayHost struct {
	ID           string `json:"hostId"`
	Name         string `json:"name"`
	DisplayName  string `json:"displayName"`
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
		// The name the owner gave it in the web app wins.
		if out.Hosts[i].DisplayName != "" {
			out.Hosts[i].Name = out.Hosts[i].DisplayName
		}
		if out.Hosts[i].Name == "" {
			out.Hosts[i].Name = out.Hosts[i].ID
		}
	}
	return out.Hosts, nil
}

// Access is what a machine says about this connection.
const (
	AccessGranted = "granted"
	// AccessNotEnabled is a machine that has not taken the account's MCP setting: it was
	// offline when the setting changed, or its Outpost is too old.
	AccessNotEnabled = "not_enabled"
	AccessOffline    = "offline"
	AccessError      = "error"
)

// dial opens a channel to one machine with the account's key.
func (s *Server) dial(ctx context.Context, u user, h relayHost) (*client.Conn, string, error) {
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
		return nil, AccessNotEnabled, fmt.Errorf("%s has not taken the Outpost MCP setting yet: open Preferences in the Outpost web app while it is online", h.Name)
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
	Access       string   `json:"access" jsonschema:"granted, not_enabled, offline or error"`
	Scopes       []string `json:"scopes,omitempty" jsonschema:"what this connection may do on the machine"`
	Error        string   `json:"error,omitempty"`
}

// Machines is machines_list's answer.
type Machines struct {
	Machines []Machine `json:"machines"`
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
	if _, err := s.gate(ctx, u, false); err != nil {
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
		c, access, err := s.dial(ctx, u, h)
		m.Access = access
		if err != nil {
			m.Error = err.Error()
		}
		if c != nil {
			defer c.Close()
			var info wire.HostInfoResult
			if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
				m.Access, m.Error = AccessError, err.Error()
			}
			m.Scopes = info.Scopes
		}
		return m
	})}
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
	Archived bool `json:"archived,omitempty" jsonschema:"include complete (archived) sessions, those with archivedAt set"`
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
	ArchivedAt  *time.Time `json:"archivedAt,omitempty" jsonschema:"when the session was marked complete; absent while it is open"`
	BackgroundN int        `json:"backgroundTasks,omitempty"`
}

// Sessions is sessions_list's answer.
type Sessions struct {
	Sessions []Session `json:"sessions"`
	// Skipped lists machines that were not asked, and why.
	Skipped []Machine `json:"skipped,omitempty"`
}

// hostSession is a host's session row, with its times read.
type hostSession struct {
	wire.Session
	updated  time.Time
	archived *time.Time
}

func hostSessionOf(w wire.Session) (hostSession, error) {
	updated, err := readTime(w.UpdatedAt)
	if err != nil {
		return hostSession{}, err
	}
	archived, err := readTimePtr(w.ArchivedAt)
	return hostSession{Session: w, updated: updated, archived: archived}, err
}

// readTime reads a date-time as encoding/json reads a time.Time.
func readTime(s string) (time.Time, error) {
	var t time.Time
	quoted, _ := json.Marshal(s)
	err := t.UnmarshalJSON(quoted)
	return t, err
}

func readTimePtr(s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	t, err := readTime(*s)
	return &t, err
}

// watched is one machine's session rows, or why it was not asked.
type watched struct {
	h        relayHost
	sessions []hostSession
	skipped  *Machine
}

// watchAll asks every machine (or the one named) for its session rows, concurrently.
func (s *Server) watchAll(ctx context.Context, u user, machine string) ([]watched, error) {
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, err
	}
	if machine != "" {
		h, err := pick(hosts, machine)
		if err != nil {
			return nil, err
		}
		hosts = []relayHost{h}
	}
	return each(hosts, func(h relayHost) watched {
		ctx, cancel := context.WithTimeout(ctx, perHost)
		defer cancel()
		c, access, err := s.dial(ctx, u, h)
		if c == nil {
			m := &Machine{ID: h.ID, Name: h.Name, Online: h.Online, Access: access}
			if err != nil {
				m.Error = err.Error()
			}
			return watched{h: h, skipped: m}
		}
		defer c.Close()
		var res wire.SessionsWatchResult
		err = c.Call(ctx, wire.MethodSessionsWatch, nil, &res)
		var sessions []hostSession
		for _, w := range res.Sessions {
			if err != nil {
				break
			}
			var hs hostSession
			hs, err = hostSessionOf(w)
			sessions = append(sessions, hs)
		}
		if err != nil {
			return watched{h: h, skipped: &Machine{ID: h.ID, Name: h.Name, Online: true, Access: AccessError, Error: err.Error()}}
		}
		_ = c.Call(ctx, wire.MethodSubscriptionCancel, wire.SubscriptionCancelParams{Sub: res.Sub}, nil)
		return watched{h: h, sessions: sessions}
	}), nil
}

// skippedOf is the machines a list could not ask.
func skippedOf(results []watched) (skipped []Machine) {
	for _, r := range results {
		if r.skipped != nil {
			skipped = append(skipped, *r.skipped)
		}
	}
	return skipped
}

func (s *Server) sessionsList(ctx context.Context, req *mcp.CallToolRequest, in SessionsInput) (*mcp.CallToolResult, Sessions, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, Sessions{}, err
	}
	if _, err := s.gate(ctx, u, false); err != nil {
		return nil, Sessions{}, err
	}
	results, err := s.watchAll(ctx, u, in.Machine)
	if err != nil {
		return nil, Sessions{}, err
	}
	out := Sessions{Sessions: []Session{}, Skipped: skippedOf(results)}
	for _, r := range results {
		for _, hs := range r.sessions {
			if hs.archived == nil || in.Archived {
				out.Sessions = append(out.Sessions, sessionRow(r.h, hs))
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
	Options   []WaitingOption   `json:"options,omitempty" jsonschema:"the answers the request offers; pass one's decision to session_answer"`
	Questions []WaitingQuestion `json:"questions,omitempty" jsonschema:"for a request of kind question or elicitation: what to answer, each by its id"`
	CreatedAt time.Time         `json:"createdAt"`
}

// WaitingOption is one answer a request offers.
type WaitingOption struct {
	Decision string `json:"decision" jsonschema:"the decision to pass to session_answer to choose it: accept, accept_session, decline or cancel"`
	Label    string `json:"label"`
	Warning  string `json:"warning,omitempty" jsonschema:"what to know before choosing it"`
}

// WaitingQuestion is one question a request asks.
type WaitingQuestion struct {
	ID       string           `json:"id" jsonschema:"the key of this question's answer in session_answer's answers"`
	Text     string           `json:"text"`
	Header   string           `json:"header,omitempty"`
	Options  []QuestionChoice `json:"options" jsonschema:"the choices; null for a question answered only in the user's own words"`
	Multi    bool             `json:"multi" jsonschema:"more than one choice may be given"`
	FreeText bool             `json:"freeText" jsonschema:"the user's own words may be given instead of a choice"`
	Optional bool             `json:"optional,omitempty" jsonschema:"the question may be left out of the answers"`
	Default  []string         `json:"default,omitzero" jsonschema:"what the answer starts as: choice labels or typed text. [] is none chosen; absent is no default"`
	Input    string           `json:"input,omitempty" jsonschema:"integer or number: a typed answer must be one"`
}

// QuestionChoice is one choice a question offers.
type QuestionChoice struct {
	Label       string `json:"label" jsonschema:"what to put in the question's answers to choose it"`
	Description string `json:"description,omitempty"`
}

// SessionRead is session_read's answer.
type SessionRead struct {
	Session   Session         `json:"session"`
	WaitingOn *SessionWaiting `json:"waitingOn,omitempty"`
	Entries   []SessionEntry  `json:"entries" jsonschema:"oldest first"`
	HasMore   bool            `json:"hasMore" jsonschema:"the session goes back further than entries"`
	Detail    string          `json:"detailLevel,omitempty" jsonschema:"full with steer access, summary with view access only"`
	// Access is set instead of the rest when the machine did not answer.
	Access string `json:"access,omitempty"`
	Error  string `json:"error,omitempty"`
}

func sessionRow(h relayHost, hs hostSession) Session {
	row := Session{Machine: h.Name, MachineID: h.ID, ID: hs.ID, Harness: string(hs.Harness), Cwd: hs.Cwd, Status: string(hs.Status), UpdatedAt: hs.updated,
		ArchivedAt: hs.archived, BackgroundN: len(hs.BackgroundTasks)}
	if hs.Title != nil {
		row.Title = *hs.Title
	}
	if hs.Git != nil && hs.Git.Branch != nil {
		row.Branch = *hs.Git.Branch
	}
	if hs.Preparation != nil {
		row.SetupPhase, row.Branch, row.LastError = string(hs.Preparation.Phase), hs.Preparation.Branch, wire.Val(hs.Preparation.Error, "")
	}
	if hs.Model != nil {
		row.Model = *hs.Model
	}
	if hs.PendingRequest != nil {
		row.NeedsYou = string(hs.PendingRequest.Kind)
	}
	if hs.LastError != nil {
		row.LastError = hs.LastError.Message
	}
	return row
}

// reach checks the account allows what is asked (steer or only read), then opens a channel to
// the machine a session is on. When the machine does not answer, the channel is nil and what to
// tell the client comes back instead.
func (s *Server) reach(ctx context.Context, u user, machine string, steer bool) (*client.Conn, relayHost, SessionRead, error) {
	if _, err := s.gate(ctx, u, steer); err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	return s.reachGated(ctx, u, machine)
}

// reachGated is reach once the setting has been checked.
func (s *Server) reachGated(ctx context.Context, u user, machine string) (*client.Conn, relayHost, SessionRead, error) {
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	h, err := pick(hosts, machine)
	if err != nil {
		return nil, relayHost{}, SessionRead{}, err
	}
	c, access, err := s.dial(ctx, u, h)
	if c != nil {
		return c, h, SessionRead{}, nil
	}
	out := SessionRead{Entries: []SessionEntry{}, Access: access}
	if err != nil {
		out.Error = err.Error()
	}
	return nil, h, out, nil
}

// read asks the machine for the newest end of a session. With full, a key that may steer reads
// in full; one that may only look, or an agent from before the full read, is refused that and
// gets the summary. Without full (the account is read-only) it is the summary whatever the
// machine's key may do: a machine that missed the change to read-only still holds steer.
func (s *Server) read(ctx context.Context, c *client.Conn, h relayHost, session string, messages int, full bool) (SessionRead, error) {
	var res wire.SessionRecent
	args := wire.SessionRecentParams{SessionID: session, Limit: wire.Ptr(int64(messages))}
	level := "full"
	var err error
	if full {
		err = c.Call(ctx, wire.MethodSessionRead, args, &res)
	}
	if !full || err != nil && (strings.Contains(err.Error(), "scope") || strings.Contains(err.Error(), wire.MethodSessionRead)) {
		level = "summary"
		err = c.Call(ctx, wire.MethodSessionRecent, args, &res)
	}
	if err != nil {
		// An agent from before either call refuses it by name, as one a grant may not make.
		if strings.Contains(err.Error(), wire.MethodSessionRecent) || strings.Contains(strings.ToLower(err.Error()), "method not found") {
			return SessionRead{}, fmt.Errorf("the Outpost agent on %s is too old to read a session this way; update it", h.Name)
		}
		return SessionRead{}, err
	}
	return readOf(h, res, level)
}

// readOf is session_read's answer from what the machine sent.
func readOf(h relayHost, res wire.SessionRecent, level string) (SessionRead, error) {
	hs, err := hostSessionOf(res.Session)
	if err != nil {
		return SessionRead{}, err
	}
	out := SessionRead{Session: sessionRow(h, hs), Entries: make([]SessionEntry, len(res.Entries)), HasMore: res.HasMore, Detail: level}
	for i, e := range res.Entries {
		at, err := readTime(e.At)
		if err != nil {
			return SessionRead{}, err
		}
		out.Entries[i] = SessionEntry{Kind: e.Kind, At: at, Text: e.Text, Status: wire.Val(e.Status, ""), Detail: wire.Val(e.Detail, ""),
			Clipped: wire.Val(e.Clipped, false)}
	}
	if w := res.WaitingOn; w != nil {
		created, err := readTime(w.CreatedAt)
		if err != nil {
			return SessionRead{}, err
		}
		out.WaitingOn = &SessionWaiting{ID: w.ID, Kind: string(w.Kind), Title: w.Title, Tool: wire.Val(w.Tool, ""), Command: wire.Val(w.Command, ""),
			Paths: w.Paths, Plan: wire.Val(w.Plan, ""), Detail: wire.Val(w.Detail, ""), AnswerBy: string(wire.Val(w.AnswerBy, "")),
			Options: waitingOptions(w.Options), Questions: waitingQuestions(w.Questions), CreatedAt: created}
	}
	return out, nil
}

// waitingOptions is a request's options as session_read tells them.
func waitingOptions(in []wire.SessionRequestOption) []WaitingOption {
	return wire.Each(in, func(o wire.SessionRequestOption) WaitingOption {
		return WaitingOption{Decision: o.Decision, Label: o.Label, Warning: wire.Val(o.Warning, "")}
	})
}

// waitingQuestions is a request's questions as session_read tells them.
func waitingQuestions(in []wire.SessionQuestion) []WaitingQuestion {
	return wire.Each(in, func(q wire.SessionQuestion) WaitingQuestion {
		out := WaitingQuestion{ID: q.ID, Text: q.Text, Header: wire.Val(q.Header, ""), Multi: q.Multi, FreeText: q.FreeText,
			Optional: wire.Val(q.Optional, false), Default: q.Default, Input: string(wire.Val(q.Input, ""))}
		out.Options = wire.Each(q.Options, func(o wire.Option) QuestionChoice {
			return QuestionChoice{Label: o.Label, Description: wire.Val(o.Description, "")}
		})
		return out
	})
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
	a, err := s.gate(ctx, u, false)
	if err != nil {
		return nil, SessionRead{}, err
	}
	c, h, early, err := s.reachGated(ctx, u, in.Machine)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	out, err := s.read(ctx, c, h, in.Session, in.Messages, a.Steer)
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
	c, h, early, err := s.reach(ctx, u, machine, true)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	if err := c.Call(ctx, wire.MethodCommand, command(session, op, args), nil); err != nil {
		if needsSteer(err) {
			return nil, SessionRead{}, readOnlyOn(h)
		}
		return nil, SessionRead{}, err
	}
	// The command is committed; what it started shows a moment later.
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, session, 3, true)
	if err != nil {
		// It was done; only the look afterwards failed.
		return nil, SessionRead{Entries: []SessionEntry{}, Error: "done, but the session could not be read back: " + err.Error()}, nil
	}
	return nil, out, nil
}

// command is a command for the host, with a fresh idempotency key.
func command(session, op string, args map[string]any) wire.Command {
	raw, _ := json.Marshal(args)
	cmd := wire.Command{ID: "mcp-" + hex.EncodeToString(randomBytes(12)), Op: op, Args: raw}
	if session != "" {
		cmd.SessionID = &session
	}
	return cmd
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

// SessionCompleteInput is session_complete's request.
type SessionCompleteInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Reopen  bool   `json:"reopen,omitempty" jsonschema:"reopen a complete session instead"`
}

func (s *Server) sessionComplete(ctx context.Context, req *mcp.CallToolRequest, in SessionCompleteInput) (*mcp.CallToolResult, SessionRead, error) {
	res, out, err := s.steer(ctx, req, in.Machine, in.Session, "session.archive", map[string]any{"archived": !in.Reopen})
	return res, out, completeRefusal(err)
}

// completeRefusal says plainly why the machine would not complete (or reopen) a session.
func completeRefusal(err error) error {
	var rpcErr *wire.Error
	switch {
	case !errors.As(err, &rpcErr):
		return err
	case strings.Contains(rpcErr.Message, "named agent"):
		return errors.New("this is a named agent's permanent chat; it cannot be marked complete or reopened")
	case strings.Contains(rpcErr.Message, "worktree setup"):
		return errors.New("this session's worktree is still being set up; cancel the setup or wait for it to finish, then mark it complete")
	}
	return err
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
	Folders []Folder  `json:"folders"`
	Skipped []Machine `json:"skipped,omitempty"`
}

func (s *Server) foldersList(ctx context.Context, req *mcp.CallToolRequest, in FoldersInput) (*mcp.CallToolResult, Folders, error) {
	u, err := userOf(req)
	if err != nil {
		return nil, Folders{}, err
	}
	if _, err := s.gate(ctx, u, false); err != nil {
		return nil, Folders{}, err
	}
	results, err := s.watchAll(ctx, u, in.Machine)
	if err != nil {
		return nil, Folders{}, err
	}
	out := Folders{Folders: []Folder{}, Skipped: skippedOf(results)}
	for _, r := range results {
		byPath := map[string]*Folder{}
		for _, hs := range r.sessions {
			path, git := hs.Cwd, false
			if hs.Git != nil && hs.Git.Repo != "" {
				path, git = hs.Git.Repo, true
			}
			f := byPath[path]
			if f == nil {
				f = &Folder{Machine: r.h.Name, MachineID: r.h.ID, Folder: path, Agents: []string{}}
				byPath[path] = f
			}
			f.Git = f.Git || git
			f.Sessions++
			if !slices.Contains(f.Agents, string(hs.Harness)) {
				f.Agents = append(f.Agents, string(hs.Harness))
			}
			if hs.updated.After(f.LastUsed) {
				f.LastUsed = hs.updated
			}
		}
		for _, f := range byPath {
			slices.Sort(f.Agents)
			out.Folders = append(out.Folders, *f)
		}
	}
	slices.SortFunc(out.Folders, func(a, b Folder) int { return b.LastUsed.Compare(a.LastUsed) })
	return nil, out, nil
}

// SessionStartInput is session_start's request.
type SessionStartInput struct {
	Machine     string `json:"machine" jsonschema:"the machine id or name, from machines_list"`
	Agent       string `json:"agent" jsonschema:"claude (Claude Code) or codex"`
	Folder      string `json:"folder,omitempty" jsonschema:"the full path of the folder to work in, such as one from folders_list; required unless github is given; do not combine with github"`
	GitHub      string `json:"github,omitempty" jsonschema:"GitHub repository as owner/name, from github_repos_list; instead of folder; requires from and branch and a GitHub connection in Outpost Preferences → Integrations"`
	Prompt      string `json:"prompt" jsonschema:"the first message, in the user's words: what the session is to do"`
	Name        string `json:"name,omitempty" jsonschema:"a title for the session; left out, it is named from the prompt"`
	Permissions string `json:"permissions,omitempty" jsonschema:"ask (the default), accept-edits, auto or full-access; full-access only when the user has allowed it in Outpost Preferences"`
	Plan        bool   `json:"plan,omitempty" jsonschema:"start in plan mode: the agent proposes a plan and waits for it to be approved (Claude Code only)"`
	Branch      string `json:"branch,omitempty" jsonschema:"give the session its own git worktree on a new branch of this name; required with github; with folder, the folder must be in a git repository"`
	From        string `json:"from,omitempty" jsonschema:"with github: required existing source branch name from github_branches_list (not a tag, commit or 'published main'); with folder and branch: a local revision or 'published main' to fetch main's upstream, defaulting to the current commit"`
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
	in.GitHub, in.Branch, in.From = strings.TrimSpace(in.GitHub), strings.TrimSpace(in.Branch), strings.TrimSpace(in.From)
	switch {
	case in.Machine == "":
		return nil, SessionRead{}, errors.New("pass the machine, from machines_list")
	case in.Agent != "claude" && in.Agent != "codex":
		return nil, SessionRead{}, errors.New("agent is claude or codex")
	case in.GitHub != "" && in.Folder != "":
		return nil, SessionRead{}, errors.New("pass either folder or github, not both")
	case in.GitHub != "" && !gitops.ValidGitHubRepo(in.GitHub):
		return nil, SessionRead{}, errors.New("github must be a repository as owner/name, from github_repos_list")
	case in.GitHub != "" && (in.From == "" || in.Branch == ""):
		return nil, SessionRead{}, errors.New("github needs from (an existing source branch) and branch (a new branch name)")
	case in.GitHub == "" && !strings.HasPrefix(in.Folder, "/"):
		return nil, SessionRead{}, errors.New("folder is a full path, starting with /; folders_list shows the ones in use")
	case in.From != "" && in.Branch == "":
		return nil, SessionRead{}, errors.New("from needs branch: the new branch to create")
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
	a, err := s.gate(ctx, u, true)
	if err != nil {
		return nil, SessionRead{}, err
	}
	if in.Permissions == "full-access" && !a.FullAccess {
		return nil, SessionRead{}, ErrNoFullAccess
	}
	c, h, early, err := s.reachGated(ctx, u, in.Machine)
	if c == nil {
		return nil, early, err
	}
	defer c.Close()
	if in.GitHub != "" {
		var info wire.HostInfoResult
		if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
			return nil, SessionRead{}, err
		}
		if info.Host == nil || !slices.Contains(info.Host.Capabilities, "session.github") {
			return nil, SessionRead{}, fmt.Errorf("update Outpost on %s to start sessions from GitHub", h.Name)
		}
	}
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
	if in.Branch != "" {
		worktree := map[string]any{"branch": in.Branch, "from": in.From, "background": true}
		if in.GitHub != "" {
			worktree["github"] = in.GitHub
		}
		args["worktree"] = worktree
	}
	if err := c.Call(ctx, wire.MethodCommand, command("", "session.start", args), nil); err != nil {
		if needsSteer(err) {
			return nil, SessionRead{}, readOnlyOn(h)
		}
		if needsTerminal(err) {
			return nil, SessionRead{}, noFullAccessOn(h)
		}
		return nil, SessionRead{}, err
	}
	select {
	case <-time.After(400 * time.Millisecond):
	case <-ctx.Done():
	}
	out, err := s.read(ctx, c, h, id, 3, true)
	if err != nil {
		return nil, SessionRead{Session: Session{Machine: h.Name, MachineID: h.ID, ID: id}, Entries: []SessionEntry{}, Error: "started, but the session could not be read back: " + err.Error()}, nil
	}
	return nil, out, nil
}
