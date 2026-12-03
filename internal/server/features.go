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
	out := Features{}
	for k, v := range s.Features {
		if v {
			out[k] = true
		}
	}
	writeJSON(w, out)
}
