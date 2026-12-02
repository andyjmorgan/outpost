// Package registry is the Claude session registry: the sessions this agent started (claude.spawn)
// or adopted (claude.sessions.import), in <state>/sessions.json, plus read-only views of the
// host's own Claude sessions (~/.claude/sessions/*.json for running CLIs, ~/.claude/projects/
// <slug>/<id>.jsonl transcripts). A port of claude_shim.py's Registry with the same JSON shapes.
package registry

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Limits (as claude_shim.py).
const (
	HostListLimit = 200
	HistoryLimit  = 200
	HistoryMax    = 1000
)

// SessionID is what a Claude session id may look like.
var SessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// Statuses.
const (
	StatusBusy      = "busy"
	StatusIdle      = "idle"
	StatusNotLoaded = "notLoaded"
)

// Record is one session as stored (claude_shim.py's sessions.json record).
type Record struct {
	SessionID      string          `json:"sessionId"`
	Name           *string         `json:"name"`
	Cwd            *string         `json:"cwd"`
	Model          *string         `json:"model"`
	PermissionMode *string         `json:"permissionMode"`
	Owner          json.RawMessage `json:"owner"`
	CreatedAt      string          `json:"createdAt"`
	UpdatedAt      string          `json:"updatedAt"`
	LastOffset     int64           `json:"lastOffset"`
	PID            *int64          `json:"pid"`
	ProcessID      *string         `json:"processId"`
	Imported       bool            `json:"imported,omitempty"`
	// DangerouslySkipPermissions: the last spawn passed --dangerously-skip-permissions.
	DangerouslySkipPermissions bool `json:"dangerouslySkipPermissions,omitempty"`
}

// Registry is the sessions file and the live state of this agent run.
type Registry struct {
	// Path is the sessions file ("" keeps the registry in memory).
	Path string
	// ClaudeHome is the host's Claude directory (~/.claude or $CLAUDE_CONFIG_DIR).
	ClaudeHome string

	mu      sync.Mutex
	records map[string]*Record
	live    map[string]string // sessionId -> process id
	ran     map[string]bool

	// transcripts keeps the history index of the sessions last read, see historyCache.
	transcripts historyCache
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

// Open loads <dir>/sessions.json; when it does not exist yet, the Python shim's registry at
// legacy (if any) is taken over. Unreadable files start empty. Children never outlive the agent
// that started them, so pid and processId are cleared.
func Open(dir, claudeHome, legacy string) *Registry {
	r := &Registry{ClaudeHome: claudeHome, records: map[string]*Record{}, live: map[string]string{}, ran: map[string]bool{}}
	if dir != "" {
		r.Path = filepath.Join(dir, "sessions.json")
	}
	for _, path := range []string{r.Path, legacy} {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var file struct {
			Sessions []*Record `json:"sessions"`
		}
		if json.Unmarshal(data, &file) != nil {
			continue
		}
		for _, rec := range file.Sessions {
			if rec != nil && rec.SessionID != "" {
				rec.PID, rec.ProcessID = nil, nil
				r.records[rec.SessionID] = rec
			}
		}
		break
	}
	return r
}

func (r *Registry) saveLocked() {
	if r.Path == "" {
		return
	}
	sessions := make([]*Record, 0, len(r.records))
	for _, rec := range r.records {
		sessions = append(sessions, rec)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].CreatedAt < sessions[j].CreatedAt })
	data, err := json.MarshalIndent(map[string]any{"version": 1, "sessions": sessions}, "", " ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(r.Path), 0o700) != nil {
		return
	}
	tmp := r.Path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, r.Path)
	}
}

func (r *Registry) statusLocked(id string) string {
	if _, ok := r.live[id]; ok {
		return StatusBusy
	}
	if r.ran[id] {
		return StatusIdle
	}
	return StatusNotLoaded
}

