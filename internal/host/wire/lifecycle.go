package wire

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clients can also supply their own session IDs. Only the opaque forms minted
// by Outpost are suitable for the cleartext control socket and lock screen.
var lifecycleSessionID = regexp.MustCompile(`^(?:(?:ses_)?[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}|ses_[[:xdigit:]]{32}|ses_mcp-[[:xdigit:]]{24}|agent_[[:xdigit:]]{64})$`)

func IsOpaqueSessionID(id string) bool { return lifecycleSessionID.MatchString(id) }

var lifecycleRequestID = regexp.MustCompile(`^req_[[:xdigit:]]{32}$`)

func IsOpaqueRequestID(id string) bool { return lifecycleRequestID.MatchString(id) }

// ValidatePushMessage applies the same lock-screen text limit at the tool and relay boundaries.
func ValidatePushMessage(message *string) error {
	if message != nil && (strings.TrimSpace(*message) == "" || utf8.RuneCountInString(*message) > 200 ||
		strings.IndexFunc(*message, unicode.IsControl) >= 0 || strings.ContainsAny(*message, "\u2028\u2029")) {
		return errors.New("message must be a single line of 1 to 200 characters")
	}
	return nil
}

// Limits on who a push says sent it. The relay checks them; the agent trims to them first.
const (
	PushAgentNameMax = 64  // characters
	PushAgentIconMax = 512 // bytes
)

// ValidatePushAgent checks the sender a host.notifyOperator names for the push's title and
// image: a single line of 1 to 64 characters, and an absolute https URL of at most 512 bytes
// with a host and no user name or password. An icon needs a name.
//
// Any https host is accepted. The relay never fetches the icon; the phone does, under its own
// limits (https only, a size cap and a short timeout, the plain alert on any failure). The
// URL is the one the owner gave their agent, which every client already loads from wherever
// it is, so a list of hosts would add nothing but break agents whose icons live elsewhere.
func ValidatePushAgent(name, icon *string) error {
	if name != nil && (strings.TrimSpace(*name) == "" || utf8.RuneCountInString(*name) > PushAgentNameMax || !utf8.ValidString(*name) ||
		strings.IndexFunc(*name, unicode.IsControl) >= 0 || strings.ContainsAny(*name, "\u2028\u2029")) {
		return errors.New("agent name must be a single line of 1 to 64 characters")
	}
	if icon == nil {
		return nil
	}
	if name == nil {
		return errors.New("an agent icon needs an agent name")
	}
	if !PushIconURL(*icon) {
		return errors.New("agent icon must be an https URL of at most 512 bytes")
	}
	return nil
}

// PushIconURL reports whether an icon URL may go on a push (ValidatePushAgent).
func PushIconURL(raw string) bool {
	if raw == "" || len(raw) > PushAgentIconMax || strings.IndexFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}

// PushAgentName fits a name to the push limit: one line, trimmed, at most 64 characters.
// Empty when nothing is left.
func PushAgentName(name string) string {
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if !utf8.ValidString(name) {
		name = strings.ToValidUTF8(name, "")
	}
	if r := []rune(name); len(r) > PushAgentNameMax {
		name = strings.TrimSpace(string(r[:PushAgentNameMax-1])) + "…"
	}
	return name
}
