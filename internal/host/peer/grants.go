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
	wire.MethodAgentsCreate:            true, // create an idle permanent chat; full access needs the terminal scope
	wire.MethodAgentsListSchedules:     true,
	wire.MethodAgentsCreateSchedule:    true,
	wire.MethodAgentsUpdateSchedule:    true,
	wire.MethodAgentsDeleteSchedule:    true,
	wire.MethodAgentsListScheduleRuns:  true,
	wire.MethodAgentsGetScheduleRun:    true,
	wire.MethodAgentsCancelScheduleRun: true,
	wire.MethodAgentsListWakes:         true,
	wire.MethodAgentsGetSchedule:       true,
	wire.MethodAgentsSetSchedule:       true,
	wire.MethodAgentsSetWake:           true, // schedule a future turn for a named chat
	wire.MethodAgentsReadDefinition:    true, // a named agent's profile and standing prompt
	wire.MethodAgentsSaveProfile:       true, // prompt, name, folder and model, at the revision read
	wire.MethodAgentsDelete:            true, // a named agent only, at the revision read
	wire.MethodSessionsWatch:           true,
	wire.MethodSessionRecent:           true,
	wire.MethodSessionRead:             true, // steer only, by its scope
	wire.MethodSubscriptionCancel:      true,
	wire.MethodModelsList:              true,
	wire.MethodUsageRead:               true,
	wire.MethodCommand:                 true, // steer only, by its scope
	wire.MethodQuestionsList:           true, // what named agents have asked the person
	wire.MethodQuestionsRead:           true, // one question; never the agent's own resume note
}

// MCPName is what machines list the Outpost MCP key as.
const MCPName = "Outpost MCP"

// MCPSetting is the account's Outpost MCP setting as one machine holds it: whether the owner's
// MCP key may reach it, and whether that key may steer (otherwise it only reads).
//
// There are two levels and no third. A key that may steer can start a session and answer what
// it asks, so it already has as much as a shell on the machine; a separate full-access setting
// on top of steering drew a line that was not there. Steering therefore carries the terminal
// scope, which is what starting or moving a session into full access is checked against. Of
// what terminal covers, a delegated key still reaches only those checks: GrantMethods keeps it
// from shells and processes.
type MCPSetting struct {
	Enabled bool `json:"enabled"`
	Steer   bool `json:"steer"`
	// Revision is the setting's revision, which the server assigns on each change. A machine
	// refuses one older than the last it took, so a browser holding a stale setting cannot undo a
	// newer one another browser applied.
	Revision int64 `json:"revision,omitempty"`
}

// MCPState is mcp.set's answer and part of grants.list's.
type MCPState struct {
	MCPSetting
	// FullAccess says what Steer says. Browsers from when full access was a setting of its own
	// read it, so it is always written.
	FullAccess bool   `json:"fullAccess"`
	ClientID   string `json:"clientId,omitempty"`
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
			out.Enabled, out.Steer, out.FullAccess, out.ClientID = true, r.Has(ScopeSteer), r.Has(ScopeSteer), r.ClientID
		}
	}
	return out
}

// maxMachines bounds machines.set: far more machines than an account has.
const maxMachines = 256

// machines reads a machines.set: every entry a device id that is not this machine's, a 32-byte
// key and a known level, each device once.
func (t *Table) machines(in []wire.TrustedMachine) ([]Machine, error) {
	if len(in) > maxMachines {
		return nil, errors.New("too many machines")
	}
	out := make([]Machine, 0, len(in))
	seen := map[string]bool{}
	for _, m := range in {
		pub, err := hex.DecodeString(m.NoisePub)
		if err != nil || len(pub) != 32 || m.DeviceID == "" || len(m.DeviceID) > 128 || m.DeviceID == t.HostID || seen[m.DeviceID] || !knownLevel(string(m.Level)) {
			return nil, fmt.Errorf("invalid machine %q", m.DeviceID)
		}
		seen[m.DeviceID] = true
		out = append(out, Machine{DeviceID: m.DeviceID, NoisePub: hex.EncodeToString(pub), Level: machineLevel(string(m.Level))})
	}
	return out, nil
}

// setMachines takes the machines a browser vouches for: kept in the store, handed to the
// directory, and the channels of every machine whose entry changed closed. One list at a time,
// so what is kept and what the directory acts on are the same list.
func (t *Table) setMachines(list []Machine, by string) error {
	t.machinesMu.Lock()
	defer t.machinesMu.Unlock()
	if err := t.Store.SetMachines(list); err != nil {
		return err
	}
	t.logf("trusted machines set to %d by %s", len(list), by)
	if t.Directory != nil {
		if changed := t.Directory.SetTrusted(list); len(changed) > 0 {
			t.SiblingsChanged(changed)
		}
	}
	return nil
}

func trustedMachines(list []Machine) []wire.TrustedMachine {
	out := make([]wire.TrustedMachine, 0, len(list))
	for _, m := range list {
		out = append(out, wire.TrustedMachine{DeviceID: m.DeviceID, NoisePub: m.NoisePub, Level: wire.MachineLevel(m.Level)})
	}
	return out
}

// grants answers grants.list, mcp.set and machines.set. Only an owner's browser holding the
// admin scope may call them: never a delegated key, so the MCP key cannot widen itself, and
// never another machine.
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
		p.ep.Answer(msg, wire.GrantsListResult{Grants: out, MCP: t.mcpState().wire(), Machines: trustedMachines(t.Store.Machines())}, nil)
	case wire.MethodMachinesSet:
		var in wire.TrustedMachines
		if json.Unmarshal(msg.Params, &in) != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "invalid machines"))
			return
		}
		list, err := t.machines(in.Machines)
		if err != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "%s", err.Error()))
			return
		}
		if err := t.setMachines(list, rec.ClientID); err != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInternal, "%s", err.Error()))
			return
		}
		p.ep.Answer(msg, wire.TrustedMachines{Machines: trustedMachines(list)}, nil)
	case wire.MethodMcpSet:
		var setting wire.MCPSetting
		if json.Unmarshal(msg.Params, &setting) != nil {
			p.ep.Answer(msg, nil, wire.Errorf(codeInvalidParams, "invalid MCP setting"))
			return
		}
		// fullAccess, which browsers from before the two levels send, is not read: steering
		// decides.
		in := MCPSetting{Enabled: setting.Enabled, Steer: setting.Steer, Revision: wire.Val(setting.Revision, 0)}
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
			scopes = append(scopes, ScopeSteer, ScopeTerminal)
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
