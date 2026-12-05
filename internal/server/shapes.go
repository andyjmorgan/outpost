package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// The shape flywheel (docs/contract.md, section 13). When an adapter meets a message it has no
// mapping for, the machine records its outline: field names and value types, never a value. An
// account that has turned sharing on sends those outlines here, so new shapes can be given
// controls. Off by default, and nothing from inside a session is in an outline.
//
// One row per account and outline. Its ID hashes the place and the canonical outline (compact,
// keys sorted), so the same outline always lands on the same row however the client spelled it.
// A machine writes each outline into shapes.jsonl once per agent version, stamped with that
// version and the time; every client of every page load posts the whole file again. So the row
// remembers which host lines it has counted (by their recordedAt), and a line it has already
// counted changes nothing: Count is the number of distinct recordings, FirstSeen and LastSeen
// are when they were recorded, and AgentVersion is the version of the latest recording.

// ReportedShape is one outline an account has shared.
type ReportedShape struct {
	ID           string          `json:"id"`
	Where        string          `json:"where"`
	Shape        json.RawMessage `json:"shape"`
	AgentVersion string          `json:"agentVersion,omitempty"`
	Count        int             `json:"count"`
	FirstSeen    time.Time       `json:"firstSeen"`
	LastSeen     time.Time       `json:"lastSeen"`

	// On a report only: the host line this is (its recordedAt, or "" for a line older than
	// that), and when it was recorded (the report's time for an old line).
	Sighting   string    `json:"-"`
	RecordedAt time.Time `json:"-"`
}

// ShapeStore keeps reported outlines per account.
type ShapeStore interface {
	// ReportShape records the outline, or counts a host line of one already recorded. A host
	// line that has been counted before changes nothing.
	ReportShape(ctx context.Context, owner string, s ReportedShape) error
	Shapes(ctx context.Context, owner string) ([]ReportedShape, error)
}

const (
	maxShapeReport = 512 << 10
	maxShapeBytes  = 32 << 10
	maxShapesKept  = 500
	// A host writes an outline once per agent version, so this is generous; it only stops a
	// client inventing recordedAt values from growing one row's sightings without end.
	maxSightings = 1000
)

// canonicalShape is the outline as compact JSON with its keys sorted, so equal outlines are
// equal bytes. It is what the host writes, and what the ID is computed from.
func canonicalShape(raw json.RawMessage) (json.RawMessage, bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil, false
	}
	out, err := json.Marshal(v) // map keys are sorted
	return out, err == nil
}

// shapeID identifies an outline in a place. shape must already be canonical.
func shapeID(where string, shape json.RawMessage) string {
	sum := sha256.Sum256(append([]byte(where+"\x00"), shape...))
	return hex.EncodeToString(sum[:12])
}

