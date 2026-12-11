package mcptools

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// ErrUsageOff is usage_read's answer while the account's Labs switch is off.
var ErrUsageOff = Linked(AnchorLabs, errors.New("Usage in MCP is not turned on"))

// usageHarnesses is the order a machine is asked when the caller names no agent.
var usageHarnesses = []string{"claude", "codex", "antigravity", "grok", "opencode", "pi"}

// usageBudget bounds one machine's readings. A reading starts that agent's CLI, which the
// catalog allows 45s, and the windows for one machine are asked together.
const usageBudget = 60 * time.Second

// UsageInput is usage_read's request.
type UsageInput struct {
	Machine string `json:"machine,omitempty" jsonschema:"a machine id or name from machines_list; empty asks every online machine"`
	Harness string `json:"harness,omitempty" jsonschema:"claude, codex, antigravity, grok, opencode or pi; empty asks every agent on the machine"`
	Profile string `json:"profile,omitempty" jsonschema:"a subscription profile from machines_list; empty asks the default sign-in and every extra profile. Pass harness too"`
}

// UsageReport is usage_read's answer.
type UsageReport struct {
	Usage []UsageRow `json:"usage" jsonschema:"one row per machine, coding agent and profile that was asked"`
}

// UsageRow is one machine's limits for one agent and one sign-in.
type UsageRow struct {
	Machine   string        `json:"machine"`
	MachineID string        `json:"machineId"`
	Harness   string        `json:"harness,omitempty"`
	Profile   string        `json:"profile,omitempty" jsonschema:"named sign-in; absent for the default"`
	Plan      string        `json:"plan,omitempty"`
	Limits    []UsageWindow `json:"limits,omitempty"`
	FetchedAt string        `json:"fetchedAt,omitempty" jsonschema:"when the machine read these limits, RFC3339"`
	Reason    string        `json:"reason,omitempty" jsonschema:"why there are no limits"`
}

// UsageWindow is one limit window. Name is the window's own label.
type UsageWindow struct {
	Name        string  `json:"name" jsonschema:"the limit window"`
	Group       string  `json:"group,omitempty" jsonschema:"model pool sharing this window, when the subscription has more than one"`
	UsedPercent float64 `json:"usedPercent" jsonschema:"0 to 100"`
	ResetsAt    string  `json:"resetsAt,omitempty" jsonschema:"when this window resets, RFC3339"`
}

type usageTarget struct {
	harness string
	profile string
}

func (s *Tools) usageRead(ctx context.Context, req *mcp.CallToolRequest, in UsageInput) (*mcp.CallToolResult, UsageReport, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, UsageReport{}, err
	}
	a, err := s.Gate(ctx, u, false)
	if err != nil {
		return nil, UsageReport{}, err
	}
	if !a.MCPUsage {
		return nil, UsageReport{}, ErrUsageOff
	}
	in.Machine, in.Harness, in.Profile = strings.TrimSpace(in.Machine), strings.TrimSpace(in.Harness), strings.TrimSpace(in.Profile)
	if in.Profile != "" && in.Harness == "" {
		return nil, UsageReport{}, errors.New("pass harness with profile")
	}
	if in.Harness != "" && !knownUsageHarness(in.Harness) {
		return nil, UsageReport{}, errors.New("harness is claude, codex, antigravity, grok, opencode or pi")
	}
	hosts, err := s.hosts(ctx, u)
	if err != nil {
		return nil, UsageReport{}, err
	}
	if in.Machine != "" {
		h, err := pick(hosts, in.Machine)
		if err != nil {
			return nil, UsageReport{}, err
		}
		hosts = []relayHost{h}
	} else {
		online := make([]relayHost, 0, len(hosts))
		for _, h := range hosts {
			if h.Online {
				online = append(online, h)
			}
		}
		hosts = online
	}
	parts := each(hosts, func(h relayHost) []UsageRow {
		ctx, cancel := context.WithTimeout(ctx, usageBudget)
		defer cancel()
		return s.usageOn(ctx, u, h, in.Harness, in.Profile)
	})
	rows := []UsageRow{}
	for _, part := range parts {
		rows = append(rows, part...)
	}
	return nil, UsageReport{Usage: rows}, nil
}

