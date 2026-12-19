// Package enrol signs the machine in: the OAuth 2.0 Device Authorization Grant (RFC 8628)
// against Keycloak, refresh-token rotation for the running daemon, token revocation for
// unenrol, and the control plane's POST /api/v1/devices/enrol. Tokens are never logged.
package enrol

import (
	"bytes"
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

// Endpoints of the issuer.
type Endpoints struct {
	Device, Token, Revoke string
}

// Discover reads the issuer's OpenID configuration, falling back to Keycloak's paths.
func Discover(ctx context.Context, client *http.Client, issuer string) Endpoints {
	issuer = strings.TrimRight(issuer, "/")
	ep := Endpoints{
		Device: issuer + "/protocol/openid-connect/auth/device",
		Token:  issuer + "/protocol/openid-connect/token",
		Revoke: issuer + "/protocol/openid-connect/revoke",
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return ep
	}
	resp, err := client.Do(req)
	if err != nil {
		return ep
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ep
	}
	var doc struct {
		Device string `json:"device_authorization_endpoint"`
		Token  string `json:"token_endpoint"`
		Revoke string `json:"revocation_endpoint"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc) != nil {
		return ep
	}
	if doc.Device != "" {
		ep.Device = doc.Device
	}
	if doc.Token != "" {
		ep.Token = doc.Token
	}
	if doc.Revoke != "" {
		ep.Revoke = doc.Revoke
	}
	return ep
}

// Tokens is a token endpoint answer. Never print it.
type Tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	// Expiry is computed on receipt.
	Expiry time.Time `json:"-"`
}

// OAuthError is an error answer from the authorization server.
type OAuthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
	Status      int    `json:"-"`
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

// ErrRevoked means the refresh token is no longer accepted (invalid_grant): re-enrol.
var ErrRevoked = errors.New("the device's sign-in was revoked or expired: run `outpost-host enrol` again")

func postForm(ctx context.Context, client *http.Client, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		oe := &OAuthError{Status: resp.StatusCode}
		if json.Unmarshal(body, oe) != nil || oe.Code == "" {
			oe.Code = fmt.Sprintf("http_%d", resp.StatusCode)
		}
		return oe
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

// DeviceAuth is the device endpoint's answer.
type DeviceAuth struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// Flow runs the device grant.
type Flow struct {
	Client   *http.Client
	Endpoint Endpoints
	ClientID string
	Scope    string
	// Sleep waits between polls (tests shorten it).
	Sleep func(ctx context.Context, d time.Duration) error
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Start asks for a device code.
func (f *Flow) Start(ctx context.Context) (*DeviceAuth, error) {
	var da DeviceAuth
	err := postForm(ctx, f.Client, f.Endpoint.Device, url.Values{"client_id": {f.ClientID}, "scope": {f.Scope}}, &da)
	if err != nil {
		return nil, fmt.Errorf("device authorization: %w", err)
	}
	if da.DeviceCode == "" || da.UserCode == "" {
		return nil, errors.New("device authorization: incomplete answer")
	}
	return &da, nil
}

// Poll polls the token endpoint per the device answer's interval until the user approves,
// denies, or the code expires. slow_down adds 5 s to the interval (RFC 8628 §3.5).
func (f *Flow) Poll(ctx context.Context, da *DeviceAuth) (*Tokens, error) {
	wait := f.Sleep
	if wait == nil {
		wait = sleep
	}
	interval := time.Duration(da.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	expires := time.Now().Add(time.Duration(max(da.ExpiresIn, 60)) * time.Second)
	for {
		if err := wait(ctx, interval); err != nil {
			return nil, err
		}
		if time.Now().After(expires) {
			return nil, errors.New("the code expired before it was approved: run `outpost-host enrol` again")
		}
		var tok Tokens
		err := postForm(ctx, f.Client, f.Endpoint.Token, url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {da.DeviceCode},
			"client_id":   {f.ClientID},
		}, &tok)
		var oe *OAuthError
		switch {
		case err == nil:
			if tok.AccessToken == "" || tok.RefreshToken == "" {
				return nil, errors.New("token endpoint answered without an access and refresh token (is offline_access granted?)")
			}
			tok.Expiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
			return &tok, nil
		case errors.As(err, &oe) && oe.Code == "authorization_pending":
		case errors.As(err, &oe) && oe.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &oe) && oe.Code == "access_denied":
			return nil, errors.New("the sign-in was denied")
		case errors.As(err, &oe) && oe.Code == "expired_token":
			return nil, errors.New("the code expired before it was approved: run `outpost-host enrol` again")
		default:
			return nil, fmt.Errorf("token endpoint: %w", err)
		}
	}
}

// Refresh exchanges a refresh token. invalid_grant is ErrRevoked.
func Refresh(ctx context.Context, client *http.Client, ep Endpoints, clientID, refreshToken string) (*Tokens, error) {
	var tok Tokens
	err := postForm(ctx, client, ep.Token, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {clientID},
	}, &tok)
	var oe *OAuthError
	if errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "unauthorized_client" || oe.Code == "invalid_client") {
		return nil, ErrRevoked
	}
	if err != nil {
		return nil, fmt.Errorf("token refresh: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("token refresh: no access token in the answer")
	}
	tok.Expiry = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	return &tok, nil
}

// Revoke revokes a refresh token (and with it Keycloak's offline session).
func Revoke(ctx context.Context, client *http.Client, ep Endpoints, clientID, refreshToken string) error {
	return postForm(ctx, client, ep.Revoke, url.Values{
		"token": {refreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {clientID},
	}, nil)
}

// Registration is the body of POST /api/v1/devices/enrol.
//
// It carries the device id, a display name and what the agent runs. The username, home
// directory and capabilities stay on the host and reach trusted clients through host.info.
type Registration struct {
	DeviceID string `json:"deviceId"`
	// Name is what the owner sees in their list of machines before any browser has connected
	// to it. It defaults to the hostname and can be set or left empty at enrolment.
	Name         string `json:"name"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agentVersion"`
}

// Registered is the control plane's answer.
type Registered struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
}

// ErrNotSupported means the control plane has no enrol endpoint (yet).
var ErrNotSupported = errors.New("the control plane does not accept device enrolment yet")

// RefusedError: the control plane will not add this machine with this sign-in (403), and says
// why. Trying again with the same sign-in gets the same answer. It is the sign-in of a machine
// removed from the account (docs/contract.md, section 10a).
type RefusedError struct{ Message string }

func (e *RefusedError) Error() string { return "the control plane refused this machine: " + e.Message }

// Register posts the device to the control plane. Idempotent on deviceId.
func Register(ctx context.Context, client *http.Client, controlPlane, accessToken string, body Registration) (*Registered, error) {
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(controlPlane, "/")+"/api/v1/devices/enrol", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("device enrolment: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented:
		return nil, ErrNotSupported
	case resp.StatusCode == http.StatusForbidden:
		return nil, &RefusedError{Message: strings.TrimSpace(string(raw[:min(len(raw), 500)]))}
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("device enrolment: %s: %s", resp.Status, strings.TrimSpace(string(raw[:min(len(raw), 300)])))
	}
	var out Registered
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("device enrolment: bad answer: %w", err)
	}
	return &out, nil
}

