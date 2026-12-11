package mcptools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Groups on Activity (docs/contract.md, section 10b): named sets of sessions, kept by the
// server for the account, that can span machines. Group names are the person's words: no answer
// here that is a refusal repeats one.

// GroupError is the server refusing a groups call. Status is its HTTP status, which a machine's
// socket carries as the JSON-RPC code: 404 (the switch is off, or no such group or machine), 409
// (a stale revision; Current is the group as it is) or 422 (a bad name, or past the limits).
type GroupError struct {
	Status  int
	Message string
	Current *wire.ActivityGroup
}

func (e *GroupError) Error() string { return e.Message }

// ErrGroupsOff is every group tool's answer while the account's Labs switch is off.
var ErrGroupsOff = Linked(AnchorLabs, errors.New(`Groups are off for this account; turn on "Groups on Activity" under Preferences → Labs.`))

func groupStatus(err error, status int) bool {
	var ge *GroupError
	return errors.As(err, &ge) && ge.Status == status
}

// groupRefused puts a write's refusal in plain words. A 404 is the switch, or what notFound
// says once a listing shows the switch is on.
func (s *Tools) groupRefused(ctx context.Context, u Caller, err error, notFound string) error {
	var ge *GroupError
	if !errors.As(err, &ge) {
		return err
	}
	switch ge.Status {
	case http.StatusNotFound:
		if _, lerr := s.b.GroupsList(ctx, u); groupStatus(lerr, http.StatusNotFound) {
			return ErrGroupsOff
		}
		return errors.New(notFound)
	case http.StatusConflict:
		return errors.New("the group changed while this was being done, so nothing was changed; groups_list shows it as it is now")
	}
	return err
}

// GroupsListResult is groups_list's answer.
type GroupsListResult struct {
	Groups []GroupRow `json:"groups"`
}

// GroupRow is one group and the sessions in it.
type GroupRow struct {
	ID       string           `json:"id" jsonschema:"pass as group_rename's id or session_group's group"`
	Name     string           `json:"name"`
	Sessions []GroupedSession `json:"sessions" jsonschema:"the sessions in the group, on any machine; one that no machine lists any more was deleted"`
}

// GroupedSession is a session in a group.
type GroupedSession struct {
	Machine   string `json:"machine,omitempty"`
	MachineID string `json:"machineId"`
	SessionID string `json:"sessionId"`
}

// Group is a group as group_create and group_rename answer.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Tools) groupsList(ctx context.Context, req *mcp.CallToolRequest, _ any) (*mcp.CallToolResult, GroupsListResult, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, GroupsListResult{}, err
	}
	if _, err := s.Gate(ctx, u, false); err != nil {
		return nil, GroupsListResult{}, err
	}
	l, err := s.b.GroupsList(ctx, u)
	if groupStatus(err, http.StatusNotFound) {
		return nil, GroupsListResult{}, ErrGroupsOff
	}
	if err != nil {
		return nil, GroupsListResult{}, err
	}
	names := map[string]string{}
	if hosts, err := s.hosts(ctx, u); err == nil {
		for _, h := range hosts {
			names[h.ID] = h.Name
		}
	}
	out := GroupsListResult{Groups: make([]GroupRow, len(l.Groups))}
	at := map[string]int{}
	for i, g := range l.Groups {
		out.Groups[i] = GroupRow{ID: g.ID, Name: g.Name, Sessions: []GroupedSession{}}
		at[g.ID] = i
	}
	for _, m := range l.Members {
		if i, ok := at[m.GroupID]; ok {
			out.Groups[i].Sessions = append(out.Groups[i].Sessions, GroupedSession{Machine: names[m.HostID], MachineID: m.HostID, SessionID: m.SessionID})
		}
	}
	return nil, out, nil
}

// GroupCreateInput is group_create's request.
type GroupCreateInput struct {
	Name string `json:"name" jsonschema:"1 to 64 characters on one line"`
}

func (s *Tools) groupCreate(ctx context.Context, req *mcp.CallToolRequest, in GroupCreateInput) (*mcp.CallToolResult, Group, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Group{}, err
	}
	if _, err := s.Gate(ctx, u, true); err != nil {
		return nil, Group{}, err
	}
	// Each call makes a group: the key is only for the server's retry check.
	g, err := s.b.GroupCreate(ctx, u, wire.NewUUID(), in.Name)
	if err != nil {
		return nil, Group{}, s.groupRefused(ctx, u, err, "no such group")
	}
	return nil, Group{ID: g.ID, Name: g.Name}, nil
}

