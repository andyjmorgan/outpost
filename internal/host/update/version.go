// Package update keeps the agent's own binary current: it asks a source for the newest release,
// downloads the binary for this platform, checks it against the published SHA-256, and puts it
// in place of the running one with a rename. It never installs something older than what runs.
package update

import (
	"strconv"
	"strings"
)

// Version is a release version: vMAJOR.MINOR.PATCH with an optional -prerelease.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

// Parse reads "v1.2.3", "1.2.3" or "v1.2.3-rc1". Anything else (a commit hash, "dev") is not a
// release version, and a build that carries one never updates itself.
func Parse(s string) (Version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre && pre == "" {
		return Version{}, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	var n [3]int
	for i, p := range parts {
		if p == "" || len(p) > 9 || strings.Trim(p, "0123456789") != "" {
			return Version{}, false
		}
		n[i], _ = strconv.Atoi(p)
	}
	return Version{n[0], n[1], n[2], pre}, true
}

// Compare returns -1, 0 or 1 as a is older than, the same as or newer than b. A prerelease is
// older than the release it leads to.
func Compare(a, b Version) int {
	for _, d := range [3]int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d < 0 {
			return -1
		}
		if d > 0 {
			return 1
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	}
	return strings.Compare(a.Pre, b.Pre)
}

// Newer reports whether latest is a release strictly newer than current. False when either is
// not a release version: a development build stays what it is, and nothing is ever a downgrade.
func Newer(current, latest string) bool {
	c, ok := Parse(current)
	if !ok {
		return false
	}
	l, ok := Parse(latest)
	return ok && Compare(l, c) > 0
}
