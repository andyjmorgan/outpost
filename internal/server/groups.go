package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The groups API (docs/contract.md, section 10b). The account's own app reaches it, and Outpost
// MCP at the level the account allows, only while the Labs switch is on. Nothing here logs a name, puts one in a URL or a metric, or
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

func (s *Server) groupsOn(r *http.Request, owner string) bool {
	return s.featureFor(r.Context(), owner, FeatureActivityGroups)
}

// groupCaller is the owner of a request to the groups API, or false once it has been answered.
// The account's own app may read and write. A token another client was issued (the MCP service
// forwards the person's) is taken only while the account allows Outpost MCP, and may write only
// while it also allows steering, as on the machines. Anything else is 401; while the switch
// is off, 404.
func (s *Server) groupCaller(w http.ResponseWriter, r *http.Request, write bool) (string, GroupStore, bool) {
	owner, app, ok := s.relayCaller(w, r)
	if !ok {
		return "", nil, false
	}
	if !app {
		saved, err := s.savedPreferences(r.Context(), owner)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return "", nil, false
		}
		if saved["mcp"] != true {
			http.Error(w, "Outpost MCP is off for this account", http.StatusForbidden)
			return "", nil, false
		}
		if write && saved["mcpSteer"] != true {
			http.Error(w, "Outpost MCP may only read for this account", http.StatusForbidden)
			return "", nil, false
		}
	}
	store, isStore := s.Devices.(GroupStore)
	if !isStore || !s.groupsOn(r, owner) {
		http.NotFound(w, r)
		return "", nil, false
	}
	return owner, store, true
}

// groupFailed answers a store error without saying anything about the group.
func (s *Server) groupFailed(w http.ResponseWriter, err error) {
	var stale *staleGroup
	switch {
	case errors.As(err, &stale):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(stale.Current)
	case errors.Is(err, errGroupNotFound):
		http.Error(w, "no such group", http.StatusNotFound)
	case errors.Is(err, errGroupLimit):
		http.Error(w, "too many groups or members", http.StatusUnprocessableEntity)
	case errors.Is(err, errAccountDeleted):
		http.Error(w, "account deleted", http.StatusUnauthorized)
	default:
		// The error is the store's and names no group.
		s.logf("groups: storage error: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
	}
}

func readGroupBody(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil || json.Unmarshal(raw, v) != nil {
		http.Error(w, "the body must be a JSON object", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	owner, store, ok := s.groupCaller(w, r, false)
	if !ok {
		return
	}
	gs, ms, err := store.Groups(r.Context(), owner)
	if err != nil {
		s.groupFailed(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"groups": gs, "members": ms})
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	owner, store, ok := s.groupCaller(w, r, true)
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
	name, valid := groupName(body.Name)
	if !valid || !opaqueID.MatchString(body.RequestKey) {
		http.Error(w, "a group needs a requestKey and a name of 1 to 64 characters on one line", http.StatusUnprocessableEntity)
		return
	}
	now := time.Now().UTC()
	g, created, err := store.CreateGroup(r.Context(), owner, body.RequestKey, Group{
		ID: "grp_" + randomHex(16), Name: name, Revision: "rev_" + randomHex(16), CreatedAt: now, UpdatedAt: now})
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
	owner, store, ok := s.groupCaller(w, r, true)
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
	id := r.PathValue("id")
	name, valid := groupName(body.Name)
	if !groupIDForm.MatchString(id) {
		http.Error(w, "no such group", http.StatusNotFound)
		return
	}
	if !valid || body.Revision == "" {
		http.Error(w, "a rename needs the revision and a name of 1 to 64 characters on one line", http.StatusUnprocessableEntity)
		return
	}
	g, err := store.RenameGroup(r.Context(), owner, id, body.Revision, name, "rev_"+randomHex(16), time.Now().UTC())
	if err != nil {
		s.groupFailed(w, err)
		return
	}
	writeJSON(w, g)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	owner, store, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Revision string `json:"revision"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if !groupIDForm.MatchString(id) {
		http.Error(w, "no such group", http.StatusNotFound)
		return
	}
	if err := store.DeleteGroup(r.Context(), owner, id, body.Revision); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setGroupMember(w http.ResponseWriter, r *http.Request) {
	owner, store, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	var body struct {
		GroupID string `json:"groupId"`
	}
	if !readGroupBody(w, r, &body) {
		return
	}
	host, session := r.PathValue("host"), r.PathValue("session")
	if !opaqueID.MatchString(host) || !opaqueID.MatchString(session) || !groupIDForm.MatchString(body.GroupID) {
		http.Error(w, "no such machine, session or group", http.StatusNotFound)
		return
	}
	if err := store.SetGroupMember(r.Context(), owner, GroupMember{GroupID: body.GroupID, HostID: host, SessionID: session}); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeGroupMember(w http.ResponseWriter, r *http.Request) {
	owner, store, ok := s.groupCaller(w, r, true)
	if !ok {
		return
	}
	host, session := r.PathValue("host"), r.PathValue("session")
	if !opaqueID.MatchString(host) || !opaqueID.MatchString(session) {
		http.Error(w, "no such machine or session", http.StatusNotFound)
		return
	}
	if err := store.RemoveGroupMember(r.Context(), owner, host, session); err != nil {
		s.groupFailed(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
