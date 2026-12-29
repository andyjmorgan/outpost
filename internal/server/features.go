package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Features are on/off switches for work in progress. The web and iOS apps read them from
// /api/v1/features and hide what is off. Names are lower case: OUTPOST_FEATURE_GITHUB is "github".
//
// A switch is set for everyone in the environment as OUTPOST_FEATURE_<NAME>=true (or 1, on, yes)
// or =false (0, off, no). A switch listed in featureDefs has a default for when the environment
// says nothing, and one marked PerUser is each person's own choice: Preferences lists it and they
// opt in or out. The environment still wins, so it is how a per-user switch is forced on or off
// for everyone (a kill switch); while it is set, Preferences does not offer it.
//
// Features holds what the environment said: true or false for each switch it named.
type Features map[string]bool

const featurePrefix = "OUTPOST_FEATURE_"

// FeatureGitHub is announced while the server has a GitHub OAuth app (OUTPOST_GITHUB_CLIENT_ID):
// the apps offer GitHub repositories (Preferences → Integrations) only where it is listed. It is
// not a switch any more, and OUTPOST_FEATURE_GITHUB changes nothing.
const FeatureGitHub = "github"

// FeatureAPNS is announced while the server has an APNs key: the iOS app registers for push only
// where it is listed. It is not a switch any more, and OUTPOST_FEATURE_APNS changes nothing.
const FeatureAPNS = "apns"

// FeatureClientMux is announced by every server: it serves API v2, one socket per client with
// a channel per machine (clientmux.go, docs/contract.md section 14), and nothing else. It is not a switch
// any more, and OUTPOST_FEATURE_CLIENT_MUX changes nothing. It stays listed because web, desktop
// and iOS builds from before v1 was removed check for it, and without it would try the v1
// paths, which are gone.
const FeatureClientMux = "client_mux"

// FeaturePasswordSignIn shows a password sign-in link in the apps. It opens the identity
// provider's own page, where accounts given a password (App Review, testers) sign in.
// There is no registration: such accounts are made by hand.
const FeaturePasswordSignIn = "password_signin"

// FeaturePresence is announced by every server that takes presence leases (presence.go); it
// is not a switch. A client reports its presence only where it is listed.
const FeaturePresence = "presence"

// FeatureGrok is announced by every server: Grok is offered wherever a machine has the CLI.
// It is not a switch any more; web and iOS builds from before still check for it.
const FeatureGrok = "grok"

// FeatureMachineLevels is announced by every server: Preferences → MCP sets a level for each
// machine. It is not a switch any more; web and iOS builds from before still check for it.
const FeatureMachineLevels = "machine_levels"

// FeatureOpenCode offers OpenCode in clients and MCP when the machine has a compatible CLI.
const FeatureOpenCode = "opencode"

// FeaturePi offers Pi in clients and MCP when the machine has a compatible CLI.
const FeaturePi = "pi"

// FeatureAgentMigration offers working folders, agent backups and moves, and coding session handoff.
const FeatureAgentMigration = "agent_migration"

// FeatureMultipleAgentSchedules is announced by every server: named schedules are on for
// everyone. It is not a switch any more. Web and iOS builds from before still check for it, and
// agents from before read directory.snapshot's multipleAgentSchedules, so both still say true.
const FeatureMultipleAgentSchedules = "multiple_agent_schedules"

// FeatureSessionReply offers reply on outpost-local's session_start: the calling session hears
// once when the session it started finishes, fails or stalls.
const FeatureSessionReply = "session_reply"

// FeatureInbox offers Inbox for agent notifications, review notes and reminders (plus unread spots
// on idle worker sessions in Activity), replacing the sidebar Notes bell while enabled.
const FeatureInbox = "inbox"

// FeatureStartRetry starts a coding CLI once more when it did not start in time, before the turn
// fails. Machines read it from directory.snapshot's startRetry.
const FeatureStartRetry = "start_retry"

// FeatureClaudeArtifacts draws a call that made a Claude artifact on claude.ai as the artifact,
// with a sandboxed preview of its source and the session's Artifacts tab. Only the web client
// reads it; machines and MCP are not told.
const FeatureClaudeArtifacts = "claude_artifacts"

// FeatureMCPApps draws an MCP tool's view (an MCP App) below the call on the web, in the
// sandboxed preview frame, and lets the view call its own server's tools and propose a message.
// Only the web client reads it; machines pass the view on, and answer session.mcpAppView and
// session.mcpAppCall, whatever it says.
const FeatureMCPApps = "mcp_apps"

// FeatureCLIAutoUpdate offers Update CLIs when idle in a machine's Software settings: the
// machine updates its coding CLIs by itself. Machines read it from directory.snapshot's
// cliAutoUpdate, and turning it off stops every machine's automatic updates.
const FeatureCLIAutoUpdate = "cli_auto_update"

