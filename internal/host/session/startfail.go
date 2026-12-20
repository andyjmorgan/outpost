package session

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// FailureStart is the class of a turn whose CLI was started but never became ready: it gave no
// answer to its first request in time. Nothing reached the model's provider.
const FailureStart = "start"

// StartTimeout is what an adapter returns from Open when the CLI it started did not answer in
// time. It reads as a Failure of class FailureStart, so the turn says it did not start rather
// than that a connection failed.
type StartTimeout struct {
	Harness string        // as people know it: "Claude Code"
	Wait    time.Duration // how long each try waited
	Output  string        // the end of what it printed while starting, from StartOutput
	Tries   int           // how many starts timed out; 0 is one
}

func (e *StartTimeout) Error() string { return e.Failure().Message }

// Failure is the turn's failure: which CLI, how long it was given and what it last said.
func (e *StartTimeout) Failure() *Failure {
	msg := fmt.Sprintf("%s did not start within %s", e.Harness, waitText(e.Wait))
	if e.Tries > 1 {
		msg += fmt.Sprintf(", %d times", e.Tries)
	}
	msg += ". Send the message again to retry."
	if e.Output != "" {
		msg += "\n\nIt last printed:\n" + e.Output
	}
	return &Failure{Class: FailureStart, Message: msg}
}

// As lets errors.As read a StartTimeout as a *Failure, the way the service files a turn's error.
func (e *StartTimeout) As(target any) bool {
	if f, ok := target.(**Failure); ok {
		*f = e.Failure()
		return true
	}
	return false
}

func waitText(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%d seconds", int(d.Round(time.Second)/time.Second))
	}
	return d.String()
}

// startOutputMax is the most of a CLI's start-up output a failure carries: enough for the last
// line or two of a sign-in prompt or an update message, too little for a dump.
const startOutputMax = 300

// StartOutput is the end of what a CLI printed while starting, fit to show in a failure: at most
// the last five lines and startOutputMax bytes, starting on a whole line where it can, with
// anything that looks like a secret replaced.
func StartOutput(stderr string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(stderr, "\r\n", "\n"), "\n") {
		if l = strings.TrimRight(stripControl(l), " \t"); strings.TrimSpace(l) != "" {
			lines = append(lines, redact(l))
		}
	}
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > startOutputMax {
		out = out[len(out)-startOutputMax:]
		if i := strings.IndexByte(out, '\n'); i >= 0 && i < len(out)-1 {
			out = out[i+1:] // a whole line rather than the end of one
		} else {
			for !utf8.ValidString(out) && out != "" {
				out = out[1:]
			}
			out = "…" + out
		}
	}
	return out
}

// stripControl drops terminal escapes and other control characters a CLI may print while it
// draws a spinner or a progress bar.
func stripControl(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if r == '\t' || r >= 0x20 && r != 0x7f {
			return r
		}
		return -1
	}, s)
}

var ansiRE = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

var secretRE = []struct {
	re   *regexp.Regexp
	with string
}{
	// A name that says what follows is secret: token=…, "apiKey": "…", password: …
	{regexp.MustCompile(`(?i)([\w.-]*(?:token|secret|passw(?:or)?d|api[_-]?key|apikey|auth(?:orization)?|cookie|credential|session[_-]?key)[\w.-]*["']?\s*[:=]\s*["']?)(?:(?i:bearer|basic)\s+)?[^\s"',;&]+`), "${1}[redacted]"},
	// Authorization: Bearer …
	{regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`), "${1} [redacted]"},
	// A URL's user and password.
	{regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`), "${1}[redacted]@"},
	// Well-known key prefixes: Anthropic, OpenAI, GitHub, Slack, AWS, Google.
	{regexp.MustCompile(`\b(?:sk|pk|rk)-[A-Za-z0-9_-]{8,}|\b(?:ghp|gho|ghu|ghs|ghr|github_pat)_[A-Za-z0-9_]{8,}|\bxox[abprs]-[A-Za-z0-9-]{8,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{20,}`), "[redacted]"},
	// A JSON Web Token.
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`), "[redacted]"},
	// Any other long run of key-like characters with a digit in it.
	{regexp.MustCompile(`\b[A-Za-z0-9+/_=-]*[0-9][A-Za-z0-9+/_=-]*\b`), ""},
}

func redact(line string) string {
	for _, s := range secretRE[:len(secretRE)-1] {
		line = s.re.ReplaceAllString(line, s.with)
	}
	// Long opaque runs (32 or more key characters, with a digit) are keys or hashes, not words.
	return secretRE[len(secretRE)-1].re.ReplaceAllStringFunc(line, func(w string) string {
		if len(w) >= 32 {
			return "[redacted]"
		}
		return w
	})
}
