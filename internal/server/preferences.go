package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Preferences belong to the account, so they follow a person to every device
// (docs/contract.md, section 10a). They are settings, never anything from inside a session.

// PreferenceStore keeps one JSON document per account.
type PreferenceStore interface {
	// Preferences returns the account's document, or nil when it has none.
	Preferences(ctx context.Context, owner string) (json.RawMessage, error)
	SetPreferences(ctx context.Context, owner string, doc json.RawMessage) error
	// UpdatePreferences is one read, change and write that no other change can come between,
	// whichever server process each arrives at. With refreshDirectory it also advances the owner’s
	// directory revision and notifies the other relay processes in the same transaction.
	UpdatePreferences(ctx context.Context, owner string, refreshDirectory bool, change func(old json.RawMessage) (json.RawMessage, error)) error
}

const maxPreferences = 16 << 10

// activitySections are the sections of Activity that are not groups, which activity.folded may name.
var activitySections = []string{"active", "idle", "complete", "ungrouped"}

// What an account has before it changes anything. Full access is the default mode because that
// is how this is used; it is shown and changeable for every session.
//
// sessionRetentionDays is how long machines keep completed sessions (0 is for ever). Like the
// MCP setting, a trusted browser applies it to each machine, under sessionRetentionRevision.
//
// mcp and mcpSteer are the Outpost MCP setting: off until the person turns it on. Machines do
// not read them from here; a trusted browser applies them to each machine (AGENTS.md "MCP service").
var defaultPreferences = map[string]any{"defaultMode": "full-access", "quiet": true, "wireDebug": false, "shapeTelemetry": false, "followUp": "steer", "workPhrases": true,
	"mcp": false, "mcpSteer": false, "sessionRetentionDays": 0}

// shownPreferences is what a client is sent: the defaults under what the account saved.
// mcpFullAccess is for an app from when full access was an MCP setting of its own. Steering is
// as much as a shell, so it is reported as steering is, and never stored.
func shownPreferences(saved map[string]any) map[string]any {
	out := maps.Clone(defaultPreferences)
	maps.Copy(out, saved)
	delete(out, featuresPreference) // served by /api/v1/features/options
	out["mcpFullAccess"] = out["mcp"] == true && out["mcpSteer"] == true
	return out
}

