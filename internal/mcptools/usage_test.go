package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// usageStub is a backend with three machines and canned limits. The seat key on each answer
// must never reach the tool's result.
type usageStub struct {
	access Access
	dials  atomic.Int32
	asked  atomic.Int32
}

func (b *usageStub) Caller(*mcp.CallToolRequest) (Caller, error)    { return struct{}{}, nil }
func (b *usageStub) Access(context.Context, Caller) (Access, error) { return b.access, nil }
func (b *usageStub) Hosts(context.Context, Caller) ([]Host, error) {
	return []Host{
		{ID: "m1", Name: "box", Online: true},
		{ID: "m2", Name: "studio", Online: true},
		{ID: "m3", Name: "laptop", Online: false},
	}, nil
}
func (b *usageStub) Dial(_ context.Context, _ Caller, h Host) (Conn, string, error) {
	b.dials.Add(1)
	if !h.Online {
		return nil, AccessOffline, nil
	}
	return usageConn{b, h.ID}, AccessGranted, nil
}
func (b *usageStub) KeyID(Caller) (string, error)                         { return "k", nil }
func (b *usageStub) Identity(Caller) WhoAmI                               { return WhoAmI{} }
func (b *usageStub) GitHubGet(context.Context, Caller, string, any) error { return nil }
func (b *usageStub) GroupsList(context.Context, Caller) (wire.GroupsListResult, error) {
	return wire.GroupsListResult{}, nil
}
func (b *usageStub) GroupCreate(context.Context, Caller, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, nil
}
func (b *usageStub) GroupRename(context.Context, Caller, string, string, string) (wire.ActivityGroup, error) {
	return wire.ActivityGroup{}, nil
}
func (b *usageStub) GroupMember(context.Context, Caller, string, string, string) error { return nil }

type usageConn struct {
	b    *usageStub
	host string
}

func (c usageConn) Close() {}

func (c usageConn) Call(_ context.Context, method string, params, result any) error {
	switch method {
	case wire.MethodHostInfo:
		info := result.(*wire.HostInfoResult)
		hello := wire.HostHelloParams{}
		switch c.host {
		case "m1":
			hello.Claude = &wire.ToolVersion{Version: "2", Profiles: []string{"work"}}
			hello.Codex = &wire.ToolVersion{Version: "1"}
		case "m2":
			hello.Claude = &wire.ToolVersion{Version: "2"}
		}
		info.Host = &hello
		return nil
	case wire.MethodUsageRead:
		c.b.asked.Add(1)
		p := params.(wire.HarnessParams)
		out := result.(*wire.UsageReadResult)
		out.AccountKey = wire.Ptr("user@example.com")
		out.FetchedAt = "2026-12-01T00:00:00Z"
		profile := wire.Val(p.Profile, "")
		switch string(p.Harness) + "/" + profile {
		case "claude/":
			out.Plan = wire.Ptr("max")
			out.Limits = []wire.CatalogLimit{{
				ID: "five_hour", Label: "Session", UsedPercent: 42.5, ResetsAt: wire.Ptr("2026-12-02T10:00:00Z"),
			}, {
				ID: "gemini-week", Label: "Five hours", Group: wire.Ptr("Gemini"), UsedPercent: 7,
			}}
		case "claude/work":
			out.Plan = wire.Ptr("pro")
			out.Limits = []wire.CatalogLimit{{ID: "five_hour", Label: "Session", UsedPercent: 1}}
		case "codex/":
			out.Reason = wire.Ptr("unsupported")
		default:
			return &wire.Error{Code: wire.CodeNotFound, Message: "no such harness on this machine"}
		}
		return nil
	}
	return errUnsupported
}

func (b *usageStub) read(in UsageInput) (UsageReport, error) {
	_, out, err := New(b, "https://outpost.test", "", "").usageRead(context.Background(), &mcp.CallToolRequest{}, in)
	return out, err
}

func TestUsageReadRefusesWhileTheSwitchIsOff(t *testing.T) {
	b := &usageStub{access: Access{Enabled: true, Steer: true}}
	s := New(b, "https://outpost.test", "", "")
	_, _, err := s.usageRead(context.Background(), &mcp.CallToolRequest{}, UsageInput{})
	if !errors.Is(err, ErrUsageOff) || !strings.Contains(err.Error(), "Usage in MCP is not turned on") {
		t.Fatalf("switch off: %v", err)
	}
	if linked := s.withLink(err).Error(); !strings.Contains(linked, "Usage in MCP is not turned on") || !strings.HasSuffix(linked, "/preferences#labs") {
		t.Fatalf("link: %s", linked)
	}
	if b.dials.Load() != 0 {
		t.Fatal("a refused call dialled a machine")
	}
	b.access = Access{}
	if _, _, err := s.usageRead(context.Background(), &mcp.CallToolRequest{}, UsageInput{}); !errors.Is(err, ErrMCPOff) {
		t.Fatalf("MCP off: %v", err)
	}
}

