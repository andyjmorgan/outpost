package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// AccessEvent is what one machine let another do, or refused, counted over one minute.
type AccessEvent struct {
	At      time.Time `json:"at"`
	Source  string    `json:"source"`
	Target  string    `json:"target"`
	Class   string    `json:"class"`
	Method  string    `json:"method"`
	Outcome string    `json:"outcome"`
	Count   int       `json:"count"`
}

// AccessLog keeps access events (both stores implement it).
type AccessLog interface {
	RecordAccess(ctx context.Context, owner string, events []AccessEvent) error
	// AccessEvents is owner's events before before, newest first, at most limit.
	AccessEvents(ctx context.Context, owner string, before time.Time, limit int) ([]AccessEvent, error)
	// PruneAccess drops every event older than before.
	PruneAccess(ctx context.Context, before time.Time) (int64, error)
}

const (
	accessRetention = 30 * 24 * time.Hour
	accessFlush     = time.Minute
	// accessPerHost caps the distinct entries one machine may add in a minute; past it they
	// are dropped (and counted under one "dropped" entry), so a noisy machine cannot fill the
	// table.
	accessPerHost = 200
	// accessMaxCount bounds one reported count.
	accessMaxCount = 1_000_000
)

// accessKey is one aggregated entry.
type accessKey struct {
	owner, source, target, class, method, outcome string
	at                                            time.Time
}

// accessAgg folds access events per minute and writes them out about once a minute.
type accessAgg struct {
	mu      sync.Mutex
	counts  map[accessKey]int
	perHost map[string]int // reporting machine -> distinct entries this round
	started bool
	pruned  time.Time
}

// recordAccess adds events seen for owner's machine target, charged to the connected machine
// by (the one reporting, or the one whose dial the relay refused): the target of a refused
// dial is the caller's choice, so it never earns its own share.
func (s *Server) recordAccess(owner, by, target string, events []AccessEvent) {
	if _, ok := s.Devices.(AccessLog); !ok {
		return
	}
	a := &s.access
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.counts == nil {
		a.counts, a.perHost = map[accessKey]int{}, map[string]int{}
	}
	s.startAccess()
	for _, e := range events {
		if e.Count <= 0 {
			continue
		}
		k := accessKey{owner: owner, source: e.Source, target: target, class: e.Class, method: e.Method, outcome: e.Outcome, at: e.At.UTC().Truncate(time.Minute)}
		if _, seen := a.counts[k]; !seen {
			if a.perHost[by] >= accessPerHost {
				// One bucket per machine and minute, whatever the report said.
				k = accessKey{owner: owner, source: "*", target: by, method: "*", outcome: "dropped", at: time.Now().UTC().Truncate(time.Minute)}
			} else {
				a.perHost[by]++
			}
		}
		// The stored count is a 32-bit integer.
		a.counts[k] = int(min(int64(a.counts[k])+int64(min(e.Count, accessMaxCount)), math.MaxInt32))
	}
}

// startAccess starts the flush and retention loop once (from Handler, so retention runs even
// when nothing new arrives). a.mu is held by recordAccess; Handler calls it unlocked.
func (s *Server) startAccess() {
	if _, ok := s.Devices.(AccessLog); !ok || s.access.started {
		return
	}
	s.access.started = true
	go s.flushAccess()
}

func (s *Server) flushAccess() {
	every := s.AccessFlush
	if every <= 0 {
		every = accessFlush
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for range tick.C {
		s.flushAccessOnce(context.Background())
	}
}

// flushAccessOnce writes what has been folded, and once an hour drops events past retention.
func (s *Server) flushAccessOnce(ctx context.Context) {
	log, ok := s.Devices.(AccessLog)
	if !ok {
		return
	}
	a := &s.access
	a.mu.Lock()
	counts := a.counts
	a.counts, a.perHost = map[accessKey]int{}, map[string]int{}
	prune := time.Since(a.pruned) > time.Hour
	if prune {
		a.pruned = time.Now()
	}
	a.mu.Unlock()
	byOwner := map[string][]AccessEvent{}
	for k, n := range counts {
		byOwner[k.owner] = append(byOwner[k.owner], AccessEvent{At: k.at, Source: k.source, Target: k.target, Class: k.class, Method: k.method, Outcome: k.outcome, Count: n})
	}
	for owner, events := range byOwner {
		if err := log.RecordAccess(ctx, owner, events); err != nil {
			s.logf("access events for %s: %v", owner, err)
		}
	}
	if prune {
		if n, err := log.PruneAccess(ctx, time.Now().Add(-accessRetention)); err != nil {
			s.logf("pruning access events: %v", err)
		} else if n > 0 {
			s.logf("pruned %d access events older than 30 days", n)
		}
	}
}

// storable: a short, valid UTF-8 string without NUL, which Postgres text refuses (and one bad
// row would roll back the owner's whole batch).
func storable(v string) bool {
	return len(v) <= 128 && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}

// hostAccess takes a machine's host.access report. The target is the reporting machine and the
// account its connection's: neither comes from the report.
func (s *Server) hostAccess(h *hostConn, msg *wire.Message) {
	var p wire.HostAccessParams
	if json.Unmarshal(msg.Params, &p) != nil {
		return
	}
	events := make([]AccessEvent, 0, len(p.Events))
	for _, e := range p.Events {
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil || time.Since(at) > accessRetention || time.Until(at) > time.Hour || !storable(e.Method) || !storable(e.Outcome) || !storable(e.Source) || !storable(string(e.Class)) {
			continue
		}
		events = append(events, AccessEvent{At: at, Source: e.Source, Class: string(e.Class), Method: e.Method, Outcome: e.Outcome, Count: int(e.Count)})
	}
	s.recordAccess(h.owner, h.id, h.id, events)
}

// listAccess answers GET /api/v1/access-events?before=<RFC 3339>&limit=<n>: the signed-in
// owner's events, newest first.
func (s *Server) listAccess(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	log, ok := s.Devices.(AccessLog)
	if !ok {
		writeJSON(w, map[string]any{"events": []AccessEvent{}})
		return
	}
	before := time.Now().Add(time.Minute)
	if b := r.URL.Query().Get("before"); b != "" {
		t, err := time.Parse(time.RFC3339Nano, b)
		if err != nil {
			http.Error(w, "before is an RFC 3339 time", http.StatusBadRequest)
			return
		}
		before = t
	}
	limit := 100
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			http.Error(w, "bad limit", http.StatusBadRequest)
			return
		}
		limit = min(n, 500)
	}
	events, err := log.AccessEvents(r.Context(), owner, before, limit)
	if err != nil {
		s.logf("listing access events: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if events == nil {
		events = []AccessEvent{}
	}
	writeJSON(w, map[string]any{"events": events})
}

