package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// The groups API (docs/contract.md, section 10b). The account's own app reaches it, and Outpost
// MCP at the level the account allows. Nothing here logs a name, puts one in a URL or a metric, or
// answers anyone but the group's owner.

var (
	opaqueID    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	groupIDForm = regexp.MustCompile(`^grp_[0-9a-f]{32}$`)
)

// groupName trims a name and says whether it is one: 1 to 64 characters on one line, with no
// control characters.
func groupName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(name)
	if n == 0 || n > 64 || !utf8.ValidString(name) {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return "", false
		}
	}
	return name, true
}

// errGroupsOff is every groups call when this process keeps no groups.
var errGroupsOff = errors.New("groups are off for this account")

// groupInvalid is a request the groups API refuses as it stands (422), or a group, machine or
// session it cannot know by the form of its id (404). Its text never echoes a name.
type groupInvalid struct {
	status int
	msg    string
}

func (e *groupInvalid) Error() string { return e.msg }

var (
	errGroupCreate = &groupInvalid{http.StatusUnprocessableEntity, "a group needs a requestKey and a name of 1 to 64 characters on one line"}
	errGroupRename = &groupInvalid{http.StatusUnprocessableEntity, "a rename needs the revision and a name of 1 to 64 characters on one line"}
	errNoGroup     = &groupInvalid{http.StatusNotFound, "no such group"}
	errNoMember    = &groupInvalid{http.StatusNotFound, "no such machine, session or group"}
	errGroupOrder  = &groupInvalid{http.StatusUnprocessableEntity, "an order is a list of group ids, each once"}
)

// setGroupOrderFor puts the account's groups in the order of ids. Ids of groups deleted
// meanwhile are ignored; groups the list leaves out go first, as they were.
func (s *Server) setGroupOrderFor(ctx context.Context, owner string, ids []string) error {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return err
	}
	if len(ids) > maxGroups {
		return errGroupOrder
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !groupIDForm.MatchString(id) || seen[id] {
			return errGroupOrder
		}
		seen[id] = true
	}
	return s.changedGroups(owner, store.SetGroupOrder(ctx, owner, ids))
}

func (s *Server) setGroupFoldedFor(ctx context.Context, owner, id string, folded *bool) error {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return err
	}
	if !groupIDForm.MatchString(id) {
		return errNoGroup
	}
	return s.changedGroups(owner, store.SetGroupFolded(ctx, owner, id, folded))
}

// groups is the account's group store, or errGroupsOff when this process keeps none. The HTTP
// API and a machine's socket (groups.*) both go through it and the calls below, so the two keep
// the same rules.
func (s *Server) groups(ctx context.Context, owner string) (GroupStore, error) {
	store, ok := s.Devices.(GroupStore)
	if !ok {
		return nil, errGroupsOff
	}
	return store, nil
}

func (s *Server) listGroupsFor(ctx context.Context, owner string) ([]Group, []GroupMember, error) {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return nil, nil, err
	}
	return store.Groups(ctx, owner)
}

// createGroupFor makes a group from a request key and a name as given; created says it is new.
func (s *Server) createGroupFor(ctx context.Context, owner, requestKey, rawName string) (Group, bool, error) {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return Group{}, false, err
	}
	name, valid := groupName(rawName)
	if !valid || !opaqueID.MatchString(requestKey) {
		return Group{}, false, errGroupCreate
	}
	now := time.Now().UTC()
	g, created, err := store.CreateGroup(ctx, owner, requestKey, Group{
		ID: "grp_" + randomHex(16), Name: name, Revision: "rev_" + randomHex(16), CreatedAt: now, UpdatedAt: now})
	if created {
		s.changedGroups(owner, err)
	}
	return g, created, err
}

func (s *Server) renameGroupFor(ctx context.Context, owner, id, rawName, revision string) (Group, error) {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return Group{}, err
	}
	name, valid := groupName(rawName)
	if !groupIDForm.MatchString(id) {
		return Group{}, errNoGroup
	}
	if !valid || revision == "" {
		return Group{}, errGroupRename
	}
	g, err := store.RenameGroup(ctx, owner, id, revision, name, "rev_"+randomHex(16), time.Now().UTC())
	return g, s.changedGroups(owner, err)
}

