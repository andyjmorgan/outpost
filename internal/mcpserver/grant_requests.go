package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/client"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A host checks its own account and the public key proven by the requesting channel.
// This endpoint only confirms a match. It never gives a caller a key or a grant.
func (s *Server) grantIdentity(w http.ResponseWriter, r *http.Request) {
	var id peer.GrantIdentity
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&id) != nil {
		http.Error(w, "invalid grant identity", http.StatusBadRequest)
		return
	}
	pub, err := hex.DecodeString(id.PublicKey)
	if err != nil || len(pub) != 32 || id.ID == "" || id.Owner == "" {
		http.Error(w, "invalid grant identity", http.StatusBadRequest)
		return
	}
	key, err := s.cfg.Keys.For(id.Owner, id.Client, id.ID)
	if err != nil || subtle.ConstantTimeCompare(key.Public, pub) != 1 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"name": s.cfg.GrantName})
}

func recordGrantRequest(ctx context.Context, c *client.Conn, u user, scope string) {
	// Older hosts only have the approval link. A failure to save the request
	// must leave both the link and URL elicitation available.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = c.Call(ctx, peer.MethodGrantRequest, map[string]string{"id": u.grantID(), "client": u.Client, "scope": scope}, nil)
}

func needsSteer(err error) bool {
	var rpcErr *wire.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == peer.CodeForbidden && strings.Contains(rpcErr.Message, `"steer" scope`)
}

// askSteer answers a machine that refused a command for want of steer: it records the request
// on the machine and sends the person to approve steer there.
func (s *Server) askSteer(ctx context.Context, c *client.Conn, u user, req *mcp.CallToolRequest, h relayHost) (*mcp.CallToolResult, SessionRead, error) {
	recordGrantRequest(ctx, c, u, peer.ScopeSteer)
	return s.machineApproval(u, req, h, peer.ScopeSteer)
}

func (s *Server) machineApproval(u user, req *mcp.CallToolRequest, h relayHost, scope string) (*mcp.CallToolResult, SessionRead, error) {
	key, err := s.key(u)
	if err != nil {
		return nil, SessionRead{}, err
	}
	link := s.approveURL(u, key) + "&machine=" + url.QueryEscape(h.ID) + "&scope=" + url.QueryEscape(scope)
	ask, err := s.elicitApproval(u, req, link, ClientID(key))
	return ask, SessionRead{Access: AccessNeedsApproval, ApproveURL: link, Entries: []SessionEntry{}}, err
}
