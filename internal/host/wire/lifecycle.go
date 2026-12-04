package wire

import (
	"errors"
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