// FeatureBackgroundWork shows, on iPhone, the commands and subagents running across the
// account's machines: a strip on Activity that opens a list. Clients only; machines don't read it.
const FeatureBackgroundWork = "background_work"

// inDirectory says a per-user switch reaches the account's machines in directory.snapshot, so
// changing it pushes the directory again.
func inDirectory(name string) bool {
	return name == FeatureOpenCode || name == FeaturePi || name == FeatureAgentMigration ||
		name == FeatureSessionReply || name == FeatureInbox || name == FeatureStartRetry ||
		name == FeatureCLIAutoUpdate
}

// notAFlag are names that used to be switches. The behaviour is on, and an environment setting
// changes nothing: listFeatures announces the few that clients from before still check, and
// no other.
var notAFlag = map[string]bool{
	"file_actions": true, "session_import": true, "warm_compaction": true,
	"mcp_usage": true, "agent_push_identity": true,
	"activity_groups": true, "new_session_ui": true,
	FeatureClientMux: true, FeatureGitHub: true, FeatureAPNS: true, FeatureGrok: true,
	FeatureMachineLevels: true, "presence_only": true,
	FeatureMultipleAgentSchedules: true,
}

// FeatureDef describes a switch beyond on and off.
type FeatureDef struct {
	// PerUser lets each person opt in or out in Preferences.
	PerUser bool `json:"perUser"`
	// EnabledByDefault is the switch's value when neither the environment nor (for a per-user
	// switch) the person has said otherwise. Opt-in when false, opt-out when true.
	EnabledByDefault bool `json:"enabledByDefault"`
	// Label and Description are what Preferences shows for a per-user switch.
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Reload says the apps read the switch once, when they start: a change shows after a reload.
	Reload bool `json:"reload,omitempty"`
}

// featureDefs are the switches with a default or a per-user choice. One not listed here is off
// unless the environment turns it on, for everyone.
//
// To check a per-user switch on the server, use Server.featureFor with the request's owner, not
// Features.On, which knows only the environment.
var featureDefs = map[string]FeatureDef{
	FeatureAgentMigration: {PerUser: true, Label: "Agent migration", Description: "Choose working folders, move or back up named agents, and use /handoff to continue a coding session on another machine."},
	FeatureSessionReply:   {PerUser: true, Label: "Session replies", Description: "Let an agent that starts a session ask to hear back once it finishes, fails or stalls."},
	FeatureOpenCode:       {PerUser: true, Label: "OpenCode", Description: "Start OpenCode sessions and named agents on machines with the CLI installed."},
	FeaturePi:             {PerUser: true, Label: "Pi", Description: "Start Pi sessions and named agents on machines with the CLI installed."},
	FeatureStartRetry:     {PerUser: true, Label: "Retry slow starts", Description: "When Claude Code, Codex or another CLI does not start in time, start it once more before the turn fails."},
	FeatureMCPApps:        {PerUser: true, Label: "MCP Apps", Description: "On the web, show an MCP tool's view below the call, in a sandboxed frame. The view can call its own server's tools, and can suggest a message for you to send."},
	FeatureCLIAutoUpdate: {PerUser: true, Label: "Update CLIs when idle",
		Description: "Let a machine update Claude Code, Codex and its other CLIs by itself, a day after a new version, while none of their sessions is working. Turn it on per machine in its Software settings."},
	FeatureBackgroundWork: {PerUser: true, Label: "Background work",
		Description: "On iPhone, show the commands and subagents running on all your machines in a strip on Activity."},
	FeatureInbox: {PerUser: true, Label: "Inbox",
		Description: "Read agent notifications, review notes and reminders in Inbox (with unread spots on idle worker sessions in Activity), replacing the sidebar Notes bell."},
	FeatureClaudeArtifacts: {PerUser: true, Label: "Claude artifacts",
		Description: "Show a page a Claude Code session made on claude.ai as the artifact, with a preview of its source and an Artifacts tab."},
}

// FeaturesFromEnv reads the switches from environ (os.Environ()).
func FeaturesFromEnv(environ []string) Features {
	f := Features{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, featurePrefix) || len(k) == len(featurePrefix) {
			continue
		}
		name := strings.ToLower(k[len(featurePrefix):])
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "on", "yes":
			f[name] = true
		case "0", "false", "off", "no":
			f[name] = false
		}
	}
	return f
}

// On says whether the named switch is on for everyone: what the environment said, or the
// switch's default.
func (f Features) On(name string) bool {
	if v, set := f[name]; set {
		return v
	}
	return featureDefs[name].EnabledByDefault
}

// forced says whether the environment decides the switch for everyone.
func (f Features) forced(name string) bool {
	_, set := f[name]
	return set
}

// userFeatures are a person's choices for per-user switches, kept in their preferences under
// "features". Only switches marked PerUser count, so those are all it holds.
func (s *Server) userFeatures(ctx context.Context, owner string) (map[string]bool, error) {
	saved, err := s.savedPreferences(ctx, owner)
	if err != nil {
		return nil, err
	}
	return featureChoices(saved), nil
}

