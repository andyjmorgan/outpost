package peer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A pending request records interest only. Trusted browsers still use grants.add.
type GrantRequest struct {
	ClientID    string    `json:"clientId"`
	PublicKey   string    `json:"publicKey"`
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Scope       string    `json:"scope"`
	RequestedAt time.Time `json:"requestedAt"`
}

const requestLifetime = 24 * time.Hour

func (st *state) pruneRequests(now time.Time) {
	st.Requests = slices.DeleteFunc(st.Requests, func(r GrantRequest) bool { return !r.RequestedAt.Add(requestLifetime).After(now) })
}

func (s *Store) requestGrant(req GrantRequest) error {
	return s.update(func(st *state) error {
		st.pruneRequests(req.RequestedAt)
		for _, rec := range st.Peers {
			if rec.ClientID == req.ClientID && rec.Active(req.RequestedAt) && (rec.Grant == nil || rec.Has(req.Scope)) {
				return nil
			}
		}
		for i, old := range st.Requests {
			if old.ClientID == req.ClientID {
				if req.Scope == ScopeSteer && old.Scope == ScopeView {
					st.Requests[i] = req
				}
				return nil
			}
		}
		if len(st.Requests) >= 100 {
			return errors.New("too many pending requests")
		}
		st.Requests = append(st.Requests, req)
		return nil
	})
}

// GrantIdentity is checked with the machine's configured Outpost MCP service. The
// machine supplies its enrolled owner and the key proven by the encrypted channel.
type GrantIdentity struct {
	Owner     string `json:"owner"`
	Client    string `json:"client"`
	ID        string `json:"id"`
	PublicKey string `json:"publicKey"`
}

func (p *Peer) requestGrant(msg *wire.Message) {
	var in struct {
		Client string `json:"client"`
		ID     string `json:"id"`
		Scope  string `json:"scope"`
	}
	if json.Unmarshal(msg.Params, &in) != nil || in.Client == "" || len(in.Client) > 256 || in.ID == "" || len(in.ID) > 200 || !slices.Contains(GrantableScopes, in.Scope) {
		p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "invalid grant request"))
		return
	}
	pub := hex.EncodeToString(p.pub)
	name := ""
	if rec := p.rec.Load(); rec != nil && rec.Grant != nil && rec.Grant.ID == in.ID {
		name = rec.Name
	} else if p.t.Owner != "" && p.t.MCPURL != "" {
		ctx, cancel := context.WithTimeout(p.ctx, 3*time.Second)
		defer cancel()
		name = grantServiceName(ctx, p.t.MCPURL, GrantIdentity{Owner: p.t.Owner, Client: in.Client, ID: in.ID, PublicKey: pub})
	}
	if name == "" {
		p.ep.Answer(msg, nil, wire.Errorf(CodeForbidden, "unrecognized Outpost MCP connection"))
		return
	}
	err := p.t.Store.requestGrant(GrantRequest{ClientID: p.clientID, PublicKey: pub, ID: in.ID, Name: name, Scope: in.Scope, RequestedAt: time.Now().UTC()})
	if err != nil {
		p.ep.Answer(msg, nil, wire.Errorf(codeInternal, "%s", err.Error()))
		return
	}
	p.ep.Answer(msg, map[string]any{}, nil)
}

func grantServiceName(ctx context.Context, endpoint string, id GrantIdentity) string {
	data, _ := json.Marshal(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/grant-identity", bytes.NewReader(data))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var out struct {
		Name string `json:"name"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&out) != nil || len(out.Name) > 80 {
		return ""
	}
	return out.Name
}