// GroupRenameInput is group_rename's request.
type GroupRenameInput struct {
	ID   string `json:"id" jsonschema:"the group's id from groups_list"`
	Name string `json:"name" jsonschema:"the new name: 1 to 64 characters on one line"`
}

func (s *Tools) groupRename(ctx context.Context, req *mcp.CallToolRequest, in GroupRenameInput) (*mcp.CallToolResult, Group, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, Group{}, err
	}
	in.ID = strings.TrimSpace(in.ID)
	if in.ID == "" {
		return nil, Group{}, errors.New("pass the group's id from groups_list")
	}
	if _, err := s.Gate(ctx, u, true); err != nil {
		return nil, Group{}, err
	}
	l, err := s.b.GroupsList(ctx, u)
	if groupStatus(err, http.StatusNotFound) {
		return nil, Group{}, ErrGroupsOff
	}
	if err != nil {
		return nil, Group{}, err
	}
	revision := ""
	for _, g := range l.Groups {
		if g.ID == in.ID {
			revision = g.Revision
		}
	}
	if revision == "" {
		return nil, Group{}, errors.New("no such group; groups_list shows them")
	}
	g, err := s.b.GroupRename(ctx, u, in.ID, in.Name, revision)
	if err != nil {
		return nil, Group{}, s.groupRefused(ctx, u, err, "no such group; groups_list shows them")
	}
	return nil, Group{ID: g.ID, Name: g.Name}, nil
}

// SessionGroupInput is session_group's request.
type SessionGroupInput struct {
	Machine string `json:"machine" jsonschema:"the machine id (or name) the session is on"`
	Session string `json:"session" jsonschema:"the session id"`
	Group   string `json:"group,omitempty" jsonschema:"the group's id from groups_list; empty takes the session out of its group"`
}

// SessionGrouped is session_group's answer.
type SessionGrouped struct {
	MachineID string `json:"machineId"`
	SessionID string `json:"sessionId"`
	Group     string `json:"group,omitempty" jsonschema:"the group the session is now in; absent when it is in none"`
}

func (s *Tools) sessionGroup(ctx context.Context, req *mcp.CallToolRequest, in SessionGroupInput) (*mcp.CallToolResult, SessionGrouped, error) {
	u, err := s.b.Caller(req)
	if err != nil {
		return nil, SessionGrouped{}, err
	}
	in.Machine, in.Session, in.Group = strings.TrimSpace(in.Machine), strings.TrimSpace(in.Session), strings.TrimSpace(in.Group)
	if in.Machine == "" || in.Session == "" {
		return nil, SessionGrouped{}, errors.New("pass the machine and the session id, both from sessions_list")
	}
	ctx, cancel := context.WithTimeout(ctx, perHost)
	defer cancel()
	if _, err := s.Gate(ctx, u, true); err != nil {
		return nil, SessionGrouped{}, err
	}
	var h relayHost
	if in.Group == "" {
		// Taking a session out needs no look at it: a named agent is never in a group.
		hosts, err := s.hosts(ctx, u)
		if err != nil {
			return nil, SessionGrouped{}, err
		}
		if h, err = pick(hosts, in.Machine); err != nil {
			return nil, SessionGrouped{}, err
		}
	} else {
		// The server cannot tell a named agent's chat from another session, so the session is
		// read from its machine first, and a named agent's is refused.
		c, reached, early, err := s.reachGated(ctx, u, in.Machine)
		if c == nil {
			if err == nil {
				err = fmt.Errorf("%s did not answer (%s), so the session could not be checked; try again when it is online", reached.Name, early.Access)
			}
			return nil, SessionGrouped{}, err
		}
		h = reached
		var res wire.SessionRecent
		err = c.Call(ctx, wire.MethodSessionRecent, wire.SessionRecentParams{SessionID: in.Session, Limit: wire.Ptr(int64(1))}, &res)
		c.Close()
		if err != nil {
			return nil, SessionGrouped{}, err
		}
		if res.Session.Agent != nil {
			return nil, SessionGrouped{}, errors.New("this is a named agent's permanent chat; named agents are not put in groups")
		}
	}
	if err := s.b.GroupMember(ctx, u, h.ID, in.Session, in.Group); err != nil {
		return nil, SessionGrouped{}, s.groupRefused(ctx, u, err, "no such group; groups_list shows them")
	}
	return nil, SessionGrouped{MachineID: h.ID, SessionID: in.Session, Group: in.Group}, nil
}
