package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Authenticator turns a bearer token into an owner: an opaque subject identifier. A browser
// reaches a host only when both belong to the same owner.
type Authenticator interface {
	// HostToken validates a token presented by a host agent.
	HostToken(ctx context.Context, token string) (owner string, err error)
	// ClientToken validates a token presented by a browser or other client.
	ClientToken(ctx context.Context, token string) (owner string, err error)
	// Public is what the web client needs to start a sign-in (served without authentication).
	Public() PublicConfig
}

// PublicConfig tells the web client how to sign in.
type PublicConfig struct {
	// Dev means there is no sign-in at all (loopback development server).
	Dev      bool   `json:"dev"`
	Issuer   string `json:"issuer,omitempty"`
	ClientID string `json:"clientId,omitempty"`
}

// DevAuth accepts everyone as one owner. cmd/outpost only allows it on a loopback listener.
type DevAuth struct{}

func (DevAuth) HostToken(context.Context, string) (string, error)   { return "dev", nil }
func (DevAuth) ClientToken(context.Context, string) (string, error) { return "dev", nil }
func (DevAuth) Public() PublicConfig                                { return PublicConfig{Dev: true} }

// OIDCAuth validates access tokens from one OpenID Connect issuer (Keycloak in the lab).
// A token must be signed by the issuer, unexpired, carry Audience in aud, and have been
// issued to the right client: hosts and browsers use different clients, so a token taken
// from one cannot be replayed as the other.
type OIDCAuth struct {
	Issuer       string
	Audience     string
	WebClientID  string
	HostClientID string

	verifier *oidc.IDTokenVerifier
}

// NewOIDCAuth discovers the issuer's keys. The context is kept for key refreshes, so pass one
// that lives as long as the server.
func NewOIDCAuth(ctx context.Context, issuer, audience, webClientID, hostClientID string) (*OIDCAuth, error) {
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering %s: %w", issuer, err)
	}
	return &OIDCAuth{Issuer: issuer, Audience: audience, WebClientID: webClientID, HostClientID: hostClientID,
		verifier: provider.Verifier(&oidc.Config{ClientID: audience})}, nil
}

func (a *OIDCAuth) verify(ctx context.Context, token, client string) (string, error) {
	if token == "" {
		return "", errors.New("no token")
	}
	t, err := a.verifier.Verify(ctx, token)
	if err != nil {
		return "", err
	}
	var claims struct {
		Azp string `json:"azp"`
	}
	if err := t.Claims(&claims); err != nil {
		return "", err
	}
	if claims.Azp != client {
		return "", fmt.Errorf("token was issued to %q, not %q", claims.Azp, client)
	}
	if t.Subject == "" {
		return "", errors.New("token has no subject")
	}
	return t.Subject, nil
}

func (a *OIDCAuth) HostToken(ctx context.Context, token string) (string, error) {
	return a.verify(ctx, token, a.HostClientID)
}

func (a *OIDCAuth) ClientToken(ctx context.Context, token string) (string, error) {
	return a.verify(ctx, token, a.WebClientID)
}

func (a *OIDCAuth) Public() PublicConfig {
	return PublicConfig{Issuer: a.Issuer, ClientID: a.WebClientID}
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return h[7:]
	}
	return ""
}
