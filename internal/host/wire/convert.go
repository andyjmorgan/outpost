package wire

import "time"

// Helpers for the host's own types that convert to the generated ones at the boundary, writing
// the same JSON they did.

// Opt is a pointer to v, or nil for v's zero value: the field omitempty left out.
func Opt[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// Each converts a list, keeping nil (null) apart from empty ([]).
func Each[A, B any](in []A, f func(A) B) []B {
	if in == nil {
		return nil
	}
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

// Time writes a date-time as encoding/json writes a time.Time.
func Time(t time.Time) string { return t.Format(time.RFC3339Nano) }

// TimePtr is Time for an optional date-time.
func TimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return Ptr(Time(*t))
}

// GitHubRepositories is the ordered GitHub part of the repository tag, without local paths.
func GitHubRepositories(repositories []SessionRepository) []string {
	names := make([]string, 0, len(repositories))
	for _, repo := range repositories {
		if repo.Github != nil {
			names = append(names, *repo.Github)
		}
	}
	return names
}
