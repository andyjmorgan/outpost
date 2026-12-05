package peer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

const (
	codeInvalidParams = -32602
	codeInternal      = -32603
)

var errBrowserGrant = errors.New("that key is a browser's, not a service's")

// GrantMethods are the only routed methods a delegated key may call, on top of its scopes. The
// view and steer scopes also cover files, git, processes and metrics for a browser; a grant
// reaches sessions, named agents, models and usage, and nothing else.
//
// Not session.subscribe or session.page: a session's history holds the login links its CLI
// opened. A grant reads a session through session.recent, or session.read when it may steer;
// both tell only what they were written to tell, and neither a login link.
var GrantMethods = map[string]bool{
	wire.MethodAgentsCreate:         true, // create an idle permanent chat; full access needs the terminal scope
	wire.MethodAgentsGetSchedule:    true,
	wire.MethodAgentsSetSchedule:    true,
	wire.MethodAgentsSetWake:        true, // schedule a future turn for a named chat
	wire.MethodAgentsReadDefinition: true, // a named agent's profile and standing prompt
	wire.MethodAgentsSaveProfile:    true, // its standing prompt and name only, at the revision read
	wire.MethodAgentsDelete:         true, // a named agent only, at the revision read
	wire.MethodSessionsWatch:        true,
	wire.MethodSessionRecent:        true,
	wire.MethodSessionRead:          true, // steer only, by its scope
	wire.MethodSubscriptionCancel:   true,
	wire.MethodModelsList:           true,
	wire.MethodUsageRead:            true,
	wire.MethodCommand:              true, // steer only, by its scope
}

// MCPName is what machines list the Outpost MCP key as.
const MCPName = "Outpost MCP"

// MCPSetting is the account's Outpost MCP setting as one machine holds it: whether the owner's
// MCP key may reach it, whether that key may steer (otherwise it only reads), and whether it may
// also run sessions in full access.
type MCPSetting struct {
	Enabled bool `json:"enabled"`
	Steer   bool `json:"steer"`
	// FullAccess, with Steer, gives the key the terminal scope. Of what terminal covers, a
	// delegated key reaches only the full-access checks on command (session.start, configure,
	// fork and a worktree's setup): GrantMethods still keeps it from shells and processes. But a
	// full-access session runs any command, so this is as much as a shell on the machine.
	FullAccess bool `json:"fullAccess"`
	// KeepFullAccess is a setting that left fullAccess out: a browser from before it. It keeps
	// the terminal scope the key holds rather than take it away, so an old tab left open cannot
	// undo full access the account still allows. Turning MCP or steering off still drops it.
	KeepFullAccess bool `json:"-"`
	// Revision is the setting's revision, which the server assigns on each change. A machine
	// refuses one older than the last it took, so a browser holding a stale setting cannot undo a
	// newer one another browser applied.
	Revision int64 `json:"revision,omitempty"`
}

// MCPState is mcp.set's answer and part of grants.list's.
type MCPState struct {
	MCPSetting
	ClientID string `json:"clientId,omitempty"`
	// Revision is the last setting revision the machine took.
	Revision int64 `json:"revision"`
	// Configured is false on a machine with no Outpost MCP service to fetch the key from.
	Configured bool `json:"configured"`
}

// wire is a trusted key as grants.list lists it. LastUsed is always written: omitempty never
// left out a time.Time.
func (r *Record) wire() wire.ClientKey {
	out := wire.ClientKey{ClientID: r.ClientID, PublicKey: r.PublicKey, Name: wire.Opt(r.Name), Scopes: r.Scopes,
		AddedAt: wire.Time(r.AddedAt), LastUsed: wire.Ptr(wire.Time(r.LastUsed))}
	if g := r.Grant; g != nil {
		out.Grant = &wire.ClientGrant{ID: g.ID, LastUsed: wire.Time(g.LastUsed), By: g.By}
	}
	return out
}

func (st MCPState) wire() wire.MCPState {
	return wire.MCPState{Enabled: st.Enabled, Steer: st.Steer, FullAccess: wire.Ptr(st.FullAccess), ClientID: wire.Opt(st.ClientID), Revision: st.Revision, Configured: st.Configured}
}

func (t *Table) mcpState() MCPState {
	out := MCPState{Configured: t.MCPURL != "", Revision: t.Store.mcpRevision()}
	for _, r := range t.Store.List() {
		if r.Grant != nil && r.Active(time.Now()) {
			out.Enabled, out.Steer, out.FullAccess, out.ClientID = true, r.Has(ScopeSteer), r.Has(ScopeTerminal), r.ClientID
		}
	}
	return out
}

