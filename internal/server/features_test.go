package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// withFeatureDefs swaps the switch definitions for one test.
func withFeatureDefs(t *testing.T, defs map[string]FeatureDef) {
	old := featureDefs
	featureDefs = defs
	t.Cleanup(func() { featureDefs = old })
}

func TestPerUserFeatures(t *testing.T) {
	if raceDetector {
		t.Skip("races with servers earlier tests left running: https://github.com/andyjmorgan/outpost/issues/542")
	}
	withFeatureDefs(t, map[string]FeatureDef{
		"optin":  {PerUser: true, Label: "Opt in"},
		"optout": {PerUser: true, EnabledByDefault: true, Label: "Opt out"},
		"global": {EnabledByDefault: true},
		"forced": {PerUser: true, Label: "Forced"},
	})
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{"forced": false}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}

	// Defaults, for someone signed out and someone who has chosen nothing.
	want := `{"agent_migration":true,"background_work":true,"cli_auto_update":true,"client_mux":true,"global":true,"grok":true,"machine_levels":true,"multiple_agent_schedules":true,"opencode":true,"optout":true,"pi":true,"presence":true,"start_retry":true}`
	for _, token := range []string{"", "web:alice", "nonsense"} {
		if code, body := h.do("GET", "/api/v1/features", token, ""); code != 200 || strings.TrimSpace(body) != want {
			t.Fatalf("features as %q: %d %s", token, code, body)
		}
	}
	// Only per-user switches the environment does not force are offered.
	if code, body := h.do("GET", "/api/v1/features/options", "web:alice", ""); code != 200 ||
		!strings.Contains(body, `"name":"optin"`) || !strings.Contains(body, `"name":"optout"`) ||
		strings.Contains(body, `"global"`) || strings.Contains(body, `"forced"`) || strings.Contains(body, `"choice"`) {
		t.Fatalf("options: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/features/options", "", ""); code != 401 {
		t.Fatalf("options signed out: %d", code)
	}

	// Alice opts in to one and out of the other; Bob is untouched.
	if code, body := h.do("PUT", "/api/v1/features/options/optin", "web:alice", `{"on":true}`); code != 200 || !strings.Contains(body, `"choice":true`) {
		t.Fatalf("opt in: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/v1/features/options/optout", "web:alice", `{"on":false}`); code != 200 {
		t.Fatalf("opt out: %d", code)
	}
	if _, body := h.do("GET", "/api/v1/features", "web:alice", ""); strings.TrimSpace(body) != strings.Replace(want, "optout", "optin", 1) {
		t.Fatalf("alice: %s", body)
	}
	if _, body := h.do("GET", "/api/v1/features", "web:bob", ""); strings.TrimSpace(body) != want {
		t.Fatalf("bob: %s", body)
	}
	if !s.featureFor(context.Background(), "alice", "optin") || s.featureFor(context.Background(), "alice", "optout") ||
		s.featureFor(context.Background(), "bob", "optin") || !s.featureFor(context.Background(), "bob", "optout") {
		t.Fatal("featureFor disagrees with the list")
	}

	// Back to the default.
	if code, body := h.do("PUT", "/api/v1/features/options/optout", "web:alice", `{"on":null}`); code != 200 || strings.Count(body, `"choice"`) != 1 {
		t.Fatalf("reset: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/v1/features", "web:alice", ""); !strings.Contains(body, `"optout":true`) {
		t.Fatalf("after reset: %s", body)
	}

	// Refused: switches that are not per-user, forced ones, bad bodies, and the general
	// preferences endpoint.
	for _, c := range []struct{ name, body string }{{"global", `{"on":true}`}, {"forced", `{"on":true}`}, {"unknown", `{"on":true}`}} {
		if code, _ := h.do("PUT", "/api/v1/features/options/"+c.name, "web:alice", c.body); code != 404 {
			t.Fatalf("%s: %d", c.name, code)
		}
	}
	if code, _ := h.do("PUT", "/api/v1/features/options/optin", "web:alice", `{"on":"yes"}`); code != 400 {
		t.Fatalf("bad body: %d", code)
	}
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"features":{"optin":false}}`); code != 422 {
		t.Fatalf("through preferences: %d", code)
	}
	if _, body := h.do("GET", "/api/v1/preferences", "web:alice", ""); strings.Contains(body, `"features"`) {
		t.Fatalf("preferences show the choices: %s", body)
	}

	// The environment wins over a choice already made.
	s.Features = Features{"optin": false}
	if _, body := h.do("GET", "/api/v1/features", "web:alice", ""); strings.Contains(body, `"optin"`) {
		t.Fatalf("kill switch: %s", body)
	}
}

// File actions, import, compact-after, usage in MCP and agent icons are on, and they are not flags.
// The environment cannot put the name back on the list. The remaining Labs options stay opt-in.
func TestRetiredNamesAreNotFlags(t *testing.T) {
	gone := []string{"file_actions", "session_import", "warm_compaction", "mcp_usage", "agent_push_identity", "activity_groups", "new_session_ui"}
	labs := []string{FeatureInbox, FeatureSessionReply, FeatureClaudeArtifacts, FeatureMCPApps}
	s := &Server{}
	for _, name := range labs {
		def, ok := featureDefs[name]
		if !ok || !def.PerUser || def.EnabledByDefault || s.featureFor(context.Background(), "alice", name) {
			t.Errorf("%s is not still in Labs: %+v ok=%v", name, def, ok)
		}
	}
	forced := Features{}
	for _, name := range gone {
		forced[name] = true
	}
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: forced}).Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	code, body := h.do("GET", "/api/v1/features", "web:alice", "")
	if code != 200 {
		t.Fatalf("features: %d %s", code, body)
	}
	for _, name := range gone {
		if strings.Contains(body, `"`+name+`"`) {
			t.Errorf("%s is still a flag: %s", name, body)
		}
		if code, _ := h.do("PUT", "/api/v1/features/options/"+name, "web:alice", `{"on":true}`); code != 404 {
			t.Errorf("%s is still a Labs switch: %d", name, code)
		}
	}
}

// Six Labs switches are on for everyone. Their names are still announced for apps from before, the
// snapshot still says true for agents from before, and neither the environment nor a choice, saved
// or new, turns one off.
func TestPromotedLabsSwitchesAreOnForEveryone(t *testing.T) {
	promoted := []string{"pi", "opencode", "cli_auto_update", "start_retry", "background_work", "agent_migration"}
	var environ []string
	choices := map[string]bool{}
	for _, name := range promoted {
		environ = append(environ, "OUTPOST_FEATURE_"+strings.ToUpper(name)+"=false")
		choices[name] = false
	}
	store := &MemoryStore{}
	saved, _ := json.Marshal(map[string]any{"features": choices})
	if err := store.SetPreferences(t.Context(), "alice", saved); err != nil {
		t.Fatal(err)
	}
	for _, env := range []Features{nil, FeaturesFromEnv(environ)} {
		s := &Server{Auth: tokenAuth{}, Devices: store, Features: env}
		srv := httptest.NewServer(s.Handler())
		t.Cleanup(srv.Close)
		h := &harness{t, srv}
		get := func(path, token string) map[string]bool {
			t.Helper()
			var values map[string]bool
			if code, body := h.do("GET", path, token, ""); code != 200 || json.Unmarshal([]byte(body), &values) != nil {
				t.Fatalf("%s as %q: %d %s", path, token, code, body)
			}
			return values
		}
		code, options := h.do("GET", "/api/v1/features/options", "web:alice", "")
		if code != 200 {
			t.Fatalf("options: %d %s", code, options)
		}
		for _, name := range promoted {
			// Signed out, someone who had chosen off, and someone who had chosen nothing.
			for _, token := range []string{"", "web:alice", "web:bob"} {
				if !get("/api/v1/features", token)[name] {
					t.Errorf("%s is not announced to %q with %v set", name, token, env)
				}
			}
			if strings.Contains(options, `"`+name+`"`) {
				t.Errorf("%s is still offered in Labs", name)
			}
			if code, _ := h.do("PUT", "/api/v1/features/options/"+name, "web:alice", `{"on":false}`); code != 404 {
				t.Errorf("a choice for %s is still taken: %d", name, code)
			}
			if inDirectory(name) {
				t.Errorf("%s still pushes the directory", name)
			}
		}
		if access := get("/api/v1/mcp-access", "web:alice"); !access["opencode"] || !access["pi"] {
			t.Errorf("MCP access: %v", access)
		}
		snap := s.snapshotFor("alice", "box", 1, nil, false, false)
		for name, v := range map[string]*bool{"openCode": snap.OpenCode, "pi": snap.Pi, "agentMigration": snap.AgentMigration,
			"startRetry": snap.StartRetry, "cliAutoUpdate": snap.CLIAutoUpdate} {
			if v == nil || !*v {
				t.Errorf("snapshot %s: %v", name, v)
			}
		}
	}
}
