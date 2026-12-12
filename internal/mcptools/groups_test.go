package mcptools

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const groupCanary = "CANARY-grp-5c21d8"

// groupsStub is a backend whose server keeps groups in memory, with the switch and the
// account's MCP setting as set, and one machine whose sessions are named agents or not.
type groupsStub struct {
	access  Access
	off     bool
	groups  []wire.ActivityGroup
	members []wire.ActivityGroupMember
	// agents are the sessions on the machine that are named agents' chats.
	agents map[string]bool
	// stale makes the next rename find the group changed.
	stale bool
	dials int
	calls []string
}

func (b *groupsStub) Caller(*mcp.CallToolRequest) (Caller, error)    { return struct{}{}, nil }
func (b *groupsStub) Access(context.Context, Caller) (Access, error) { return b.access, nil }
func (b *groupsStub) Hosts(context.Context, Caller) ([]Host, error) {
	return []Host{{ID: "m1", Name: "box", Online: true}}, nil
}
func (b *groupsStub) Dial(context.Context, Caller, Host) (Conn, string, error) {
	b.dials++
	return groupsConn{b}, AccessGranted, nil
}
func (b *groupsStub) KeyID(Caller) (string, error)                         { return "k", nil }
func (b *groupsStub) Identity(Caller) WhoAmI                               { return WhoAmI{} }
func (b *groupsStub) GitHubGet(context.Context, Caller, string, any) error { return nil }

var errOff = &GroupError{Status: 404, Message: "groups are off for this account"}

func (b *groupsStub) GroupsList(context.Context, Caller) (wire.GroupsListResult, error) {
	b.calls = append(b.calls, "list")
	if b.off {
		return wire.GroupsListResult{}, errOff
	}
	return wire.GroupsListResult{Groups: b.groups, Members: b.members}, nil
}

func (b *groupsStub) GroupCreate(_ context.Context, _ Caller, key, name string) (wire.ActivityGroup, error) {
	b.calls = append(b.calls, "create "+key)
	if b.off {
		return wire.ActivityGroup{}, errOff
	}
	g := wire.ActivityGroup{ID: "grp_new", Name: name, Revision: "rev_1"}
	b.groups = append(b.groups, g)
	return g, nil
}

func (b *groupsStub) GroupRename(_ context.Context, _ Caller, id, name, revision string) (wire.ActivityGroup, error) {
	b.calls = append(b.calls, "rename "+id+" "+revision)
	if b.off {
		return wire.ActivityGroup{}, errOff
	}
	for i, g := range b.groups {
		if g.ID != id {
			continue
		}
		if b.stale || g.Revision != revision {
			cur := g
			cur.Name = groupCanary + " meanwhile"
			return wire.ActivityGroup{}, &GroupError{Status: 409, Message: "the group has changed", Current: &cur}
		}
		b.groups[i].Name, b.groups[i].Revision = name, "rev_next"
		return b.groups[i], nil
	}
	return wire.ActivityGroup{}, &GroupError{Status: 404, Message: "no such group"}
}

func (b *groupsStub) GroupMember(_ context.Context, _ Caller, host, session, group string) error {
	b.calls = append(b.calls, "member "+host+" "+session+" "+group)
	if b.off {
		return errOff
	}
	if group != "" && group != "grp_1" {
		return &GroupError{Status: 404, Message: "no such group"}
	}
	return nil
}

// groupsConn is the machine: session.recent answers whether a session is a named agent's.
type groupsConn struct{ b *groupsStub }

func (c groupsConn) Call(_ context.Context, method string, params any, result any) error {
	if method == wire.MethodCommand {
		c.b.calls = append(c.b.calls, "start")
		return nil
	}
	if method != wire.MethodSessionRecent {
		return errUnsupported
	}
	p := params.(wire.SessionRecentParams)
	if p.SessionID == "ses_gone" {
		return &wire.Error{Code: 404, Message: "session not found"}
	}
	out := result.(*wire.SessionRecent)
	out.Session.ID = p.SessionID
	if c.b.agents[p.SessionID] {
		out.Session.Agent = &wire.SessionAgent{Job: "j"}
	}
	return nil
}

func (groupsConn) Close() {}

func newGroupsStub() *groupsStub {
	return &groupsStub{access: Access{Enabled: true, Steer: true}, agents: map[string]bool{"ses_agent": true},
		groups:  []wire.ActivityGroup{{ID: "grp_1", Name: groupCanary, Revision: "rev_1"}, {ID: "grp_2", Name: "Empty", Revision: "rev_a"}},
		members: []wire.ActivityGroupMember{{GroupID: "grp_1", HostID: "m1", SessionID: "ses_1"}, {GroupID: "grp_1", HostID: "m9", SessionID: "ses_2"}}}
}