func (s *Server) reportShapes(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok || !jsonRequest(w, r) {
		return
	}
	store, ok := s.Devices.(ShapeStore)
	if !ok {
		http.Error(w, "shapes are not stored on this server", http.StatusNotImplemented)
		return
	}
	// Sharing is a choice the account made; a client that sends without it is refused.
	prefs, err := s.preferences(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if on, _ := prefs["shapeTelemetry"].(bool); !on {
		http.Error(w, "this account has not turned shape reporting on", http.StatusForbidden)
		return
	}
	// A top-level agentVersion (the reporting client's machine) is ignored: what counts is the
	// version on each line, the one that recorded it.
	var body struct {
		Shapes []struct {
			Where        string          `json:"where"`
			Shape        json.RawMessage `json:"shape"`
			AgentVersion string          `json:"agentVersion"`
			RecordedAt   string          `json:"recordedAt"`
		} `json:"shapes"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxShapeReport))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	kept := 0
	now := time.Now().UTC()
	for _, sh := range body.Shapes {
		if sh.Where == "" || len(sh.Where) > 200 || len(sh.Shape) == 0 || len(sh.Shape) > maxShapeBytes || !outlineOnly(sh.Shape) {
			continue
		}
		shape, ok := canonicalShape(sh.Shape)
		if !ok {
			continue
		}
		rs := ReportedShape{ID: shapeID(sh.Where, shape), Where: sh.Where, Shape: shape, RecordedAt: now}
		if at, err := time.Parse(time.RFC3339Nano, sh.RecordedAt); err == nil {
			// The line's own stamp identifies it. A version only means something with one.
			rs.Sighting = at.UTC().Format(time.RFC3339Nano)
			if at.After(now) {
				rs.RecordedAt = now
			} else {
				rs.RecordedAt = at.UTC()
			}
			rs.AgentVersion = sh.AgentVersion[:min(len(sh.AgentVersion), 64)]
		}
		if err := store.ReportShape(r.Context(), owner, rs); err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		kept++
	}
	writeJSON(w, map[string]int{"recorded": kept})
}

// outlineOnly checks that a shape really is an outline: every leaf is the name of a type. It is
// what stops a careless or hostile client from parking session content here.
func outlineOnly(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	var ok func(any) bool
	ok = func(v any) bool {
		switch x := v.(type) {
		case string:
			return x == "string" || x == "number" || x == "boolean" || x == "null"
		case map[string]any:
			for k, e := range x {
				if len(k) > 80 || !ok(e) {
					return false
				}
			}
			return true
		case []any:
			for _, e := range x {
				if !ok(e) {
					return false
				}
			}
			return true
		}
		return false
	}
	return ok(v)
}

func (s *Server) listShapes(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	shapes := []ReportedShape{}
	if store, ok := s.Devices.(ShapeStore); ok {
		got, err := store.Shapes(r.Context(), owner)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		if got != nil {
			shapes = got
		}
	}
	writeJSON(w, map[string]any{"shapes": shapes})
}

func (m *MemoryStore) ReportShape(_ context.Context, owner string, s ReportedShape) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accountDeleted(owner) {
		return errAccountDeleted
	}
	if m.shapes == nil {
		m.shapes = map[string]map[string]ReportedShape{}
	}
	if m.shapes[owner] == nil {
		m.shapes[owner] = map[string]ReportedShape{}
	}
	if m.sighted == nil {
		m.sighted = map[string]map[string]map[string]bool{}
	}
	if m.sighted[owner] == nil {
		m.sighted[owner] = map[string]map[string]bool{}
	}
	at := s.RecordedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	old, ok := m.shapes[owner][s.ID]
	if !ok && len(m.shapes[owner]) >= maxShapesKept {
		return nil
	}
	sighted := m.sighted[owner][s.ID]
	if sighted[s.Sighting] || len(sighted) >= maxSightings {
		return nil
	}
	if sighted == nil {
		sighted = map[string]bool{}
		m.sighted[owner][s.ID] = sighted
	}
	sighted[s.Sighting] = true
	if !ok {
		s.Count, s.FirstSeen, s.LastSeen = 1, at, at
		s.Sighting, s.RecordedAt = "", time.Time{}
		m.shapes[owner][s.ID] = s
		return nil
	}
	old.Count++
	if !at.Before(old.LastSeen) {
		old.LastSeen = at
		if s.AgentVersion != "" { // an unstamped line knows no version; it does not erase one
			old.AgentVersion = s.AgentVersion
		}
	}
	if at.Before(old.FirstSeen) {
		old.FirstSeen = at
	}
	m.shapes[owner][s.ID] = old
	return nil
}

func (m *MemoryStore) Shapes(_ context.Context, owner string) ([]ReportedShape, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ReportedShape, 0, len(m.shapes[owner]))
	for _, s := range m.shapes[owner] {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastSeen.After(out[j].LastSeen) || out[i].LastSeen.Equal(out[j].LastSeen) && out[i].ID < out[j].ID
	})
	return out, nil
}

func (p *PostgresStore) ReportShape(ctx context.Context, owner string, s ReportedShape) error {
	at := s.RecordedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		// The row, if the account has room for a new one. seen 0 marks it as not yet counted.
		if _, err := tx.Exec(ctx, `
			INSERT INTO shapes (owner, id, place, shape, agent_version, seen, first_seen, last_seen)
			SELECT $1, $2, $3, $4, $5, 0, $6, $6 WHERE (SELECT count(*) FROM shapes WHERE owner = $1) < $7
			ON CONFLICT (owner, id) DO NOTHING`,
			owner, s.ID, s.Where, []byte(s.Shape), s.AgentVersion, at, maxShapesKept); err != nil {
			return err
		}
		// The host line. One already counted (or no row to count it on) changes nothing.
		tag, err := tx.Exec(ctx, `
			INSERT INTO shape_sightings (owner, id, recorded)
			SELECT $1, $2, $3 WHERE EXISTS (SELECT 1 FROM shapes WHERE owner = $1 AND id = $2)
				AND (SELECT count(*) FROM shape_sightings WHERE owner = $1 AND id = $2) < $4
			ON CONFLICT DO NOTHING`, owner, s.ID, s.Sighting, maxSightings)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE shapes SET
				seen = seen + 1,
				agent_version = CASE WHEN seen = 0 OR ($3 >= last_seen AND $4 <> '') THEN $4 ELSE agent_version END,
				first_seen = CASE WHEN seen = 0 THEN $3 ELSE LEAST(first_seen, $3) END,
				last_seen = CASE WHEN seen = 0 THEN $3 ELSE GREATEST(last_seen, $3) END
			WHERE owner = $1 AND id = $2`, owner, s.ID, at, s.AgentVersion)
		return err
	})
}

func (p *PostgresStore) Shapes(ctx context.Context, owner string) ([]ReportedShape, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, place, shape, agent_version, seen, first_seen, last_seen FROM shapes WHERE owner = $1 ORDER BY last_seen DESC, id LIMIT $2`, owner, maxShapesKept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportedShape
	for rows.Next() {
		var s ReportedShape
		var shape []byte
		if err := rows.Scan(&s.ID, &s.Where, &shape, &s.AgentVersion, &s.Count, &s.FirstSeen, &s.LastSeen); err != nil {
			return nil, err
		}
		s.Shape = shape
		out = append(out, s)
	}
	return out, rows.Err()
}