func knownUsageHarness(name string) bool {
	for _, h := range usageHarnesses {
		if h == name {
			return true
		}
	}
	return false
}

// usageOn asks one machine. A machine that does not answer is one row saying why.
func (s *Tools) usageOn(ctx context.Context, u Caller, h relayHost, harness, profile string) []UsageRow {
	c, access, err := s.dial(ctx, u, h)
	if c == nil {
		return []UsageRow{{Machine: h.Name, MachineID: h.ID, Reason: usageUnasked(access, err)}}
	}
	defer c.Close()
	var info wire.HostInfoResult
	if err := c.Call(ctx, wire.MethodHostInfo, nil, &info); err != nil {
		return []UsageRow{{Machine: h.Name, MachineID: h.ID, Reason: usageCallReason(err)}}
	}
	targets, why := usageTargets(info.Host, harness, profile)
	if why != "" {
		return []UsageRow{{Machine: h.Name, MachineID: h.ID, Reason: why}}
	}
	rows := make([]UsageRow, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() {
			rows[i] = readOneUsage(ctx, c, h, t)
		})
	}
	wg.Wait()
	return rows
}

// usageTargets is what to ask. A named profile is that sign-in alone; otherwise the default
// and every extra profile the machine advertises. With no harness, only agents it reports.
func usageTargets(host *wire.HostHelloParams, harness, profile string) ([]usageTarget, string) {
	if harness != "" {
		if profile != "" {
			return []usageTarget{{harness, profile}}, ""
		}
		return profilesOf(harnessTools(host)[harness], harness), ""
	}
	tools := harnessTools(host)
	var out []usageTarget
	for _, name := range usageHarnesses {
		tool := tools[name]
		if tool == nil || tool.Version == "" {
			continue
		}
		out = append(out, profilesOf(tool, name)...)
	}
	if len(out) == 0 {
		return nil, "no coding agent on this machine"
	}
	return out, ""
}

func profilesOf(tool *wire.ToolVersion, harness string) []usageTarget {
	out := []usageTarget{{harness, ""}}
	if tool == nil {
		return out
	}
	seen := map[string]bool{"": true}
	for _, p := range tool.Profiles {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, usageTarget{harness, p})
	}
	return out
}

func readOneUsage(ctx context.Context, c Conn, h relayHost, t usageTarget) UsageRow {
	p := wire.HarnessParams{Harness: wire.Harness(t.harness)}
	if t.profile != "" {
		p.Profile = wire.Ptr(t.profile)
	}
	var res wire.UsageReadResult
	if err := c.Call(ctx, wire.MethodUsageRead, p, &res); err != nil {
		return UsageRow{Machine: h.Name, MachineID: h.ID, Harness: t.harness, Profile: t.profile, Reason: usageCallReason(err)}
	}
	return usageOf(h, t.harness, t.profile, res)
}

// usageOf is one row. The provider seat (accountKey) stays out: it can identify an account.
func usageOf(h relayHost, harness, profile string, res wire.UsageReadResult) UsageRow {
	row := UsageRow{Machine: h.Name, MachineID: h.ID, Harness: harness, Profile: profile,
		Plan: wire.Val(res.Plan, ""), FetchedAt: res.FetchedAt}
	for _, l := range res.Limits {
		name := l.Label
		if name == "" {
			name = l.ID
		}
		row.Limits = append(row.Limits, UsageWindow{Name: name, Group: wire.Val(l.Group, ""), UsedPercent: l.UsedPercent, ResetsAt: wire.Val(l.ResetsAt, "")})
	}
	if len(row.Limits) == 0 {
		row.Reason = wire.Val(res.Reason, "")
		if row.Reason == "" {
			row.Reason = "unsupported"
		}
	}
	return row
}

func usageUnasked(access string, err error) string {
	if err != nil {
		return err.Error()
	}
	if access == AccessOffline {
		return "offline"
	}
	if access == "" {
		return "could not be asked"
	}
	return access
}

func usageCallReason(err error) string {
	var rpcErr *wire.Error
	if errors.As(err, &rpcErr) && rpcErr.Message != "" {
		return rpcErr.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "could not be read in time"
	}
	return "could not be read"
}
