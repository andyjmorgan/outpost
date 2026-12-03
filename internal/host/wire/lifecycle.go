package wire

import "regexp"

// Clients can also supply their own session IDs. Only the opaque forms minted
// by Outpost are suitable for the cleartext control socket and lock screen.
var lifecycleSessionID = regexp.MustCompile(`^(?:(?:ses_)?[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}|ses_[[:xdigit:]]{32}|ses_mcp-[[:xdigit:]]{24}|agent_[[:xdigit:]]{64})$`)

func IsOpaqueSessionID(id string) bool { return lifecycleSessionID.MatchString(id) }