func TestUsageReadArguments(t *testing.T) {
	b := &usageStub{access: Access{Enabled: true, MCPUsage: true}}
	s := New(b, "", "", "")
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	if _, _, err := s.usageRead(ctx, req, UsageInput{Harness: "gemini"}); err == nil || !strings.Contains(err.Error(), "harness is claude") {
		t.Fatalf("bad harness: %v", err)
	}
	if _, _, err := s.usageRead(ctx, req, UsageInput{Profile: "work"}); err == nil || err.Error() != "pass harness with profile" {
		t.Fatalf("profile alone: %v", err)
	}
	if _, _, err := s.usageRead(ctx, req, UsageInput{Machine: "nope"}); err == nil || !strings.Contains(err.Error(), "no machine") {
		t.Fatalf("unknown machine: %v", err)
	}
	if b.dials.Load() != 0 {
		t.Fatal("a bad argument dialled a machine")
	}
	// View is enough: steering is not required.
	out, err := b.read(UsageInput{Machine: "Box", Harness: "claude", Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Usage) != 1 || out.Usage[0].Profile != "work" || out.Usage[0].Plan != "pro" || out.Usage[0].Machine != "box" {
		t.Fatalf("one profile: %+v", out.Usage)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "example.com") || strings.Contains(string(raw), "accountKey") || strings.Contains(string(raw), "five_hour") {
		t.Fatalf("the answer carries a seat or a window id: %s", raw)
	}
}

func TestUsageOfDropsTheAccountAndNamesWindows(t *testing.T) {
	row := usageOf(relayHost{ID: "m1", Name: "box"}, "claude", "", wire.UsageReadResult{
		AccountKey: wire.Ptr("user@example.com"),
		Plan:       wire.Ptr("max"),
		FetchedAt:  "2026-12-01T00:00:00Z",
		Limits: []wire.CatalogLimit{
			{ID: "five_hour", Label: "Session", UsedPercent: 42.5, ResetsAt: wire.Ptr("2026-12-02T10:00:00Z")},
			{ID: "gemini-week", Label: "Five hours", Group: wire.Ptr("Gemini"), UsedPercent: 7},
			{ID: "bare", UsedPercent: 3},
		},
	})
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"machine":"box","machineId":"m1","harness":"claude","plan":"max","limits":[{"name":"Session","usedPercent":42.5,"resetsAt":"2026-12-02T10:00:00Z"},{"name":"Five hours","group":"Gemini","usedPercent":7},{"name":"bare","usedPercent":3}],"fetchedAt":"2026-12-01T00:00:00Z"}`
	if string(raw) != want {
		t.Fatalf("row: %s", raw)
	}
	empty := usageOf(relayHost{ID: "m1", Name: "box"}, "codex", "", wire.UsageReadResult{AccountKey: wire.Ptr("user@example.com"), FetchedAt: "2026-12-01T00:00:00Z"})
	raw, _ = json.Marshal(empty)
	if string(raw) != `{"machine":"box","machineId":"m1","harness":"codex","fetchedAt":"2026-12-01T00:00:00Z","reason":"unsupported"}` || strings.Contains(string(raw), "example.com") {
		t.Fatalf("empty: %s", raw)
	}
	failed := usageCallReason(&wire.Error{Code: 404, Message: "no such harness on this machine"})
	if failed != "no such harness on this machine" {
		t.Fatal(failed)
	}
	if usageCallReason(context.DeadlineExceeded) != "could not be read in time" {
		t.Fatal("deadline")
	}
}

func TestUsageReadAsksOnlineMachinesAndTheProfilesTheyAdvertise(t *testing.T) {
	b := &usageStub{access: Access{Enabled: true, MCPUsage: true}}
	out, err := b.read(UsageInput{})
	if err != nil {
		t.Fatal(err)
	}
	// laptop is offline, so it is not asked. box has claude (default and work) and codex; studio has claude.
	want := []string{"box/claude/", "box/claude/work", "box/codex/", "studio/claude/"}
	var got []string
	for _, row := range out.Usage {
		got = append(got, row.Machine+"/"+row.Harness+"/"+row.Profile)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("rows: %v", got)
	}
	if out.Usage[2].Reason != "unsupported" || len(out.Usage[2].Limits) != 0 {
		t.Fatalf("codex: %+v", out.Usage[2])
	}
	if b.dials.Load() != 2 {
		t.Fatalf("dials: %d", b.dials.Load())
	}
	b.dials.Store(0)
	b.asked.Store(0)
	out, err = b.read(UsageInput{Harness: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	// Named, and not advertised: still asked, and the machine says it has no such agent.
	if len(out.Usage) != 2 || out.Usage[0].Reason != "no such harness on this machine" || out.Usage[1].Harness != "pi" {
		t.Fatalf("pi: %+v", out.Usage)
	}
	one, err := b.read(UsageInput{Machine: "laptop"})
	if err != nil || len(one.Usage) != 1 || one.Usage[0].Reason != "offline" || one.Usage[0].MachineID != "m3" {
		t.Fatalf("offline: %+v %v", one.Usage, err)
	}
}