// validPreference says whether a known key has a value this server understands. Keys it does not know
// are kept as they are, so an older server or client never erases a newer one's settings.
func validPreference(key string, v any) bool {
	switch key {
	case "defaultMode":
		s, _ := v.(string)
		return s == "ask" || s == "accept-edits" || s == "auto" || s == "full-access"
	case "defaultHarness":
		// Any harness a session can run, or the one with the most headroom on the machine. A
		// default the chosen machine lacks gives way to the most headroom there (docs/contract.md).
		s, _ := v.(string)
		return s == "lowest-usage" || wire.Harness(s).Known()
	case "followUp":
		s, _ := v.(string)
		return s == "steer" || s == "queue"
	case "quiet", "wireDebug", "shapeTelemetry", "workPhrases", "mcp", "mcpSteer", "mcpFullAccess":
		_, ok := v.(bool)
		return ok
	case "sessionRetentionDays":
		n, ok := v.(json.Number)
		d, err := n.Int64()
		return ok && err == nil && (d == 0 || d == 7 || d == 14 || d == 30 || d == 90)
	case "activity":
		// How Activity is laid out, the same on every device (docs/contract.md, section 10a).
		// Group order and group folds are kept with the groups (section 10b), not here.
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		for k, x := range m {
			switch k {
			case "groupBy":
				if x != "status" && x != "groups" {
					return false
				}
			case "view":
				if x != "rows" && x != "cards" {
					return false
				}
			case "folded":
				f, ok := x.(map[string]any)
				if !ok || len(f) > 8 {
					return false
				}
				for section, on := range f {
					if _, isBool := on.(bool); !isBool || !slices.Contains(activitySections, section) {
						return false
					}
				}
			}
		}
		return true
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

func decodePreferences(raw []byte, doc map[string]any) error {
	// Unknown fields may contain numbers that cannot round-trip through float64.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&doc); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after preferences")
	}
	return nil
}

func (s *Server) preferences(ctx context.Context, owner string) (map[string]any, error) {
	saved, err := s.savedPreferences(ctx, owner)
	if err != nil {
		return nil, err
	}
	return shownPreferences(saved), nil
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

// groupPreference names a key in patch that looks like it holds groups, or is "". Groups of
// sessions live on machines and are never kept on the server, not even their layout
// (docs/contract.md, section 10a). Clients don't send such keys; this is a backstop, not the
// guard, since a key could be named anything. A key sent as null only removes one, so it is let
// through. No preferences key any client uses today contains "group".
func groupPreference(patch map[string]any) string {
	for k, v := range patch {
		if v != nil && strings.Contains(strings.ToLower(k), "group") {
			return k
		}
	}
	return ""
}

// putPreferences merges the keys sent over what is stored. A key sent as null goes back to its
// default.
func (s *Server) putPreferences(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	store, ok := s.preferenceStore(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPreferences))
	patch := make(map[string]any)
	if err != nil || decodePreferences(body, patch) != nil {
		http.Error(w, "preferences must be a JSON object", http.StatusBadRequest)
		return
	}
	if k := groupPreference(patch); k != "" {
		http.Error(w, k+": groups are never kept on the server", http.StatusUnprocessableEntity)
		return
	}
	// One read, change and write, so two changes at once cannot take the same Outpost MCP
	// revision.
	refuse := func(text string) error { return &prefRefusal{http.StatusUnprocessableEntity, text} }
	requested, _ := patch["defaultHarness"].(string)
	var gatedName string
	switch requested {
	case FeatureOpenCode:
		gatedName = "OpenCode"
	case FeaturePi:
		gatedName = "Pi"
	}
	saved, ok := changePreferences(w, r, store, owner, false, func(saved map[string]any) error {
		// mcpRevision orders changes to the Outpost MCP setting. The server assigns it, so
		// machines can refuse a browser applying a setting older than one they already took.
		for _, k := range []string{"mcpRevision", "sessionRetentionRevision"} {
			if _, ok := patch[k]; ok {
				return refuse(k + " is set by the server")
			}
		}
		if _, ok := patch[featuresPreference]; ok {
			return refuse("features are set at /api/v1/features/options")
		}
		mcpChanged := false
		for _, k := range []string{"mcp", "mcpSteer"} {
			if _, ok := patch[k]; ok {
				mcpChanged = true
			}
		}
		// Only a change is refused: a client sending back the whole document it read is not.
		if gatedName != "" && saved["defaultHarness"] != requested && !resolveFeature(s.Features, featureChoices(saved), requested) {
			return refuse(gatedName + " is not turned on for this account")
		}
		for k, v := range patch {
			if v == nil {
				delete(saved, k)
				continue
			}
			if !validPreference(k, v) {
				return refuse("that is not a value " + k + " can have")
			}
			saved[k] = v
		}
		// An app from before the two levels still sends mcpFullAccess. It is taken without
		// complaint and not kept: steering decides.
		delete(saved, "mcpFullAccess")
		if mcpChanged {
			nextRevision(saved, "mcpRevision")
		}
		if _, ok := patch["sessionRetentionDays"]; ok {
			nextRevision(saved, "sessionRetentionRevision")
		}
		return nil
	})
	if !ok {
		return
	}
	writeJSON(w, shownPreferences(saved))
}

// preferenceStore is where a request that changes the account's preferences keeps them. It has
// answered, and says false, on a server that keeps none and for a body not sent as JSON.
func (s *Server) preferenceStore(w http.ResponseWriter, r *http.Request) (PreferenceStore, bool) {
	store, ok := s.Devices.(PreferenceStore)
	if !ok {
		http.Error(w, "preferences are not stored on this server", http.StatusNotImplemented)
		return nil, false
	}
	return store, jsonRequest(w, r)
}

// changePreferences is one read, change and write of what the account has saved: two changes at
// once, at any two server processes, cannot lose each other's keys. change alters what it is
// given. When it returns an error nothing is written, and a *prefRefusal is the answer sent.
// The result is what was saved, or false when the request has been answered instead.
func changePreferences(w http.ResponseWriter, r *http.Request, store PreferenceStore, owner string, refreshDirectory bool, change func(saved map[string]any) error) (map[string]any, bool) {
	var saved map[string]any
	err := store.UpdatePreferences(r.Context(), owner, refreshDirectory, func(raw json.RawMessage) (json.RawMessage, error) {
		saved = map[string]any{}
		if len(raw) > 0 {
			if err := decodePreferences(raw, saved); err != nil {
				return nil, err
			}
		}
		if err := change(saved); err != nil {
			return nil, err
		}
		doc, _ := json.Marshal(saved)
		if len(doc) > maxPreferences {
			return nil, &prefRefusal{http.StatusRequestEntityTooLarge, "too many preferences"}
		}
		return doc, nil
	})
	var refused *prefRefusal
	switch {
	case errors.As(err, &refused):
		http.Error(w, refused.text, refused.status)
		return nil, false
	case err != nil:
		http.Error(w, "storage error", http.StatusInternalServerError)
		return nil, false
	}
	return saved, true
}

// nextRevision moves a server-assigned revision on, past both the last one and the clock.
func nextRevision(saved map[string]any, key string) {
	n, _ := saved[key].(json.Number)
	prev, _ := n.Int64()
	saved[key] = max(prev+1, time.Now().UnixMilli())
}

// prefRefusal is a change to the preferences that is refused, with the answer to give.
type prefRefusal struct {
	status int
	text   string
}

func (e *prefRefusal) Error() string { return e.text }

func (m *MemoryStore) Preferences(_ context.Context, owner string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs[owner], nil
}

func (m *MemoryStore) SetPreferences(ctx context.Context, owner string, doc json.RawMessage) error {
	return m.UpdatePreferences(ctx, owner, false, func(json.RawMessage) (json.RawMessage, error) { return doc, nil })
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
	return p.UpdatePreferences(ctx, owner, false, func(json.RawMessage) (json.RawMessage, error) { return doc, nil })
}

// getMCPAccess tells the MCP service, forwarding the person's own token, whether the account
// allows Outpost MCP, steering and full access, so its tools can say so plainly. It is read-only: only the
// web client can change preferences. Machines enforce the setting themselves.
func (s *Server) getMCPAccess(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.relayClient(w, r)
	if !ok {
		return
	}
	saved, err := s.savedPreferences(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	// The MCP keys default to false, so the saved values are the setting.
	enabled := saved["mcp"] == true
	steer := enabled && saved["mcpSteer"] == true
	// fullAccess is for an MCP service from before the two levels: it is steering now.
	out := map[string]any{"enabled": enabled, "steer": steer, "fullAccess": steer}
	// defaultMode is the person's saved Default permissions, for an MCP service from when
	// agent_create started agents in it. It grants nothing: full access still needs steering here
	// and the terminal scope on the machine.
	if mode, ok := saved["defaultMode"]; ok && validPreference("defaultMode", mode) {
		out["defaultMode"] = mode
	}
	// The MCP service is another process and reads no switches of its own: this tells it
	// which optional harnesses its tools may list and start. Grok is not a switch any more; an
	// MCP service from before still refuses it without this.
	out["grok"] = true
	if resolveFeature(s.Features, featureChoices(saved), FeatureOpenCode) {
		out["opencode"] = true
	}
	if resolveFeature(s.Features, featureChoices(saved), FeaturePi) {
		out["pi"] = true
	}
	// The question tools (questions_list, question_read) answer only with the account's Inbox on.
	if resolveFeature(s.Features, featureChoices(saved), FeatureInbox) {
		out["inbox"] = true
	}
	// Not a switch. An MCP service from before it was removed still refuses usage_read without it.
	out["mcp_usage"] = true
	writeJSON(w, out)
}

// savedPreferences is what the account has saved, without the defaults filled in.
func (s *Server) savedPreferences(ctx context.Context, owner string) (map[string]any, error) {
	saved := map[string]any{}
	store, ok := s.Devices.(PreferenceStore)
	if !ok {
		return saved, nil
	}
	raw, err := store.Preferences(ctx, owner)
	if err != nil || len(raw) == 0 {
		return saved, err
	}
	return saved, decodePreferences(raw, saved)
}
