package enrol

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Subject reads the account a token was issued to. The token is this machine's own, received
// from the issuer over TLS, so it is read, not verified.
func Subject(accessToken string) string {
	parts := strings.Split(accessToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(payload, &claims)
	return claims.Sub
}
