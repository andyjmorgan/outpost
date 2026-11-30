package peer

import (
	"context"
	"errors"

	"github.com/coreos/go-oidc/v3/oidc"
)

// OIDCVerifier checks identity tokens against the issuer directly. The machine fetches the
// issuer's signing keys itself, over TLS, so nothing the control plane says is taken on trust.
type OIDCVerifier struct {
	issuer   string
	clientID string
	base     context.Context
	verifier *oidc.IDTokenVerifier
}

// NewOIDCVerifier returns a verifier for tokens the issuer gave to clientID (the web client).
// Discovery happens on first use, so the agent starts even when the issuer is unreachable.
func NewOIDCVerifier(ctx context.Context, issuer, clientID string) *OIDCVerifier {
	return &OIDCVerifier{issuer: issuer, clientID: clientID, base: ctx}
}

func (v *OIDCVerifier) Verify(ctx context.Context, idToken string) (Identity, error) {
	if idToken == "" {
		return Identity{}, errors.New("no token")
	}
	if v.verifier == nil {
		// The provider keeps its context for key refreshes, so it gets the long-lived one.
		provider, err := oidc.NewProvider(v.base, v.issuer)
		if err != nil {
			return Identity{}, err
		}
		v.verifier = provider.Verifier(&oidc.Config{ClientID: v.clientID})
	}
	t, err := v.verifier.Verify(ctx, idToken)
	if err != nil {
		return Identity{}, err
	}
	var claims struct {
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
		Azp      string `json:"azp"`
		Typ      string `json:"typ"`
	}
	_ = t.Claims(&claims)
	// Only the web client's own identity token trusts a browser. Another OAuth client can hold a
	// token whose audience includes the web client's id (an audience mapper) and whose nonce it
	// chose; its azp names it. An access token (Keycloak's typ "Bearer") is not an identity token.
	if claims.Azp != "" && claims.Azp != v.clientID {
		return Identity{}, errors.New("token was issued to another client")
	}
	if claims.Typ != "" && claims.Typ != "ID" {
		return Identity{}, errors.New("not an identity token")
	}
	name := claims.Name
	if name == "" {
		name = claims.Username
	}
	if t.Subject == "" || t.Nonce == "" {
		return Identity{}, errors.New("token has no subject or nonce")
	}
	return Identity{Subject: t.Subject, Nonce: t.Nonce, Name: name}, nil
}
