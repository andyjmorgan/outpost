// Package mcpserver is Outpost's MCP service. It reaches machines the way a browser does,
// through the relay and a Noise channel, with one key per account that a trusted browser
// turned on in Preferences. The service is the one place that sees plaintext for these calls;
// the relay still does not.
package mcpserver

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flynn/noise"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/mcptools"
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

// tools is the registry served through this service.
func (s *Server) tools() *mcptools.Tools {
	return mcptools.New(backend{s}, s.cfg.WebURL, s.cfg.Version, s.cfg.GrantName)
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
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.tools().Server(mcptools.Public, s.extend) }, &mcp.StreamableHTTPOptions{Stateless: true})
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

// backend is the public service as the tool registry sees it: callers are signed-in users,
// machines are reached over the relay with the account's MCP key.
type backend struct{ s *Server }

func (b backend) Caller(req *mcp.CallToolRequest) (mcptools.Caller, error) { return userOf(req) }

func (b backend) Access(ctx context.Context, c mcptools.Caller) (mcptools.Access, error) {
	return b.s.access(ctx, c.(user))
}

func (b backend) Hosts(ctx context.Context, c mcptools.Caller) ([]mcptools.Host, error) {
	return b.s.hosts(ctx, c.(user))
}

func (b backend) Dial(ctx context.Context, c mcptools.Caller, h mcptools.Host) (mcptools.Conn, string, error) {
	conn, access, err := b.s.dial(ctx, c.(user), h)
	if conn == nil {
		// A nil *client.Conn is not a nil Conn.
		return nil, access, err
	}
	return conn, access, err
}

func (b backend) KeyID(c mcptools.Caller) (string, error) {
	key, err := b.s.key(c.(user))
	if err != nil {
		return "", err
	}
	return ClientID(key), nil
}

func (b backend) Identity(c mcptools.Caller) mcptools.WhoAmI {
	u := c.(user)
	return mcptools.WhoAmI{Subject: u.Subject, Name: u.Name, Email: u.Email, Username: u.Username}
}

// relayHost is a row of the server's GET /api/v1/hosts.
// relayHost is the tools' Host.
type relayHost = mcptools.Host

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

// dial opens a channel to one machine with the account's key.
func (s *Server) dial(ctx context.Context, u user, h relayHost) (*client.Conn, string, error) {
	if !h.Online {
		return nil, mcptools.AccessOffline, nil
	}
	hostKey, err := hex.DecodeString(h.HostKey)
	if err != nil || len(hostKey) != 32 {
		return nil, mcptools.AccessError, errors.New("the machine has not announced its key")
	}
	key, err := s.key(u)
	if err != nil {
		return nil, mcptools.AccessError, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The tools only make calls. Anyone may enrol a machine, and this service holds every
	// account's connections, so it keeps nothing a machine sends unasked (CallsOnly) and
	// reassembles one message at a time, as a machine sends them.
	opts := client.Options{Server: s.cfg.Outpost, Token: u.Token, HostID: h.ID, HostKey: hostKey, Static: key, Pattern: "KK",
		CallsOnly: true, MaxPartial: 1}
	c, err := client.Dial(ctx, opts)
	var ce *client.CloseError
	if errors.As(err, &ce) && (ce.Reason == sc.ReasonUnknownClient || ce.Reason == sc.ReasonGrantExpired || ce.Reason == sc.ReasonRevoked) {
		return nil, mcptools.AccessNotEnabled, mcptools.Linked(mcptools.AnchorMCP, fmt.Errorf("%s has not taken the Outpost MCP setting yet: open Preferences in the Outpost web app while it is online.", h.Name))
	}
	if err != nil {
		return nil, mcptools.AccessError, err
	}
	return c, mcptools.AccessGranted, nil
}
