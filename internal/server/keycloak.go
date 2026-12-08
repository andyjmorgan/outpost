package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// KeycloakAdmin uses a service account in the same realm that issues Outpost's bearer tokens.
type KeycloakAdmin struct {
	tokenURL, usersURL, clientID, secret string
	http                                 *http.Client
}

// NewKeycloakAdmin derives both endpoints from the configured OIDC realm. direct, when set, is
// where this server reaches that Keycloak for them: a private address, for a Keycloak whose
// admin API is not served on the issuer's public one. The realm still comes from the issuer.
func NewKeycloakAdmin(issuer, direct, clientID, secret string) (*KeycloakAdmin, error) {
	u, err := keycloakURL(issuer)
	if err != nil {
		return nil, errors.New("invalid Keycloak issuer URL")
	}
	base, realm, ok := strings.Cut(u.Path, "/realms/")
	if !ok || !validAdminSegment(realm) || clientID == "" || secret == "" {
		return nil, errors.New("account deletion requires a /realms/{realm} issuer and both Keycloak admin client credentials")
	}
	if direct != "" {
		if u, err = keycloakURL(direct); err != nil {
			return nil, errors.New("invalid Keycloak admin URL")
		}
		base = u.Path
	}
	u.RawPath = ""
	u.Path = base + "/realms/" + realm + "/protocol/openid-connect/token"
	tokenURL := u.String()
	u.Path = base + "/admin/realms/" + realm + "/users/"
	return &KeycloakAdmin{
		tokenURL: tokenURL, usersURL: u.String(), clientID: clientID, secret: secret,
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// keycloakURL is a plain http(s) address, without its trailing slash.
func keycloakURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("not an http(s) address")
	}
	return u, nil
}

func validAdminSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\%")
}

func (k *KeycloakAdmin) accessToken(ctx context.Context) (string, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {k.clientID}, "client_secret": {k.secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, k.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := k.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Keycloak admin token endpoint returned %d", resp.StatusCode)
	}
	var body struct {
		Token string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil || body.Token == "" {
		return "", errors.New("Keycloak returned no admin access token")
	}
	return body.Token, nil
}

func (k *KeycloakAdmin) deleteUser(ctx context.Context, token, owner string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, k.usersURL+url.PathEscape(owner), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		// A proxy's route-level 404 is not confirmation that the user is gone.
		var body struct{ Error string }
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && strings.EqualFold(body.Error, "User not found") {
			return nil
		}
	}
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("Keycloak user deletion returned %d", resp.StatusCode)
	}
	return nil
}