// RefreshStore keeps the rotating refresh token.
type RefreshStore interface {
	Get() (string, error)
	Set(string) error
}

// TokenSource hands out access tokens for the daemon, refreshing (and saving the rotated
// refresh token) as needed.
type TokenSource struct {
	Client   *http.Client
	Endpoint Endpoints
	ClientID string
	Store    RefreshStore

	mu  sync.Mutex
	tok *Tokens
}

// Token returns an access token valid for at least a minute, and its expiry.
func (s *TokenSource) Token(ctx context.Context) (string, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tok != nil && time.Until(s.tok.Expiry) > time.Minute {
		return s.tok.AccessToken, s.tok.Expiry, nil
	}
	refresh, err := s.Store.Get()
	if err != nil {
		return "", time.Time{}, err
	}
	tok, err := Refresh(ctx, s.Client, s.Endpoint, s.ClientID, refresh)
	if err != nil {
		return "", time.Time{}, err
	}
	if tok.RefreshToken != "" && tok.RefreshToken != refresh {
		if err := s.Store.Set(tok.RefreshToken); err != nil {
			return "", time.Time{}, fmt.Errorf("saving the rotated refresh token: %w", err)
		}
	}
	s.tok = tok
	return tok.AccessToken, tok.Expiry, nil
}

// Invalidate drops the cached access token, so the next Token refreshes.
func (s *TokenSource) Invalidate() {
	s.mu.Lock()
	s.tok = nil
	s.mu.Unlock()
}