func (r *Registry) viewLocked(rec *Record) wire.ClaudeSession {
	v := wire.ClaudeSession{SessionID: rec.SessionID, Name: rec.Name, Cwd: rec.Cwd, Model: rec.Model,
		PermissionMode: rec.PermissionMode, LastOffset: rec.LastOffset, PID: rec.PID, ProcessID: rec.ProcessID,
		Status: r.statusLocked(rec.SessionID)}
	if rec.CreatedAt != "" {
		v.CreatedAt = wire.Ptr(rec.CreatedAt)
	}
	if rec.UpdatedAt != "" {
		v.UpdatedAt = wire.Ptr(rec.UpdatedAt)
	}
	if rec.Imported {
		v.Imported = wire.Ptr(true)
	}
	v.DangerouslySkipPermissions = wire.Ptr(rec.DangerouslySkipPermissions)
	path := r.transcript(rec.SessionID)
	v.HasTranscript = wire.Ptr(path != "")
	// A name given here (claude.spawn, claude.sessions.update) wins; else the transcript's own
	// title, read fresh (cached by size and mtime) so a /rename or a new ai-title shows on the
	// next list.
	if wire.Val(v.Name, "") == "" && path != "" {
		if name := TranscriptTitle(TranscriptInfo(path)); name != "" {
			v.Name = wire.Ptr(cutRunes(name, 80))
		}
	}
	if len(rec.Owner) > 0 && string(rec.Owner) != "null" {
		var o wire.ClaudeOwner
		if json.Unmarshal(rec.Owner, &o) == nil {
			v.Owner = &o
		}
	}
	return v
}

// HasTranscript reports whether ~/.claude/projects/<slug>/<id>.jsonl exists for the session (any
// project directory, so a session whose cwd moved is still found). Claude Code writes it on the
// session's first user message; without it the session cannot be resumed.
func (r *Registry) HasTranscript(id string) bool { return r.transcript(id) != "" }

// List returns every record, newest first.
func (r *Registry) List() []wire.ClaudeSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	recs := make([]*Record, 0, len(r.records))
	for _, rec := range r.records {
		recs = append(recs, rec)
	}
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].UpdatedAt > recs[j].UpdatedAt })
	out := make([]wire.ClaudeSession, 0, len(recs))
	for _, rec := range recs {
		out = append(out, r.viewLocked(rec))
	}
	return out
}

// Get returns one record (404 when unknown).
func (r *Registry) Get(id string) (wire.ClaudeSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.records[id]
	if rec == nil {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeNotFound, "session %s is not in this agent's registry", id)
	}
	return r.viewLocked(rec), nil
}

// Busy returns the process id running the session, if a child of this agent runs it.
func (r *Registry) Busy(id string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, ok := r.live[id]
	return pid, ok
}

// Spawn is what claude.spawn records.
type Spawn struct {
	SessionID                        string
	Name, Cwd, Model, PermissionMode *string
	Owner                            *wire.ClaudeOwner
	// DangerouslySkipPermissions is the effective flag of this spawn.
	DangerouslySkipPermissions bool
}

// OnSpawn records a child running a session. A new record takes the owner; a resumed one keeps
// its owner. The session is busy until OnExit.
func (r *Registry) OnSpawn(s Spawn, processID string, pid int) wire.ClaudeSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := now()
	rec := r.records[s.SessionID]
	if rec == nil {
		rec = &Record{SessionID: s.SessionID, CreatedAt: t}
		if s.Owner != nil {
			rec.Owner, _ = json.Marshal(s.Owner)
		}
		r.records[s.SessionID] = rec
	}
	for _, f := range []struct {
		dst **string
		v   *string
	}{{&rec.Name, s.Name}, {&rec.Cwd, s.Cwd}, {&rec.Model, s.Model}, {&rec.PermissionMode, s.PermissionMode}} {
		if f.v != nil {
			*f.dst = f.v
		}
	}
	p := int64(pid)
	rec.UpdatedAt, rec.PID, rec.ProcessID = t, &p, &processID
	rec.DangerouslySkipPermissions = s.DangerouslySkipPermissions
	r.live[s.SessionID] = processID
	r.ran[s.SessionID] = true
	r.saveLocked()
	return r.viewLocked(rec)
}

// OnExit marks the session a process ran idle, with its stdout offset at exit as lastOffset.
func (r *Registry) OnExit(processID string, lastOffset int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, live := range r.live {
		if live != processID {
			continue
		}
		delete(r.live, id)
		if rec := r.records[id]; rec != nil {
			rec.PID, rec.ProcessID, rec.UpdatedAt, rec.LastOffset = nil, nil, now(), lastOffset
		}
		r.saveLocked()
	}
}

var settable = []string{"name", "cwd", "model", "permissionMode"}

