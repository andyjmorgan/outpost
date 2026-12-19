package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Authenticator turns a bearer token into an owner: an opaque subject identifier. A browser
// reaches a host only when both belong to the same owner.
type Authenticator interface {
	// HostToken validates a token presented by a host agent.
	HostToken(ctx context.Context, token string) (owner string, err error)
	// ClientToken validates a token presented by the web client.
	ClientToken(ctx context.Context, token string) (owner string, err error)
	// RelayToken validates a token for listing machines, opening a socket and reading the
	// Outpost MCP setting or GitHub repository/branch lists: the web client's, or another
	// client's when the server accepts them (the MCP service). No account changes. A token
	// ClientToken refuses and this accepts is another client's: it lists GitHub only while the
	// account allows Outpost MCP, and its sockets never count as a person using an app.
	RelayToken(ctx context.Context, token string) (owner string, err error)
	// Public is what the web client needs to start a sign-in (served without authentication).
	Public() PublicConfig
}

// PublicConfig tells the web client how to sign in.
type PublicConfig struct {
	// Dev means there is no sign-in at all (loopback development server).
	Dev      bool   `json:"dev"`
	Issuer   string `json:"issuer,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	// The browser navigates to these two; it never fetches from the identity provider.
	AuthorizationEndpoint string `json:"authorizationEndpoint,omitempty"`
	EndSessionEndpoint    string `json:"endSessionEndpoint,omitempty"`
}

// TokenExchanger is an Authenticator whose identity provider the browser should not call
// directly. The provider may sit on a private address while this server is public, and
// browsers block a public page from making background requests to a private one. So the web
// client posts its code and refresh exchanges here, and the server forwards them unchanged.
// The server learns nothing new: the same tokens arrive as bearers on every API call.
type TokenExchanger interface {
	ExchangeToken(ctx context.Context, form url.Values) (status int, body []byte, err error)
}

// DevAuth accepts everyone as one owner. cmd/outpost only allows it on a loopback listener.
type DevAuth struct{}

func (DevAuth) HostToken(context.Context, string) (string, error)   { return "dev", nil }
func (DevAuth) ClientToken(context.Context, string) (string, error) { return "dev", nil }
func (DevAuth) RelayToken(context.Context, string) (string, error)  { return "dev", nil }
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
	// OtherClients accepts user tokens issued to any client but the host agents' one, for
	// listing machines, opening sockets, reading the MCP setting and GitHub discovery (RelayToken). The MCP service forwards claude.ai's
	// token, and claude.ai registers its client on the fly, so its id is not known in advance.
	// Routing is all such a token buys: a machine still only talks to a key it trusts, and account
	// changes (removing a machine, preferences) stay with the web client.
	OtherClients bool

	verifier   *oidc.IDTokenVerifier
	authURL    string
	tokenURL   string
	endSession string
	http       *http.Client
}

// NewOIDCAuth discovers the issuer's keys. The context is kept for key refreshes, so pass one
// that lives as long as the server.
func NewOIDCAuth(ctx context.Context, issuer, audience, webClientID, hostClientID string) (*OIDCAuth, error) {
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discovering %s: %w", issuer, err)
	}
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	_ = provider.Claims(&extra)
	return &OIDCAuth{Issuer: issuer, Audience: audience, WebClientID: webClientID, HostClientID: hostClientID,
		verifier: provider.Verifier(&oidc.Config{ClientID: audience}),
		authURL:  provider.Endpoint().AuthURL, tokenURL: provider.Endpoint().TokenURL, endSession: extra.EndSession,
		http: &http.Client{Timeout: 15 * time.Second}}, nil
}

// accessTokenType is the typ claim Keycloak puts in an access token.
const accessTokenType = "Bearer"

func (a *OIDCAuth) verify(ctx context.Context, token, client string) (string, error) {
	return a.verifyAny(ctx, token, func(azp string) bool { return azp == client }, client)
}

func (a *OIDCAuth) verifyAny(ctx context.Context, token string, ok func(azp string) bool, client string) (string, error) {
	t, err := a.verified(ctx, token, ok, client)
	if err != nil {
		return "", err
	}
	return t.Subject, nil
}

// verified is the checked token itself, for a caller that reads more than its subject.
func (a *OIDCAuth) verified(ctx context.Context, token string, ok func(azp string) bool, client string) (*oidc.IDToken, error) {
	if token == "" {
		return nil, errors.New("no token")
	}
	t, err := a.verifier.Verify(ctx, token)
	if err != nil {
		return nil, err
	}
	var claims struct {
		Azp string `json:"azp"`
		Typ string `json:"typ"`
	}
	if err := t.Claims(&claims); err != nil {
		return nil, err
	}
	// Every caller here presents an access token. The browser hands its identity token to a
	// machine when pairing, and that token carries the web client's id as both audience and
	// azp, so without this check a machine could replay it here as the user. Keycloak names
	// the kind in typ: "Bearer" for access tokens, "ID" and "Refresh" for the others. A token
	// that names another kind is refused. One that names none is let through: an identity or
	// refresh token always says what it is, while some Keycloak settings trim typ from access
	// tokens, and refusing those would lock every browser and machine out at once.
	if claims.Typ != "" && claims.Typ != accessTokenType {
		return nil, fmt.Errorf("token is of type %q, not an access token", claims.Typ)
	}
	if !ok(claims.Azp) {
		return nil, fmt.Errorf("token was issued to %q, not %q", claims.Azp, client)
	}
	if t.Subject == "" {
		return nil, errors.New("token has no subject")
	}
	return t, nil
}

func (a *OIDCAuth) HostToken(ctx context.Context, token string) (string, error) {
	return a.verify(ctx, token, a.HostClientID)
}

// HostSignIn is HostToken, with the identity provider's session the token belongs to (its sid
// claim) and when the token was issued.
func (a *OIDCAuth) HostSignIn(ctx context.Context, token string) (HostSignIn, error) {
	t, err := a.verified(ctx, token, func(azp string) bool { return azp == a.HostClientID }, a.HostClientID)
	if err != nil {
		return HostSignIn{}, err
	}
	var claims struct {
		Sid string `json:"sid"`
	}
	_ = t.Claims(&claims)
	return HostSignIn{Owner: t.Subject, Session: claims.Sid, IssuedAt: t.IssuedAt}, nil
}

func (a *OIDCAuth) ClientToken(ctx context.Context, token string) (string, error) {
	return a.verify(ctx, token, a.WebClientID)
}

func (a *OIDCAuth) RelayToken(ctx context.Context, token string) (string, error) {
	if a.OtherClients {
		return a.verifyAny(ctx, token, func(azp string) bool { return azp != "" && azp != a.HostClientID }, a.WebClientID)
	}
	return a.verify(ctx, token, a.WebClientID)
}

func (a *OIDCAuth) Public() PublicConfig {
	return PublicConfig{Issuer: a.Issuer, ClientID: a.WebClientID, AuthorizationEndpoint: a.authURL, EndSessionEndpoint: a.endSession}
}

// ExchangeToken forwards the web client's code or refresh exchange to the issuer's token
// endpoint. Only the public web client's own two grants pass; this is not a general proxy.
func (a *OIDCAuth) ExchangeToken(ctx context.Context, form url.Values) (int, []byte, error) {
	grant := form.Get("grant_type")
	if form.Get("client_id") != a.WebClientID || (grant != "authorization_code" && grant != "refresh_token") {
		return http.StatusBadRequest, []byte(`{"error":"unsupported_grant_type"}`), nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, err
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return h[7:]
	}
	return ""
}
