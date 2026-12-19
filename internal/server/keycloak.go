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
	"sync"
	"time"
)

// KeycloakAdmin uses a service account in the same realm that issues Outpost's bearer tokens.
type KeycloakAdmin struct {
	tokenURL, usersURL, clientID, secret string
	http                                 *http.Client

	// HostClientID is the client machines sign in with, and HostClientUUID Keycloak's own id
	// for it (the id in its admin address, not the client id). Ending a removed machine's
	// session needs the second; when it is empty it is looked up by the first, which the
	// service account may only do with view-clients.
	HostClientID, HostClientUUID string
	uuidMu                       sync.Mutex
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

// What asking Keycloak to end a session came to.
const (
	// sessionGone: Keycloak no longer has the session, because this call ended it or it was
	// gone already.
	sessionGone = iota
	// sessionShared: another client is in the session, so it was left.
	sessionShared
)

// adminURL is an address under this realm's admin API. usersURL ends in "users/".
func (k *KeycloakAdmin) adminURL(path string) string {
	return strings.TrimSuffix(k.usersURL, "users/") + path
}

func (k *KeycloakAdmin) admin(ctx context.Context, token, method, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return k.http.Do(req)
}

// hostClient is Keycloak's own id for the client machines sign in with.
func (k *KeycloakAdmin) hostClient(ctx context.Context, token string) (string, error) {
	k.uuidMu.Lock()
	defer k.uuidMu.Unlock()
	if k.HostClientUUID != "" {
		return k.HostClientUUID, nil
	}
	if k.HostClientID == "" {
		return "", errors.New("the host client is not configured")
	}
	resp, err := k.admin(ctx, token, http.MethodGet, k.adminURL("clients?clientId="+url.QueryEscape(k.HostClientID)))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("looking up the host client returned %d: set OUTPOST_KEYCLOAK_HOST_CLIENT_UUID, or give the service account view-clients", resp.StatusCode)
	}
	var clients []struct {
		ID       string `json:"id"`
		ClientID string `json:"clientId"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&clients); err != nil {
		return "", err
	}
	for _, c := range clients {
		if c.ClientID == k.HostClientID && validAdminSegment(c.ID) {
			k.HostClientUUID = c.ID
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("Keycloak has no client %q", k.HostClientID)
}

// endOfflineSession ends owner's offline session, the one a machine's refresh token belongs to,
// unless a client other than the machines' is in it too. It reads the session from the owner's
// own list first, so a session id is only ever ended for the account it was recorded under.
func (k *KeycloakAdmin) endOfflineSession(ctx context.Context, owner, session string) (int, error) {
	if !validAdminSegment(owner) || !validSession(session) {
		return 0, errors.New("not a session of a Keycloak user")
	}
	token, err := k.accessToken(ctx)
	if err != nil {
		return 0, err
	}
	client, err := k.hostClient(ctx, token)
	if err != nil {
		return 0, err
	}
	resp, err := k.admin(ctx, token, http.MethodGet, k.usersURL+url.PathEscape(owner)+"/offline-sessions/"+url.PathEscape(client))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		// The user is gone, and their sessions with them. A proxy's 404 is not that.
		var body struct{ Error string }
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && strings.EqualFold(body.Error, "User not found") {
			return sessionGone, nil
		}
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("reading the user's Keycloak sessions returned %d", resp.StatusCode)
	}
	var sessions []struct {
		ID      string            `json:"id"`
		Clients map[string]string `json:"clients"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&sessions); err != nil {
		return 0, err
	}
	found := false
	for _, s := range sessions {
		if s.ID != session {
			continue
		}
		found = true
		for id := range s.Clients {
			if id != client {
				return sessionShared, nil
			}
		}
	}
	if !found {
		return sessionGone, nil
	}
	del, err := k.admin(ctx, token, http.MethodDelete, k.adminURL("sessions/"+url.PathEscape(session)+"?isOffline=true"))
	if err != nil {
		return 0, err
	}
	defer del.Body.Close()
	// Not found: it ended between the two calls.
	if del.StatusCode != http.StatusNoContent && del.StatusCode != http.StatusNotFound {
		return 0, fmt.Errorf("ending the Keycloak session returned %d", del.StatusCode)
	}
	return sessionGone, nil
}