func featureChoices(saved map[string]any) map[string]bool {
	out := map[string]bool{}
	m, _ := saved[featuresPreference].(map[string]any)
	for k, v := range m {
		if b, ok := v.(bool); ok && featureDefs[k].PerUser {
			out[k] = b
		}
	}
	return out
}

// featureFor says whether a switch is on for one person.
func (s *Server) featureFor(ctx context.Context, owner, name string) bool {
	// Nobody's choices are read for a switch they could not change.
	if !featureDefs[name].PerUser || s.Features.forced(name) || owner == "" {
		return s.Features.On(name)
	}
	choices, err := s.userFeatures(ctx, owner)
	if err != nil {
		s.logf("reading feature choices: %v", err)
	}
	return resolveFeature(s.Features, choices, name)
}

// resolveFeature is a switch's value for the person whose choices (userFeatures) these are:
// their choice unless the environment decides, then what holds for everyone.
func resolveFeature(env Features, choices map[string]bool, name string) bool {
	if v, ok := choices[name]; ok && !env.forced(name) {
		return v
	}
	return env.On(name)
}

// listFeatures serves every switch that is on. Without a sign-in (the sign-in page) that is what
// holds for everyone; with one it is what holds for that person. A token that does not verify is
// treated as none, not refused: the sign-in page asks with whatever it has.
func (s *Server) listFeatures(w http.ResponseWriter, r *http.Request) {
	var choices map[string]bool
	if token := bearer(r); token != "" {
		if owner, err := s.Auth.ClientToken(r.Context(), token); err == nil {
			if choices, err = s.userFeatures(r.Context(), owner); err != nil {
				s.logf("reading feature choices: %v", err)
			}
		}
	}
	w.Header().Set("Vary", "Authorization")
	out := Features{FeaturePresence: true, FeatureClientMux: true, FeatureGrok: true, FeatureMachineLevels: true, FeatureMultipleAgentSchedules: true}
	if s.GitHub != nil && s.githubStore() != nil {
		out[FeatureGitHub] = true
	}
	if s.applePushOn() {
		out[FeatureAPNS] = true
	}
	// What the environment said holds whatever anyone chose.
	for k, on := range s.Features {
		if on && !notAFlag[k] {
			out[k] = true
		}
	}
	for k := range featureDefs {
		if resolveFeature(s.Features, choices, k) {
			out[k] = true
		}
	}
	writeJSON(w, out)
}

// FeatureOption is a per-user switch as Preferences shows it.
type FeatureOption struct {
	Name string `json:"name"`
	FeatureDef
	// On is the switch's value for this person; Choice is what they chose, absent when they
	// have left it at the default.
	On     bool  `json:"on"`
	Choice *bool `json:"choice,omitempty"`
}

func featureOptions(env Features, choices map[string]bool) []FeatureOption {
	out := []FeatureOption{}
	for name, def := range featureDefs {
		if !def.PerUser || env.forced(name) {
			continue
		}
		o := FeatureOption{Name: name, FeatureDef: def, On: resolveFeature(env, choices, name)}
		if v, ok := choices[name]; ok {
			o.Choice = &v
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// getFeatureOptions lists the switches this person may opt in or out of.
func (s *Server) getFeatureOptions(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	choices, err := s.userFeatures(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"features": featureOptions(s.Features, choices)})
}

// putFeatureOption sets one person's choice for a per-user switch: {"on": true}, {"on": false},
// or {"on": null} to go back to the default. It answers with the options as they now are.
func (s *Server) putFeatureOption(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if !featureDefs[name].PerUser || s.Features.forced(name) {
		http.Error(w, "no such per-user feature", http.StatusNotFound)
		return
	}
	store, ok := s.preferenceStore(w, r)
	if !ok {
		return
	}
	var body struct {
		On *bool `json:"on"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		http.Error(w, `the body must be {"on": true, false or null}`, http.StatusBadRequest)
		return
	}
	saved, ok := changePreferences(w, r, store, owner, inDirectory(name), func(saved map[string]any) error {
		m, _ := saved[featuresPreference].(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		if body.On == nil {
			delete(m, name)
		} else {
			m[name] = *body.On
		}
		// Choices for switches that are gone are dropped as the map is written.
		for k := range m {
			if !featureDefs[k].PerUser {
				delete(m, k)
			}
		}
		if len(m) == 0 {
			delete(saved, featuresPreference)
		} else {
			saved[featuresPreference] = m
		}
		return nil
	})
	if !ok {
		return
	}
	if inDirectory(name) {
		s.directoryChanged(owner)
	}
	writeJSON(w, map[string]any{"features": featureOptions(s.Features, featureChoices(saved))})
}

// featuresPreference is the preferences key that holds per-user switch choices. It is written
// only through /api/v1/features/options, so the general preferences endpoint neither shows nor
// takes it.
const featuresPreference = "features"