func TestGroupsListShowsEachGroupsSessions(t *testing.T) {
	b := newGroupsStub()
	_, out, err := New(b, "", "", "").groupsList(context.Background(), &mcp.CallToolRequest{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Groups) != 2 || out.Groups[0].Name != groupCanary || len(out.Groups[0].Sessions) != 2 || out.Groups[1].Sessions == nil || len(out.Groups[1].Sessions) != 0 {
		t.Fatalf("%+v", out)
	}
	// The machine's name where the account still has it; its id always.
	if s := out.Groups[0].Sessions; s[0] != (GroupedSession{Machine: "box", MachineID: "m1", SessionID: "ses_1"}) || s[1] != (GroupedSession{MachineID: "m9", SessionID: "ses_2"}) {
		t.Fatalf("sessions: %+v", s)
	}
}

// Reading needs Allow MCP; every write needs steering, as session_send does.
func TestGroupToolsUseTheMCPGates(t *testing.T) {
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	b := newGroupsStub()
	s := New(b, "", "", "")
	b.access = Access{}
	if _, _, err := s.groupsList(ctx, req, nil); !errors.Is(err, ErrMCPOff) {
		t.Fatalf("list with MCP off: %v", err)
	}
	b.access = Access{Enabled: true}
	if _, _, err := s.groupsList(ctx, req, nil); err != nil {
		t.Fatalf("list with view: %v", err)
	}
	writes := map[string]func() error{
		"group_create": func() error { _, _, err := s.groupCreate(ctx, req, GroupCreateInput{Name: "x"}); return err },
		"group_rename": func() error {
			_, _, err := s.groupRename(ctx, req, GroupRenameInput{ID: "grp_1", Name: "x"})
			return err
		},
		"session_group": func() error {
			_, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_1", Group: "grp_1"})
			return err
		},
		"session_group out": func() error {
			_, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_1"})
			return err
		},
	}
	b.calls = nil
	for name, write := range writes {
		if err := write(); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s with view only: %v", name, err)
		}
	}
	if len(b.calls) != 0 || b.dials != 0 {
		t.Fatalf("a refused write reached the server or a machine: %v, %d dials", b.calls, b.dials)
	}
	b.access = Access{Enabled: true, Steer: true}
	for name, write := range writes {
		if err := write(); err != nil {
			t.Errorf("%s with steer: %v", name, err)
		}
	}
}

// Each create mints its own request key, so two calls make two groups.
func TestGroupCreateMintsAKeyPerCall(t *testing.T) {
	b := newGroupsStub()
	s := New(b, "", "", "")
	for range 2 {
		if _, g, err := s.groupCreate(context.Background(), &mcp.CallToolRequest{}, GroupCreateInput{Name: "New"}); err != nil || g.ID != "grp_new" {
			t.Fatalf("%+v %v", g, err)
		}
	}
	if len(b.calls) != 2 || b.calls[0] == b.calls[1] || !strings.HasPrefix(b.calls[0], "create ") {
		t.Fatalf("calls: %v", b.calls)
	}
}

// With the account's switch off, every tool says how to turn it on, and links to Labs.
func TestGroupToolsSayWhenTheSwitchIsOff(t *testing.T) {
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	b := newGroupsStub()
	b.off = true
	s := New(b, "https://outpost.test", "", "")
	for name, call := range map[string]func() error{
		"groups_list":  func() error { _, _, err := s.groupsList(ctx, req, nil); return err },
		"group_create": func() error { _, _, err := s.groupCreate(ctx, req, GroupCreateInput{Name: "x"}); return err },
		"group_rename": func() error {
			_, _, err := s.groupRename(ctx, req, GroupRenameInput{ID: "grp_1", Name: "x"})
			return err
		},
		"session_group": func() error {
			_, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_1", Group: "grp_1"})
			return err
		},
	} {
		err := call()
		if !errors.Is(err, ErrGroupsOff) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if linked := s.withLink(err).Error(); !strings.Contains(linked, `turn on "Groups on Activity" under Preferences → Labs`) || !strings.HasSuffix(linked, "/preferences#labs") {
			t.Errorf("%s: %s", name, linked)
		}
	}
}

// A named agent's chat is never put in a group: the machine is asked first, and the server is
// not called.
func TestSessionGroupRefusesNamedAgents(t *testing.T) {
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	b := newGroupsStub()
	s := New(b, "", "", "")
	_, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "box", Session: "ses_agent", Group: "grp_1"})
	if err == nil || !strings.Contains(err.Error(), "named agent") {
		t.Fatalf("named agent: %v", err)
	}
	if b.dials != 1 || len(b.calls) != 0 {
		t.Fatalf("dials %d, calls %v", b.dials, b.calls)
	}
	// A session the machine does not have is not put in a group either.
	if _, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_gone", Group: "grp_1"}); err == nil || len(b.calls) != 0 {
		t.Fatalf("unknown session: %v %v", err, b.calls)
	}
	// Another session is, by the machine's id though it was named.
	_, out, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "box", Session: "ses_1", Group: "grp_1"})
	if err != nil || out != (SessionGrouped{MachineID: "m1", SessionID: "ses_1", Group: "grp_1"}) || b.calls[0] != "member m1 ses_1 grp_1" {
		t.Fatalf("%+v %v %v", out, err, b.calls)
	}
	// Taking one out needs no look at the session.
	dials := b.dials
	if _, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_agent"}); err != nil || b.dials != dials || b.calls[1] != "member m1 ses_agent " {
		t.Fatalf("out: %v %d %v", err, b.dials, b.calls)
	}
	// An unknown group, with the switch on, is said so.
	if _, _, err := s.sessionGroup(ctx, req, SessionGroupInput{Machine: "m1", Session: "ses_1", Group: "grp_nope"}); err == nil || !strings.Contains(err.Error(), "no such group") {
		t.Fatalf("unknown group: %v", err)
	}
}