func (s *Server) deleteGroupFor(ctx context.Context, owner, id, revision string) error {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return err
	}
	if !groupIDForm.MatchString(id) {
		return errNoGroup
	}
	return s.changedGroups(owner, store.DeleteGroup(ctx, owner, id, revision))
}

// setGroupMemberFor puts a session in a group, or with groupID "" takes it out of its group.
func (s *Server) setGroupMemberFor(ctx context.Context, owner, host, session, groupID string) error {
	store, err := s.groups(ctx, owner)
	if err != nil {
		return err
	}
	if !opaqueID.MatchString(host) || !opaqueID.MatchString(session) || groupID != "" && !groupIDForm.MatchString(groupID) {
		return errNoMember
	}
	if groupID == "" {
		return s.changedGroups(owner, store.RemoveGroupMember(ctx, owner, host, session))
	}
	return s.changedGroups(owner, store.SetGroupMember(ctx, owner, GroupMember{GroupID: groupID, HostID: host, SessionID: session}))
}

// changedGroups passes err on and, when there is none, has the account's open apps told that
// its groups changed (groupsChanged), whoever changed them: an app, Outpost MCP or a machine.
func (s *Server) changedGroups(owner string, err error) error {
	if err == nil {
		s.groupsChanged(owner)
	}
	return err
}

// groupRefusal is how a groups call failed: an HTTP status (the socket's JSON-RPC code too),
// words that say nothing about the group, and with 409 the group as it now is.
func (s *Server) groupRefusal(err error) (int, string, *Group) {
	var stale *staleGroup
	var invalid *groupInvalid
	switch {
	case errors.As(err, &stale):
		return http.StatusConflict, stale.Error(), &stale.Current
	case errors.As(err, &invalid):
		return invalid.status, invalid.msg, nil
	case errors.Is(err, errGroupsOff):
		return http.StatusNotFound, errGroupsOff.Error(), nil
	case errors.Is(err, errGroupNotFound):
		return http.StatusNotFound, "no such group", nil
	case errors.Is(err, errGroupLimit):
		return http.StatusUnprocessableEntity, "too many groups or members", nil
	case errors.Is(err, errAccountDeleted):
		return http.StatusUnauthorized, "account deleted", nil
	}
	// The error is the store's and names no group.
	s.logf("groups: storage error: %v", err)
	return http.StatusInternalServerError, "storage error", nil
}

// groupCaller is the owner of a request to the groups API, or false once it has been answered.
// The account's own app may read and write. A token another client was issued (the MCP service
// forwards the person's) is taken only while the account allows Outpost MCP, and may write only
// while it also allows steering, as on the machines. Anything else is 401. A process that keeps
// no groups answers 404.
func (s *Server) groupCaller(w http.ResponseWriter, r *http.Request, write bool) (string, bool) {
	owner, app, ok := s.relayCaller(w, r)
	if !ok {
		return "", false
	}
	if !app {
		saved, err := s.savedPreferences(r.Context(), owner)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return "", false
		}
		if saved["mcp"] != true {
			http.Error(w, "Outpost MCP is off for this account", http.StatusForbidden)
			return "", false
		}
		if write && saved["mcpSteer"] != true {
			http.Error(w, "Outpost MCP may only read for this account", http.StatusForbidden)
			return "", false
		}
	}
	if _, err := s.groups(r.Context(), owner); err != nil {
		s.groupFailed(w, err)
		return "", false
	}
	return owner, true
}

// groupFailed answers an error of the calls above without saying anything about the group.
func (s *Server) groupFailed(w http.ResponseWriter, err error) {
	code, msg, current := s.groupRefusal(err)
	if current != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(current)
		return
	}
	http.Error(w, msg, code)
}

func readGroupBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return readGroupBodyUpTo(w, r, v, 4<<10)
}

func readGroupBodyUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || json.Unmarshal(raw, v) != nil {
		http.Error(w, "the body must be a JSON object", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, false)
	if !ok {
		return
	}
	gs, ms, err := s.listGroupsFor(r.Context(), owner)
	if err != nil {
		s.groupFailed(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"groups": gs, "members": ms})
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		RequestKey string `json:"requestKey"`
		Name       string `json:"name"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	g, created, err := s.createGroupFor(r.Context(), owner, body.RequestKey, body.Name)
	if err != nil {
		s.groupFailed(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if created {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(g)
		return
	}
	writeJSON(w, g)
}

func (s *Server) renameGroup(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Name     string `json:"name"`
		Revision string `json:"revision"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	g, err := s.renameGroupFor(r.Context(), owner, r.PathValue("id"), body.Name, body.Revision)
	if err != nil {
		s.groupFailed(w, err)
		return
	}
	writeJSON(w, g)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Revision string `json:"revision"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	if err := s.deleteGroupFor(r.Context(), owner, r.PathValue("id"), body.Revision); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setGroupOrder(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Order []string `json:"order"`
	}
	if !readGroupBodyUpTo(w, r, &body, 32<<10) {
		return
	}
	if body.Order == nil {
		s.groupFailed(w, errGroupOrder)
		return
	}
	if err := s.setGroupOrderFor(r.Context(), owner, body.Order); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setGroupFolded(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	// true or false, or null for the apps' default.
	var body struct {
		Folded *bool `json:"folded"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	if err := s.setGroupFoldedFor(r.Context(), owner, r.PathValue("id"), body.Folded); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setGroupMember(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		GroupID string `json:"groupId"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	if body.GroupID == "" {
		// A PUT names the group; taking a session out is DELETE.
		s.groupFailed(w, errNoMember)
		return
	}
	if err := s.setGroupMemberFor(r.Context(), owner, r.PathValue("host"), r.PathValue("session"), body.GroupID); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeGroupMember(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	if err := s.setGroupMemberFor(r.Context(), owner, r.PathValue("host"), r.PathValue("session"), ""); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// groupsSocket answers a machine's groups.list, groups.create, groups.rename and groups.member:
// the calls above, for the account the machine is enrolled to, for its on-device MCP server.
// It fails with the HTTP API's codes as JSON-RPC errors; 409 carries the current group as data.
func (s *Server) groupsSocket(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result any
	var err error
	bad := false
	switch msg.Method {
	case wire.MethodGroupsList:
		var gs []Group
		var ms []GroupMember
		if gs, ms, err = s.listGroupsFor(ctx, h.owner); err == nil {
			// Folds are the apps' layout, not on the machine wire; the order is kept.
			for i := range gs {
				gs[i].Folded = nil
			}
			result = map[string]any{"groups": gs, "members": ms}
		}
	case wire.MethodGroupsCreate:
		var p wire.GroupsCreateParams
		if bad = json.Unmarshal(msg.Params, &p) != nil; !bad {
			result, _, err = s.createGroupFor(ctx, h.owner, p.RequestKey, p.Name)
		}
	case wire.MethodGroupsRename:
		var p wire.GroupsRenameParams
		if bad = json.Unmarshal(msg.Params, &p) != nil; !bad {
			result, err = s.renameGroupFor(ctx, h.owner, p.ID, p.Name, p.Revision)
		}
	case wire.MethodGroupsMember:
		var p wire.GroupsMemberParams
		if bad = json.Unmarshal(msg.Params, &p) != nil; !bad {
			result = struct{}{}
			err = s.setGroupMemberFor(ctx, h.owner, p.HostID, p.SessionID, wire.Val(p.GroupID, ""))
		}
	}
	switch {
	case bad:
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "bad params")))
	case err != nil:
		code, text, current := s.groupRefusal(err)
		e := wire.Errorf(code, "%s", text)
		if current != nil {
			e.Data = current
		}
		h.reply(wire.NewError(msg.ID, e))
	default:
		res, _ := wire.NewResult(msg.ID, result)
		h.reply(res)
	}
}
