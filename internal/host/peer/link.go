package peer

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Pairing is what a pairing link (or QR code) carries from the host to a client: the host to
// talk to, the host key to pin, and a single-use token.
type Pairing struct {
	V       int    `json:"v"`
	HostID  string `json:"hostId"`
	HostKey string `json:"hostKey"` // hex
	Token   string `json:"token"`
}

// PairingLink puts the pairing in the URL fragment, which browsers do not send to servers.
func PairingLink(webBase, hostID string, hostKey []byte, token string) string {
	data, _ := json.Marshal(Pairing{V: 1, HostID: hostID, HostKey: hex.EncodeToString(hostKey), Token: token})
	return strings.TrimRight(webBase, "/") + "/#pair=" + base64.RawURLEncoding.EncodeToString(data)
}
