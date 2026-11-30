package update

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Environment.
const (
	// EnvUpdate turns updates off: off, false, 0 or no.
	EnvUpdate = "OUTPOST_UPDATE"
	// EnvSource picks where releases come from: server (default) or github.
	EnvSource = "OUTPOST_UPDATE_SOURCE"
	// EnvRepo is the GitHub repository for the github source.
	EnvRepo = "OUTPOST_UPDATE_REPO"
	// EnvToken is a GitHub token for a private repository. The file github-token in the state
	// directory works too, and is where a service should keep it.
	EnvToken = "OUTPOST_UPDATE_GITHUB_TOKEN"

	DefaultRepo = "andyjmorgan/outpost"
)

// ServiceEnv are the settings `outpost-host install` copies into the service. The token is not
// one of them: a unit file is world-readable.
var ServiceEnv = []string{EnvUpdate, EnvSource, EnvRepo}

// Off reports whether the environment turns updates off.
func Off(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv(EnvUpdate))) {
	case "off", "false", "0", "no", "never", "disabled":
		return true
	}
	return false
}

// Disabled says why this build does not update itself ("" when it does).
func Disabled(current string, flagOff bool, getenv func(string) string) string {
	switch {
	case flagOff:
		return "turned off with --no-update"
	case Off(getenv):
		return "turned off with " + EnvUpdate
	}
	if _, ok := Parse(current); !ok {
		return "a development build (" + current + ") does not update itself"
	}
	return ""
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// FromEnv builds the configured source. controlPlane is the enrolment's server; stateDir is
// where a token file may be.
func FromEnv(getenv func(string) string, controlPlane, stateDir, userAgent string) (Source, error) {
	c := Client()
	switch kind := strings.ToLower(strings.TrimSpace(getenv(EnvSource))); kind {
	case "", "server":
		if controlPlane == "" {
			return nil, fmt.Errorf("no server to follow: this machine is not enrolled")
		}
		if err := checkURL(controlPlane); err != nil {
			return nil, err
		}
		return &ServerSource{ControlPlane: controlPlane, HTTP: c, UserAgent: userAgent}, nil
	case "github":
		repo := strings.TrimSpace(getenv(EnvRepo))
		if repo == "" {
			repo = DefaultRepo
		}
		if !repoName.MatchString(repo) {
			return nil, fmt.Errorf("%s must be owner/name, not %q", EnvRepo, repo)
		}
		token := strings.TrimSpace(getenv(EnvToken))
		if token == "" && stateDir != "" {
			if data, err := os.ReadFile(filepath.Join(stateDir, "github-token")); err == nil {
				token = strings.TrimSpace(string(data))
			}
		}
		return &GitHubSource{Repo: repo, Token: token, HTTP: c, UserAgent: userAgent}, nil
	default:
		return nil, fmt.Errorf("%s must be server or github, not %q", EnvSource, kind)
	}
}
