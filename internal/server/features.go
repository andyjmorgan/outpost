package server

import (
	"net/http"
	"strings"
)

// Features are on/off switches for work in progress, set in the environment as
// OUTPOST_FEATURE_<NAME>=true (or 1, on, yes). The web client reads them from
// /api/v1/features and hides what is off. Names are lower case: OUTPOST_FEATURE_GITHUB is "github".
type Features map[string]bool

const featurePrefix = "OUTPOST_FEATURE_"

// FeatureGitHub starts sessions from GitHub repositories (Preferences → Integrations).
const FeatureGitHub = "github"

// FeatureAPNS enables Apple push for registered app installations.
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

// FeaturePresenceOnly stops an app's open socket from holding a phone alert back: only a
// client's active lease does. Turn it on once the web and desktop clients that report leases
// are out. A client from before then holds nothing back, so the phone gets every alert until
// it reloads or updates. That goes for the iOS app too: one from before leases is sent every
// alert, and shows none over itself while it is on screen.
const FeaturePresenceOnly = "presence_only"

// FeaturesFromEnv reads the switches from environ (os.Environ()).
func FeaturesFromEnv(environ []string) Features {
	f := Features{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(k, featurePrefix) || len(k) == len(featurePrefix) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "on", "yes":
			f[strings.ToLower(k[len(featurePrefix):])] = true
		}
	}
	return f
}

// On says whether the named switch is on.
func (f Features) On(name string) bool { return f[name] }

func (s *Server) listFeatures(w http.ResponseWriter, _ *http.Request) {
	out := Features{FeaturePresence: true, FeatureClientMux: true}
	for k, v := range s.Features {
		if v {
			out[k] = true
		}
	}
	writeJSON(w, out)
}