// grants answers grants.list and mcp.set. Only an owner's browser holding the admin scope may
// call them: never a delegated key, so the MCP key cannot widen itself.
func (p *Peer) grants(msg *wire.Message) {
	rec := p.rec.Load()
	if rec == nil || rec.Grant != nil || !rec.Has(ScopeAdmin) {
		p.ep.Answer(msg, nil, wire.Errorf(CodeForbidden, "only a trusted browser with the admin scope can manage MCP access"))
		return
	}
	t := p.t
	switch msg.Method {
	case wire.MethodGrantsList:
		out := []wire.ClientKey{}
		for _, r := range t.Store.List() {
			if r.Grant != nil && r.Active(time.Now()) {
				out = append(out, r.wire())
			}
		}
		p.ep.Answer(msg, wire.GrantsListResult{Grants: out, MCP: t.mcpState().wire()}, nil)
	case wire.MethodMcpSet:
		var setting wire.MCPSetting
		if json.Unmarshal(msg.Params, &setting) != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "invalid MCP setting"))
			return
		}
		in := MCPSetting{Enabled: setting.Enabled, Steer: setting.Steer, FullAccess: wire.Val(setting.FullAccess, false),
			KeepFullAccess: setting.FullAccess == nil, Revision: wire.Val(setting.Revision, 0)}
		// Fetching the key takes a network call: not on this channel's receive loop. The order
		// is taken here, so of two changes the later one asked always wins.
		seq := t.mcpSeq.Add(1)
		go func() {
			if err := t.setMCP(p.ctx, seq, in, rec.ClientID); err != nil {
				code := codeInternal
				if errors.Is(err, errBrowserGrant) {
					code = codeInvalidParams
				}
				p.ep.Answer(msg, nil, wire.Errorf(code, "%s", err.Error()))
				return
			}
			p.ep.Answer(msg, t.mcpState().wire(), nil)
		}()
	}
}

// setMCP applies the setting. Turning MCP on fetches the owner's MCP public key from this
// machine's own configured Outpost MCP service, over TLS: neither the browser nor the relay
// supplies the key, so neither can slip in one of its own.
//
// Changes apply one at a time. One with an older revision than the machine took is dropped, as is
// one asked before another of the same revision that already applied: it answers with the state
// the later one left.
func (t *Table) setMCP(ctx context.Context, seq uint64, in MCPSetting, by string) error {
	t.mcpMu.Lock()
	defer t.mcpMu.Unlock()
	if stored := t.Store.mcpRevision(); in.Revision < stored || (in.Revision == stored && seq < t.mcpApplied) {
		return nil
	}
	t.mcpApplied = max(t.mcpApplied, seq)
	var gone []string
	if !in.Enabled {
		var err error
		if gone, err = t.Store.ClearGrants(in.Revision); err != nil {
			return err
		}
		t.logf("Outpost MCP turned off by %s", by)
	} else {
		if t.MCPURL == "" {
			return errors.New("this machine has no Outpost MCP service configured (OUTPOST_MCP_URL)")
		}
		if t.Owner == "" {
			return errors.New("this machine is not enrolled to an account")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		pub, err := FetchMCPKey(ctx, t.MCPURL, t.Owner)
		if err != nil {
			// The key service being down must not stop a change of scope (narrowing, above all):
			// keep the key the machine already holds.
			if cur := t.Store.mcpRecord(); cur != nil {
				t.logf("could not refresh the Outpost MCP key, keeping the one held: %v", err)
				pub, _ = hex.DecodeString(cur.PublicKey)
			} else {
				return err
			}
		}
		scopes := []string{ScopeView}
		if in.Steer {
			scopes = append(scopes, ScopeSteer)
			// Full access only ever comes with steer: without it the key cannot start a session.
			// Kept, never granted, when the setting leaves it out.
			if cur := t.Store.mcpRecord(); in.FullAccess || (in.KeepFullAccess && cur != nil && cur.Has(ScopeTerminal)) {
				scopes = append(scopes, ScopeTerminal)
			}
		}
		var r *Record
		if r, gone, err = t.Store.SetMCP(pub, MCPName, scopes, by, in.Revision); err != nil {
			return err
		}
		t.logf("Outpost MCP key %s set to %v by %s", r.ClientID, r.Scopes, by)
	}
	// Channels opened under the old setting end, and reopen under the new one.
	for _, id := range slices.Compact(gone) {
		t.closeClient(id, sc.ReasonRevoked)
	}
	return nil
}

// FetchMCPKey asks the Outpost MCP service at endpoint for the account's MCP public key.
func FetchMCPKey(ctx context.Context, endpoint, account string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/key?account="+url.QueryEscape(account), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the Outpost MCP service could not be reached: %w", err)
	}
	defer res.Body.Close()
	var out struct {
		PublicKey string `json:"publicKey"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&out) != nil {
		return nil, fmt.Errorf("the Outpost MCP service answered %d for the account's key", res.StatusCode)
	}
	pub, err := hex.DecodeString(out.PublicKey)
	if err != nil || len(pub) != 32 {
		return nil, errors.New("the Outpost MCP service sent a malformed key")
	}
	return pub, nil
}
