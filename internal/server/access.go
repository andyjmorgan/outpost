package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
)

// Older clients still request this feed. Return its empty representation.
func (s *Server) listAccess(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.client(w, r); ok {
		writeJSON(w, map[string]any{"events": []any{}})
	}
}

// setLevel answers PUT /api/v1/devices/{id}/level {"level": "view"|"steer"}. An app from when
// there were three levels may still send "terminal": it is taken, and saved as steer. Only a
// signed-in console user (s.client), never an outside app: a level decides what the account's
// machines may do to each other.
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
		http.Error(w, "level is view or steer", http.StatusBadRequest)
		return
	}
	found, err := s.Devices.SetLevel(r.Context(), owner, r.PathValue("id"), currentLevel(body.Level))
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

// Postgres store.

func (p *PostgresStore) SetLevel(ctx context.Context, owner, id, level string) (bool, error) {
	return p.changeAndBump(ctx, owner, `UPDATE devices SET level = $3, key_changed_at = NULL WHERE id = $1 AND owner = $2`, id, owner, level)
}