// group_rename finds the revision itself, and a group changed meanwhile is said plainly,
// without repeating any name.
func TestGroupRenameUsesTheCurrentRevision(t *testing.T) {
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	b := newGroupsStub()
	s := New(b, "", "", "")
	_, g, err := s.groupRename(ctx, req, GroupRenameInput{ID: "grp_2", Name: "Renamed"})
	if err != nil || g != (Group{ID: "grp_2", Name: "Renamed"}) || b.calls[1] != "rename grp_2 rev_a" {
		t.Fatalf("%+v %v %v", g, err, b.calls)
	}
	b.stale = true
	_, _, err = s.groupRename(ctx, req, GroupRenameInput{ID: "grp_1", Name: "Again"})
	if err == nil || !strings.Contains(err.Error(), "changed") || strings.Contains(err.Error(), groupCanary) {
		t.Fatalf("conflict: %v", err)
	}
	if _, _, err := s.groupRename(ctx, req, GroupRenameInput{ID: "grp_nope", Name: "x"}); err == nil || !strings.Contains(err.Error(), "no such group") {
		t.Fatalf("unknown: %v", err)
	}
}

// A session started from another session joins its group; group names one, or none.
func TestSessionStartJoinsAGroup(t *testing.T) {
	ctx, req := context.Background(), &mcp.CallToolRequest{}
	start := func(s *Tools, b *groupsStub, group string) (SessionRead, error) {
		b.calls = nil
		_, out, err := s.sessionStart(ctx, req, SessionStartInput{Machine: "box", Agent: "claude", Folder: "/work", Prompt: "go", Group: group})
		return out, err
	}
	joined := func(b *groupsStub) string {
		for _, c := range b.calls {
			if strings.HasPrefix(c, "member m1 ses_mcp-") {
				return c[strings.LastIndex(c, " ")+1:]
			}
		}
		return ""
	}

	b := newGroupsStub()
	s := New(b, "", "", "")
	s.LocalTarget = func() (string, string, bool) { return "m1", "ses_1", true }
	if _, err := start(s, b, ""); err != nil || joined(b) != "grp_1" {
		t.Fatalf("from a grouped session: %v %v", err, b.calls)
	}
	if _, err := start(s, b, "none"); err != nil || joined(b) != "" || slices.Contains(b.calls, "list") {
		t.Fatalf("none: %v %v", err, b.calls)
	}
	if _, err := start(New(b, "", "", ""), b, "grp_1"); err != nil || joined(b) != "grp_1" {
		t.Fatalf("named: %v %v", err, b.calls)
	}
	// A named group that does not exist stops the start before anything runs.
	if _, err := start(s, b, "grp_missing"); err == nil || slices.Contains(b.calls, "start") {
		t.Fatalf("missing group: %v %v", err, b.calls)
	}
	// The member call failing still starts the session, and says so.
	if out, err := start(s, b, "grp_2"); err != nil || !slices.Contains(b.calls, "start") || !strings.Contains(out.Error, "session_group") {
		t.Fatalf("member refused: %v %+v %v", err, out, b.calls)
	}

	// From a session in no group, or the hosted service (no caller), no group.
	s.LocalTarget = func() (string, string, bool) { return "m1", "ses_loose", true }
	if _, err := start(s, b, ""); err != nil || joined(b) != "" {
		t.Fatalf("ungrouped caller: %v %v", err, b.calls)
	}
	hosted := New(b, "", "", "")
	if _, err := start(hosted, b, ""); err != nil || joined(b) != "" || slices.Contains(b.calls, "list") {
		t.Fatalf("hosted: %v %v", err, b.calls)
	}
	// Groups off: a start from a session goes on without one; naming a group says they are off.
	b.off = true
	if _, err := start(s, b, ""); err != nil || !slices.Contains(b.calls, "start") {
		t.Fatalf("off, from a session: %v %v", err, b.calls)
	}
	if _, err := start(hosted, b, "grp_1"); !errors.Is(err, ErrGroupsOff) {
		t.Fatalf("off, named: %v", err)
	}
}
