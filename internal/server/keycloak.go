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

// NewKeycloakAdmin derives both endpoints from the configured OIDC realm.
func NewKeycloakAdmin(issuer, clientID, secret string) (*KeycloakAdmin, error) {
	u, err := url.Parse(strings.TrimSuffix(issuer, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("invalid Keycloak issuer URL")
	}
	base, realm, ok := strings.Cut(u.Path, "/realms/")
	if !ok || !validAdminSegment(realm) || clientID == "" || secret == "" {
		return nil, errors.New("account deletion requires a /realms/{realm} issuer and both Keycloak admin client credentials")
	}
	tokenURL := u.String() + "/protocol/openid-connect/token"
	u.Path = base + "/admin/realms/" + realm + "/users/"
	u.RawPath = ""
	return &KeycloakAdmin{
		tokenURL: tokenURL, usersURL: u.String(), clientID: clientID, secret: secret,
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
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