// Update applies claude.sessions.update params (raw, so a null clears a field).
func (r *Registry) Update(id string, params map[string]json.RawMessage) (wire.ClaudeSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.records[id]
	if rec == nil {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeNotFound, "session %s is not in this agent's registry", id)
	}
	fields := map[string]**string{"name": &rec.Name, "cwd": &rec.Cwd, "model": &rec.Model, "permissionMode": &rec.PermissionMode}
	changed := false
	for _, key := range settable {
		raw, ok := params[key]
		if !ok {
			continue
		}
		var v *string
		if err := json.Unmarshal(raw, &v); err != nil {
			return wire.ClaudeSession{}, wire.Errorf(wire.CodeBadParams, "%s must be a string or null", key)
		}
		*fields[key] = v
		changed = true
	}
	if raw, ok := params["lastOffset"]; ok {
		var off int64
		if err := json.Unmarshal(raw, &off); err != nil || off < 0 {
			return wire.ClaudeSession{}, wire.Errorf(wire.CodeBadParams, "lastOffset must be a non-negative integer")
		}
		rec.LastOffset = off
	}
	if changed {
		rec.UpdatedAt = now()
	}
	r.saveLocked()
	return r.viewLocked(rec), nil
}

// -- the host's own sessions --------------------------------------------------

func alive(pid int64) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(int(pid), 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// LiveEntry is a CLI running on the host right now.
type LiveEntry struct {
	PID int64
	Cwd string
}

// HostLive returns the sessions a CLI on the host has open (~/.claude/sessions/*.json, one per
// running CLI); entries whose pid is gone are skipped.
func (r *Registry) HostLive() map[string]LiveEntry {
	out := map[string]LiveEntry{}
	paths, _ := filepath.Glob(filepath.Join(r.ClaudeHome, "sessions", "*.json"))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		var id string
		for _, k := range []string{"sessionId", "session_id", "id"} {
			if s, ok := m[k].(string); ok && s != "" {
				id = s
				break
			}
		}
		var pid int64
		if f, ok := m["pid"].(float64); ok {
			pid = int64(f)
		} else if n, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(path), ".json"), 10, 64); err == nil {
			pid = n
		}
		if id != "" && alive(pid) {
			cwd, _ := m["cwd"].(string)
			out[id] = LiveEntry{PID: pid, Cwd: cwd}
		}
	}
	return out
}

func (r *Registry) transcript(id string) string {
	if !SessionID.MatchString(id) {
		return ""
	}
	paths, _ := filepath.Glob(filepath.Join(r.ClaudeHome, "projects", "*", id+".jsonl"))
	sort.Strings(paths)
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

// HostList is every session the host knows: ours, ones live in a terminal and idle transcripts,
// newest first. Read only.
func (r *Registry) HostList(limit int) []wire.ClaudeHostSession {
	live := r.HostLive()
	type tfile struct {
		path string
		mod  time.Time
	}
	var files []tfile
	paths, _ := filepath.Glob(filepath.Join(r.ClaudeHome, "projects", "*", "*.jsonl"))
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil {
			files = append(files, tfile{p, st.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > limit {
		files = files[:limit]
	}
	seen := map[string]*wire.ClaudeHostSession{}
	var order []string
	add := func(s *wire.ClaudeHostSession) {
		if _, ok := seen[s.SessionID]; !ok {
			seen[s.SessionID] = s
			order = append(order, s.SessionID)
		}
	}
	for _, f := range files {
		add(TranscriptInfo(f.path))
	}
	for id, e := range live {
		s := &wire.ClaudeHostSession{SessionID: id}
		if e.Cwd != "" {
			s.Cwd = wire.Ptr(e.Cwd)
		}
		add(s)
	}
	r.mu.Lock()
	for id, rec := range r.records {
		s := &wire.ClaudeHostSession{SessionID: id, Cwd: rec.Cwd}
		if rec.UpdatedAt != "" {
			s.UpdatedAt = wire.Ptr(rec.UpdatedAt)
		}
		add(s)
	}
	out := make([]wire.ClaudeHostSession, 0, len(order))
	for _, id := range order {
		s := seen[id]
		_, ours := r.records[id]
		_, mine := r.live[id]
		e, inTerminal := live[id]
		terminal := inTerminal && !(ours && mine)
		s.Ours, s.Live = ours, inTerminal || mine
		if inTerminal {
			s.PID = wire.Ptr(e.PID)
		}
		switch {
		case ours:
			s.Status = r.statusLocked(id)
		case terminal:
			s.Status = StatusBusy
		default:
			s.Status = StatusNotLoaded
		}
		s.Importable = !ours && !terminal && s.Cwd != nil && *s.Cwd != ""
		out = append(out, *s)
	}
	r.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool { return wire.Val(out[i].UpdatedAt, "") > wire.Val(out[j].UpdatedAt, "") })
	return out
}

// Import adopts an idle host session (owner = the importer). Importing one of ours again
// returns it; one live in a terminal is refused.
func (r *Registry) Import(id string, owner *wire.ClaudeOwner) (wire.ClaudeSession, error) {
	if !SessionID.MatchString(id) {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeBadParams, "sessionId is not a Claude session id")
	}
	r.mu.Lock()
	if rec := r.records[id]; rec != nil {
		defer r.mu.Unlock()
		return r.viewLocked(rec), nil
	}
	r.mu.Unlock()
	if _, busy := r.HostLive()[id]; busy {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeConflict, "session %s is busy in a terminal; stop it first, then import it", id)
	}
	path := r.transcript(id)
	if path == "" {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeNotFound, "no transcript for session %s on this host", id)
	}
	info := TranscriptInfo(path)
	if info.Cwd == nil || *info.Cwd == "" {
		return wire.ClaudeSession{}, wire.Errorf(wire.CodeBadParams, "the transcript of %s does not say its working directory", id)
	}
	// No name is stored: the view reads the transcript's title, so it stays current.
	t := now()
	rec := &Record{SessionID: id, Cwd: info.Cwd, CreatedAt: t, UpdatedAt: t, Imported: true}
	if owner != nil {
		rec.Owner, _ = json.Marshal(owner)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[id] = rec
	r.saveLocked()
	return r.viewLocked(rec), nil
}

// Remove drops a session from the registry and, when asked, deletes its transcript. A session a
// child of this agent runs, or one live in a terminal, is refused (409); one that is neither in
// the registry nor (when deleting) on disk is 404.
func (r *Registry) Remove(id string, deleteTranscript bool) (removed, transcriptDeleted bool, err error) {
	if !SessionID.MatchString(id) {
		return false, false, wire.Errorf(wire.CodeBadParams, "sessionId is not a Claude session id")
	}
	if pid, busy := r.Busy(id); busy {
		return false, false, wire.Errorf(wire.CodeConflict, "session %s is running (process %s); stop it first", id, pid)
	}
	if _, inTerminal := r.HostLive()[id]; inTerminal {
		return false, false, wire.Errorf(wire.CodeConflict, "session %s is busy in a terminal; stop it first", id)
	}
	path := ""
	if deleteTranscript {
		path = r.transcript(id)
	}
	r.mu.Lock()
	_, removed = r.records[id]
	if !removed && path == "" {
		r.mu.Unlock()
		return false, false, wire.Errorf(wire.CodeNotFound, "session %s is not in this agent's registry", id)
	}
	if removed {
		delete(r.records, id)
		delete(r.ran, id)
		r.saveLocked()
	}
	r.mu.Unlock()
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, false, wire.Errorf(wire.CodeAgentError, "deleting the transcript: %v", err)
		}
		transcriptDeleted = true
		r.transcripts.forget(path, nil)
	}
	return removed, transcriptDeleted, nil
}

