package peer

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// Limits on what a browser may grant. A grant is for a service acting on the owner's behalf
// (the MCP service), so it may read and steer sessions but never touch files, open a terminal
// or grant further keys.
const (
	MaxGrantLifetime = 90 * 24 * time.Hour
	MinGrantIdle     = time.Minute
	MaxGrantIdle     = 30 * 24 * time.Hour
)

const (
	codeInvalidParams = -32602
	codeInternal      = -32603
)

var (
	errRequestGone  = errors.New("this access request is no longer pending")
	errBrowserGrant = errors.New("that key is a browser's, not a service's")
)

// GrantableScopes are the scopes a grant may carry.
var GrantableScopes = []string{ScopeView, ScopeSteer}

// GrantMethods are the only routed methods a delegated key may call, on top of its scopes. The
// view and steer scopes also cover files, git, processes and metrics for a browser; a grant
// reaches sessions and nothing else, which is what the approval page says.
//
// Not session.subscribe or session.page: a session's history holds the login links its CLI
// opened. A grant reads a session through session.recent, or session.read when it may steer;
// both tell only what they were written to tell, and neither a login link.
var GrantMethods = map[string]bool{
	"agents.create":       true, // create an idle permanent chat with Ask permissions
	"agents.getSchedule":  true,
	"agents.setSchedule":  true,
	"agents.setWake":      true, // schedule a future turn for a named chat
	"sessions.watch":      true,
	"session.recent":      true,
	"session.read":        true, // steer only, by its scope
	"subscription.cancel": true,
	"models.list":         true,
	"usage.read":          true,
	"command":             true, // steer only, by its scope
}

// GrantParams is grants.add's request.
type GrantParams struct {
	RequestedAt *time.Time `json:"requestedAt,omitempty"` // set when approving a specific pending request
	PublicKey   string     `json:"publicKey"`             // hex X25519
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Scopes      []string   `json:"scopes"`
	// LifetimeSeconds is the hard limit from now, on the machine's clock: a deadline from the
	// browser would be off by the two clocks' difference.
	LifetimeSeconds int64 `json:"lifetimeSeconds"`
	IdleSeconds     int64 `json:"idleSeconds"`
}

// grants answers grants.add, grants.list and grants.revoke. Only an owner's browser holding
// the admin scope may call them: never a delegated key, so a grant cannot extend itself.
func (p *Peer) grants(msg *wire.Message) {
	rec := p.rec.Load()
	if rec == nil || rec.Grant != nil || !rec.Has(ScopeAdmin) {
		p.ep.Answer(msg, nil, wire.Errorf(CodeForbidden, "only a trusted browser with the admin scope can manage grants"))
		return
	}
	t := p.t
	switch msg.Method {
	case MethodGrantsList:
		out := []Record{}
		var pending []GrantRequest
		err := t.Store.update(func(st *state) error {
			now := time.Now()
			st.pruneRequests(now)
			pending = slices.Clone(st.Requests)
			for _, r := range st.Peers {
				if r.Grant != nil && r.Active(now) {
					out = append(out, *r.clone())
				}
			}
			return nil
		})
		if err != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInternal, "%s", err.Error()))
			return
		}
		p.ep.Answer(msg, map[string]any{"grants": out, "requests": pending}, nil)
	case MethodGrantDismiss:
		var in struct {
			ClientID    string    `json:"clientId"`
			RequestedAt time.Time `json:"requestedAt"`
		}
		if json.Unmarshal(msg.Params, &in) != nil || in.ClientID == "" || in.RequestedAt.IsZero() {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "invalid request"))
			return
		}
		if err := t.Store.update(func(st *state) error {
			st.Requests = slices.DeleteFunc(st.Requests, func(r GrantRequest) bool { return r.ClientID == in.ClientID && r.RequestedAt.Equal(in.RequestedAt) })
			return nil
		}); err != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInternal, "%s", err.Error()))
			return
		}
		p.ep.Answer(msg, map[string]any{}, nil)
	case MethodGrantsRevoke:
		var params struct {
			ClientID string `json:"clientId"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		target := t.Store.Lookup(params.ClientID)
		if target == nil || target.Grant == nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "no such grant"))
			return
		}
		if err := t.Revoke(params.ClientID); err != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInternal, "%s", err.Error()))
			return
		}
		t.logf("grant %s revoked by %s", params.ClientID, rec.ClientID)
		p.ep.Answer(msg, map[string]any{}, nil)
	case MethodGrantsAdd:
		var params GrantParams
		if json.Unmarshal(msg.Params, &params) != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "bad grant"))
			return
		}
		pub, herr := hex.DecodeString(params.PublicKey)
		now := time.Now()
		idle := time.Duration(params.IdleSeconds) * time.Second
		lifetime := time.Duration(params.LifetimeSeconds) * time.Second
		var bad *wire.Error
		switch {
		case herr != nil || len(pub) != 32:
			bad = wire.Errorf(codeInvalidParams, "publicKey must be 32 bytes of hex")
		case params.ID == "" || len(params.ID) > 200:
			bad = wire.Errorf(codeInvalidParams, "id is required (at most 200 characters)")
		case len(params.Scopes) == 0 || slices.ContainsFunc(params.Scopes, func(s string) bool { return !slices.Contains(GrantableScopes, s) }):
			bad = wire.Errorf(codeInvalidParams, "a grant may only carry the scopes %v", GrantableScopes)
		case lifetime <= 0 || lifetime > MaxGrantLifetime:
			bad = wire.Errorf(codeInvalidParams, "lifetimeSeconds must be between 1 and %d", int(MaxGrantLifetime.Seconds()))
		case idle < MinGrantIdle || idle > MaxGrantIdle:
			bad = wire.Errorf(codeInvalidParams, "idleSeconds must be between %d and %d", int(MinGrantIdle.Seconds()), int(MaxGrantIdle.Seconds()))
		}
		if bad != nil {
			p.ep.Answer(msg, nil, bad)
			return
		}
		clientID := sc.ClientID(pub)
		name := params.Name
		if len(name) > 80 {
			name = name[:80]
		}
		if name == "" {
			name = "Delegated key"
		}
		r, err := t.Store.addGrant(clientID, pub, name, slices.Clone(params.Scopes), Grant{
			ID: params.ID, ExpiresAt: now.Add(lifetime).UTC(), IdleSeconds: params.IdleSeconds, By: rec.ClientID}, params.RequestedAt)
		if err != nil {
			code := codeInternal
			if errors.Is(err, errRequestGone) || errors.Is(err, errBrowserGrant) {
				code = codeInvalidParams
			}
			p.ep.Answer(msg, nil, wire.Errorf(code, "%s", err.Error()))
			return
		}
		// A replaced grant may carry less than before: channels opened under the old one end,
		// and reconnect under the new one.
		t.closeClient(clientID, sc.ReasonRevoked)
		t.logf("grant %s (%s, %v) added by %s until %s", clientID, name, r.Scopes, rec.ClientID, r.Grant.ExpiresAt.Format(time.RFC3339))
		p.ep.Answer(msg, map[string]any{"grant": r}, nil)
	}
}
