package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// Preferences belong to the account, so they follow a person to every device
// (docs/contract.md, section 10a). They are settings, never anything from inside a session.

// PreferenceStore keeps one JSON document per account.
type PreferenceStore interface {
	// Preferences returns the account's document, or nil when it has none.
	Preferences(ctx context.Context, owner string) (json.RawMessage, error)
	SetPreferences(ctx context.Context, owner string, doc json.RawMessage) error
}

const maxPreferences = 16 << 10

// What an account has before it changes anything. Full access is the default mode because that
// is how this is used; it is shown and changeable for every session.
var defaultPreferences = map[string]any{"defaultMode": "full-access", "quiet": true, "shapeTelemetry": false}

// valid says whether a known key has a value this server understands. Keys it does not know
// are kept as they are, so an older server or client never erases a newer one's settings.
func validPreference(key string, v any) bool {
	switch key {
	case "defaultMode":
		s, _ := v.(string)
		return s == "ask" || s == "accept-edits" || s == "auto" || s == "full-access"
	case "defaultHarness":
		s, _ := v.(string)
		return s == "claude" || s == "codex"
	case "quiet", "shapeTelemetry":
		_, ok := v.(bool)
		return ok
	case "defaultModel":
		m, ok := v.(map[string]any)
		for _, x := range m {
			if _, isString := x.(string); !isString {
				return false
			}
		}
		return ok
	}
	return true
}

func (s *Server) preferences(ctx context.Context, owner string) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range defaultPreferences {
		out[k] = v
	}
	store, ok := s.Devices.(PreferenceStore)
	if !ok {
		return out, nil
	}
	raw, err := store.Preferences(ctx, owner)
	if err != nil {
		return nil, err
	}
	var saved map[string]any
	if len(raw) > 0 && json.Unmarshal(raw, &saved) == nil {
		for k, v := range saved {
			out[k] = v
		}
	}
	return out, nil
}

func (s *Server) getPreferences(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	prefs, err := s.preferences(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, prefs)
}

// putPreferences merges the keys sent over what is stored. A key sent as null goes back to its
// default.
func (s *Server) putPreferences(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	store, ok := s.Devices.(PreferenceStore)
	if !ok {
		http.Error(w, "preferences are not stored on this server", http.StatusNotImplemented)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPreferences))
	var patch map[string]any
	if err != nil || json.Unmarshal(body, &patch) != nil {
		http.Error(w, "preferences must be a JSON object", http.StatusBadRequest)
		return
	}
	raw, err := store.Preferences(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	saved := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &saved)
	}
	for k, v := range patch {
		if v == nil {
			delete(saved, k)
			continue
		}
		if !validPreference(k, v) {
			http.Error(w, "that is not a value "+k+" can have", http.StatusUnprocessableEntity)
			return
		}
		saved[k] = v
	}
	doc, _ := json.Marshal(saved)
	if len(doc) > maxPreferences {
		http.Error(w, "too many preferences", http.StatusRequestEntityTooLarge)
		return
	}
	if err := store.SetPreferences(r.Context(), owner, doc); err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	s.getPreferences(w, r)
}

func (m *MemoryStore) Preferences(_ context.Context, owner string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs[owner], nil
}

func (m *MemoryStore) SetPreferences(_ context.Context, owner string, doc json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.prefs == nil {
		m.prefs = map[string]json.RawMessage{}
	}
	m.prefs[owner] = doc
	return nil
}

func (p *PostgresStore) Preferences(ctx context.Context, owner string) (json.RawMessage, error) {
	var doc []byte
	err := p.pool.QueryRow(ctx, `SELECT doc FROM preferences WHERE owner = $1`, owner).Scan(&doc)
	if isNoRows(err) {
		return nil, nil
	}
	return doc, err
}

func (p *PostgresStore) SetPreferences(ctx context.Context, owner string, doc json.RawMessage) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO preferences (owner, doc) VALUES ($1, $2)
		ON CONFLICT (owner) DO UPDATE SET doc = EXCLUDED.doc, updated_at = now()`, owner, []byte(doc))
	return err
}
