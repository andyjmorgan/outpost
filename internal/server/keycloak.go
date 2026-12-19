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
	"sync/atomic"
	"time"
)

// KeycloakAdmin uses a service account in the same realm that issues Outpost's bearer tokens.
type KeycloakAdmin struct {
	tokenURL, usersURL, clientID, secret string
	// adminURL is the realm's admin API, ending in a slash.
	adminURL string
	http     *http.Client
	// HostClientID is the host agents' client (outpost-host), whose offline sessions
	// EndHostSession reads. HostClientUUID is Keycloak's internal id for it; when empty it is
	// looked up once, which needs the service account to be allowed to list clients.
	HostClientID, HostClientUUID string
	hostUUID                     atomic.Pointer[string]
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
	usersURL := u.String()
	u.Path = base + "/admin/realms/" + realm + "/"
	return &KeycloakAdmin{
		tokenURL: tokenURL, usersURL: usersURL, adminURL: u.String(), clientID: clientID, secret: secret,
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

// What EndHostSession found.
type sessionOutcome int

const (
	// sessionGone: Keycloak no longer has the session, or has just ended it.
	sessionGone sessionOutcome = iota
	// sessionShared: another client is in the session; it was left alone.
	sessionShared
)

// EndHostSession ends user's offline session sid, unless a client other than the host
// agents' is in it. A session Keycloak does not have counts as ended.
func (k *KeycloakAdmin) EndHostSession(ctx context.Context, user, sid string) (sessionOutcome, error) {
	if !validAdminSegment(user) || !validAdminSegment(sid) {
		return sessionGone, errors.New("not a Keycloak user or session id")
	}
	token, err := k.accessToken(ctx)
	if err != nil {
		return sessionGone, err
	}
	hostUUID, err := k.hostClientUUID(ctx, token)
	if err != nil {
		return sessionGone, err
	}
	var sessions []struct {
		ID      string            `json:"id"`
		Clients map[string]string `json:"clients"`
	}
	var missing *keycloakMissing
	err = k.getJSON(ctx, token, k.usersURL+url.PathEscape(user)+"/offline-sessions/"+url.PathEscape(hostUUID), &sessions)
	switch {
	case errors.As(err, &missing) && missing.about("user"):
		// The account was deleted: every session of it went with it.
		return sessionGone, nil
	case err != nil:
		return sessionGone, fmt.Errorf("reading the user's host sessions: %w", err)
	}
	found := false
	for _, s := range sessions {
		if s.ID != sid {
			continue
		}
		found = true
		for id := range s.Clients {
			if id != hostUUID {
				return sessionShared, nil
			}
		}
	}
	if !found {
		return sessionGone, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, k.adminURL+"sessions/"+url.PathEscape(sid)+"?isOffline=true", nil)
	if err != nil {
		return sessionGone, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := k.http.Do(req)
	if err != nil {
		return sessionGone, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return sessionGone, nil
	case resp.StatusCode == http.StatusNotFound && readMissing(resp).about("session"):
		// Ended between the read and the delete (it idled out, or another process ended it).
		return sessionGone, nil
	}
	return sessionGone, fmt.Errorf("Keycloak session deletion returned %d", resp.StatusCode)
}

// keycloakMissing is a 404 from Keycloak, with the error it gave.
type keycloakMissing struct{ error string }

func (m *keycloakMissing) Error() string { return "Keycloak returned 404: " + m.error }

// about reports whether Keycloak itself said what was not found. A proxy's route-level 404
// says nothing of the kind, and is not taken as confirmation.
func (m *keycloakMissing) about(what string) bool {
	e := strings.ToLower(m.error)
	return strings.Contains(e, what) && strings.Contains(e, "not found")
}

func readMissing(resp *http.Response) *keycloakMissing {
	var body struct{ Error string }
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	return &keycloakMissing{body.Error}
}

// hostClientUUID is the host agents' client's internal id: the one configured, or looked up.
func (k *KeycloakAdmin) hostClientUUID(ctx context.Context, token string) (string, error) {
	if k.HostClientUUID != "" {
		return k.HostClientUUID, nil
	}
	if p := k.hostUUID.Load(); p != nil {
		return *p, nil
	}
	if k.HostClientID == "" {
		return "", errors.New("no host client configured")
	}
	var clients []struct {
		ID       string `json:"id"`
		ClientID string `json:"clientId"`
	}
	if err := k.getJSON(ctx, token, k.adminURL+"clients?clientId="+url.QueryEscape(k.HostClientID), &clients); err != nil {
		return "", fmt.Errorf("looking up the host client (give the service account view-clients, or set OUTPOST_KEYCLOAK_HOST_CLIENT_UUID): %w", err)
	}
	for _, c := range clients {
		if c.ClientID == k.HostClientID && validAdminSegment(c.ID) {
			id := c.ID
			k.hostUUID.Store(&id)
			return id, nil
		}
	}
	return "", fmt.Errorf("Keycloak has no client %q", k.HostClientID)
}

func (k *KeycloakAdmin) getJSON(ctx context.Context, token, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
	case http.StatusNotFound:
		return readMissing(resp)
	}
	return fmt.Errorf("Keycloak returned %d", resp.StatusCode)
}