// History returns a page of a session's history (TranscriptHistory): its last limit messages,
// or with before the limit messages just before the one with that uuid. A session without a
// transcript has no messages; a before that names none is a 404. The index of the transcripts
// is kept between calls, so a later call reads only what they gained.
func (r *Registry) History(id string, limit int, before string) (wire.ClaudeHistoryResult, error) {
	return r.history(id, "", limit, before)
}

// AgentHistory reads only the selected agent's transcript. Its native task ID identifies
// the file even when the launch card or its metadata is missing.
func (r *Registry) AgentHistory(id, agentID string, limit int, before string) (wire.ClaudeHistoryResult, error) {
	if !SessionID.MatchString(agentID) {
		return wire.ClaudeHistoryResult{}, wire.Errorf(wire.CodeBadParams, "invalid Claude agent id")
	}
	return r.history(id, agentID, limit, before)
}

func (r *Registry) history(id, agentID string, limit int, before string) (wire.ClaudeHistoryResult, error) {
	if !SessionID.MatchString(id) {
		return wire.ClaudeHistoryResult{}, wire.Errorf(wire.CodeBadParams, "sessionId is not a Claude session id")
	}
	res := wire.ClaudeHistoryResult{SessionID: id, Messages: []wire.ClaudeHistoryMessage{}}
	var err error
	if path := r.transcript(id); path != "" {
		src := source{path: path}
		if agentID != "" {
			src = source{path: filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "agent-"+agentID+".jsonl"), standaloneAgent: true}
		}
		res.Messages, res.Truncated, err = r.transcripts.page(src, limit, before)
	} else {
		r.transcripts.forgetSession(id)
		if before != "" {
			err = ErrNoSuchMessage
		}
	}
	if errors.Is(err, ErrNoSuchMessage) {
		return wire.ClaudeHistoryResult{}, wire.Errorf(wire.CodeNotFound, "no message %q in session %q", cutRunes(before, 128), id)
	}
	return res, err
}
