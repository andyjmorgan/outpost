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
)

// The shape flywheel (docs/contract.md, section 13). When an adapter meets a message it has no
// mapping for, the machine records its outline: field names and value types, never a value. An
// account that has turned sharing on sends those outlines here, so new shapes can be given
// controls. Off by default, and nothing from inside a session is in an outline.

// ReportedShape is one outline an account has shared.
type ReportedShape struct {
	ID           string          `json:"id"`
	Where        string          `json:"where"`
	Shape        json.RawMessage `json:"shape"`
	AgentVersion string          `json:"agentVersion,omitempty"`
	Count        int             `json:"count"`
	FirstSeen    time.Time       `json:"firstSeen"`
	LastSeen     time.Time       `json:"lastSeen"`
}

// ShapeStore keeps reported outlines per account.
type ShapeStore interface {
	// ReportShape records the outline, or counts another sighting of one already recorded.
	ReportShape(ctx context.Context, owner string, s ReportedShape) error
	Shapes(ctx context.Context, owner string) ([]ReportedShape, error)
}

const (
	maxShapeReport = 512 << 10
	maxShapeBytes  = 32 << 10
	maxShapesKept  = 500
)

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
	var body struct {
		AgentVersion string `json:"agentVersion"`
		Shapes       []struct {
			Where string          `json:"where"`
			Shape json.RawMessage `json:"shape"`
		} `json:"shapes"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxShapeReport))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	kept := 0
	for _, sh := range body.Shapes {
		if sh.Where == "" || len(sh.Where) > 200 || len(sh.Shape) == 0 || len(sh.Shape) > maxShapeBytes || !outlineOnly(sh.Shape) {
			continue
		}
		sum := sha256.Sum256(append([]byte(sh.Where+"\x00"), sh.Shape...))
		if err := store.ReportShape(r.Context(), owner, ReportedShape{ID: hex.EncodeToString(sum[:12]), Where: sh.Where, Shape: sh.Shape, AgentVersion: body.AgentVersion[:min(len(body.AgentVersion), 64)]}); err != nil {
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
	if m.shapes == nil {
		m.shapes = map[string]map[string]ReportedShape{}
	}
	if m.shapes[owner] == nil {
		m.shapes[owner] = map[string]ReportedShape{}
	}
	now := time.Now().UTC()
	if old, ok := m.shapes[owner][s.ID]; ok {
		old.Count, old.LastSeen, old.AgentVersion = old.Count+1, now, s.AgentVersion
		m.shapes[owner][s.ID] = old
		return nil
	}
	if len(m.shapes[owner]) >= maxShapesKept {
		return nil
	}
	s.Count, s.FirstSeen, s.LastSeen = 1, now, now
	m.shapes[owner][s.ID] = s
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
	_, err := p.pool.Exec(ctx, `
		INSERT INTO shapes (owner, id, place, shape, agent_version)
		SELECT $1, $2, $3, $4, $5 WHERE (SELECT count(*) FROM shapes WHERE owner = $1) < $6 OR EXISTS (SELECT 1 FROM shapes WHERE owner = $1 AND id = $2)
		ON CONFLICT (owner, id) DO UPDATE SET seen = shapes.seen + 1, last_seen = now(), agent_version = EXCLUDED.agent_version`,
		owner, s.ID, s.Where, []byte(s.Shape), s.AgentVersion, maxShapesKept)
	return err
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
