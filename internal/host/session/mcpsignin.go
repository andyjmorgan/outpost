package session

import (
	"context"
	"net/url"
	"strings"
)

// MethodSessionMCPSignIn starts the sign-in of one of a session's tool servers;
// MethodSessionMCPReconnect connects one again.
const (
	MethodSessionMCPSignIn    = "session.mcpSignIn"
	MethodSessionMCPReconnect = "session.mcpReconnect"
)

// MCPSignIn is a tool server's sign-in, as its harness started it: the page to open, and whether
// it ends by calling back to the machine (a localhost address) or on the provider's own site.
type MCPSignIn struct {
	URL      string `json:"url"`
	Callback bool   `json:"callback"`
}

// MCPAuthenticator is a runtime that can start a tool server's sign-in. The harness waits for
// the callback itself and reconnects the server once it comes.
type MCPAuthenticator interface {
	MCPAuthenticate(ctx context.Context, server string) (*MCPSignIn, error)
}

// MCPReconnector is a runtime that can connect a tool server again.
type MCPReconnector interface {
	MCPReconnect(ctx context.Context, server string) error
}

// liveRuntime is the session's process, started if it is not running and never replaced.
func (s *Service) liveRuntime(ctx context.Context, sessionID string) (Runtime, error) {
	l := s.session(sessionID)
	l.mu.Lock()
	defer l.mu.Unlock()
	return s.runtime(ctx, l, sessionID, "")
}

// ReconnectMCP connects a session's tool server again.
func (s *Service) ReconnectMCP(ctx context.Context, sessionID, server string) error {
	server = strings.TrimSpace(server)
	if server == "" {
		return errf("invalid", "which server?")
	}
	rt, err := s.liveRuntime(ctx, sessionID)
	if err != nil {
		return err
	}
	re, ok := rt.(MCPReconnector)
	if !ok {
		return errf("unavailable", "this agent cannot reconnect a tool server from here")
	}
	if err := re.MCPReconnect(ctx, server); err != nil {
		return errf("agent_error", "%v", err)
	}
	return nil
}

// SignInMCP starts the sign-in of a session's tool server and puts its link in the conversation,
// where any device can open it and paste the callback back. Like Inspect, it starts the session's
// process if it is not running, and never replaces a running one.
func (s *Service) SignInMCP(ctx context.Context, sessionID, server string) (*MCPSignIn, error) {
	server = strings.TrimSpace(server)
	if server == "" {
		return nil, errf("invalid", "which server?")
	}
	rt, err := s.liveRuntime(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	auth, ok := rt.(MCPAuthenticator)
	if !ok {
		return nil, errf("unavailable", "this agent cannot sign in to a tool server from here")
	}
	in, err := auth.MCPAuthenticate(ctx, server)
	if err != nil {
		return nil, errf("agent_error", "%v", err)
	}
	if in.URL == "" {
		return in, nil // signed in already, without anyone's help
	}
	if u, perr := url.Parse(in.URL); perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errf("agent_error", "the sign-in page for %s is not a web address", server)
	}
	link := map[string]any{"id": newID("lnk"), "url": in.URL, "source": "mcp", "server": server}
	if s.OpenLink != nil {
		err = s.OpenLink(sessionID, link)
	} else {
		err = s.AddItem(ctx, sessionID, "link", link)
	}
	if err != nil {
		s.Logf("session %s: sign-in link for %s: %v", sessionID, server, err)
	}
	return in, nil
}