// setLevel answers PUT /api/v1/devices/{id}/level {"level": "view"|"steer"|"terminal"}. Only
// a signed-in console user (s.client), never an outside app: a level decides what the
// account's machines may do to each other.
func (s *Server) setLevel(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	if !jsonRequest(w, r) {
		return
	}
	var body struct {
		Level string `json:"level"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body) != nil || !slices.Contains([]string{LevelView, LevelSteer, LevelTerminal}, body.Level) {
		http.Error(w, "level is view, steer or terminal", http.StatusBadRequest)
		return
	}
	found, err := s.Devices.SetLevel(r.Context(), owner, r.PathValue("id"), body.Level)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	s.directoryChanged(owner)
	w.WriteHeader(http.StatusNoContent)
}

// Memory store.

func (m *MemoryStore) SetLevel(_ context.Context, owner, id, level string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return false, nil
	}
	d.Level, d.KeyChangedAt = level, nil
	m.devices[id] = d
	m.bump(owner)
	return true, nil
}

func (m *MemoryStore) RecordAccess(_ context.Context, owner string, events []AccessEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.access == nil {
		m.access = map[string][]AccessEvent{}
	}
	m.access[owner] = append(m.access[owner], events...)
	return nil
}

func (m *MemoryStore) AccessEvents(_ context.Context, owner string, before time.Time, limit int) ([]AccessEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AccessEvent
	for _, e := range m.access[owner] {
		if e.At.Before(before) && time.Since(e.At) < accessRetention {
			out = append(out, e)
		}
	}
	slices.SortStableFunc(out, func(a, b AccessEvent) int { return b.At.Compare(a.At) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) PruneAccess(_ context.Context, before time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for owner, events := range m.access {
		kept := slices.DeleteFunc(events, func(e AccessEvent) bool { return e.At.Before(before) })
		n += int64(len(events) - len(kept))
		m.access[owner] = kept
	}
	return n, nil
}

// Postgres store.

func (p *PostgresStore) SetLevel(ctx context.Context, owner, id, level string) (bool, error) {
	return p.changeAndBump(ctx, owner, `UPDATE devices SET level = $3, key_changed_at = NULL WHERE id = $1 AND owner = $2`, id, owner, level)
}

func (p *PostgresStore) RecordAccess(ctx context.Context, owner string, events []AccessEvent) error {
	batch := &pgx.Batch{}
	for _, e := range events {
		batch.Queue(`INSERT INTO access_events (owner, at, source_device, target_device, class, method, outcome, count) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			owner, e.At, e.Source, e.Target, e.Class, e.Method, e.Outcome, e.Count)
	}
	return p.pool.SendBatch(ctx, batch).Close()
}

func (p *PostgresStore) AccessEvents(ctx context.Context, owner string, before time.Time, limit int) ([]AccessEvent, error) {
	rows, err := p.pool.Query(ctx, `SELECT at, source_device, target_device, class, method, outcome, count FROM access_events
		WHERE owner = $1 AND at < $2 AND at >= now() - interval '30 days' ORDER BY at DESC, id DESC LIMIT $3`, owner, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AccessEvent, error) {
		var e AccessEvent
		err := row.Scan(&e.At, &e.Source, &e.Target, &e.Class, &e.Method, &e.Outcome, &e.Count)
		e.At = e.At.UTC()
		return e, err
	})
}

func (p *PostgresStore) PruneAccess(ctx context.Context, before time.Time) (int64, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM access_events WHERE at < $1`, before)
	return tag.RowsAffected(), err
}
