package server

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// GitHub connects an account to a GitHub OAuth app. The server keeps the account's access
// token: the web client lists repositories and branches through it, and a machine asks for it
// (github.token on its control socket) when it clones a repository a session starts from.
// The browser never sees the token.
type GitHub struct {
	ClientID, ClientSecret string
	// CallbackURL is where GitHub sends the browser back (/api/v1/github/callback on this
	// server). Empty derives it from the request.
	CallbackURL string
	// Web and API default to github.com and api.github.com (tests point them elsewhere).
	Web, API string
	Client   *http.Client
}

// GitHubAccount is one account's connection.
type GitHubAccount struct {
	Login        string     `json:"login"`
	Token        string     `json:"-"` // Empty after GitHub rejects the sign-in.
	RefreshToken string     `json:"-"`
	ExpiresAt    *time.Time `json:"-"`
	Scope        string     `json:"scope"`
	ConnectedAt  time.Time  `json:"connectedAt"`
}

// GitHubStore keeps one connection per account.
type GitHubStore interface {
	GitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error)
	SetGitHubAccount(ctx context.Context, owner string, a *GitHubAccount) error
	// Serialize exchanging a new grant and saving it with account deletion.
	ConnectGitHubAccount(ctx context.Context, owner string, connect func() (*GitHubAccount, error)) error
	RemoveGitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error)
	// Serialize changes to an existing token. If another request replaced it, return the
	// current account without calling change. A disconnect must never recreate the row.
	ChangeGitHubCredentials(ctx context.Context, owner, token string, change func(*GitHubAccount) error) (*GitHubAccount, error)
}

// githubScope lets the token read and clone the account's private repositories, and push.
const githubScope = "repo"

const (
	githubStateCookie = "outpost_github_state"
	githubStateTTL    = 10 * time.Minute
)

var githubRepoName = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}/[A-Za-z0-9._-]{1,100}$`)

// ValidGitHubRepo says whether s is an owner/name GitHub would accept.
func ValidGitHubRepo(s string) bool {
	if !githubRepoName.MatchString(s) {
		return false
	}
	_, name, _ := strings.Cut(s, "/")
	return name != "." && name != ".." && !strings.EqualFold(name, ".git")
}

func (g *GitHub) web() string { return strings.TrimRight(cmp.Or(g.Web, "https://github.com"), "/") }
func (g *GitHub) api() string { return strings.TrimRight(cmp.Or(g.API, "https://api.github.com"), "/") }
func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (s *Server) githubStore() GitHubStore {
	store, _ := s.Devices.(GitHubStore)
	return store
}

func (s *Server) registerGitHub(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/github", s.githubStatus)
	mux.HandleFunc("POST /api/v1/github/authorize", s.githubAuthorize)
	mux.HandleFunc("GET /api/v1/github/callback", s.githubCallback)
	mux.HandleFunc("DELETE /api/v1/github", s.githubDisconnect)
	mux.HandleFunc("GET /api/v1/github/repos", s.githubListing(s.githubRepos))
	mux.HandleFunc("GET /api/v1/github/branches", s.githubListing(s.githubBranches))
	mux.HandleFunc("GET /api/v1/github/git/{owner}/{repo}/info/refs", s.githubGit)
	mux.HandleFunc("POST /api/v1/github/git/{owner}/{repo}/git-upload-pack", s.githubGit)
}

// githubStatus says whether the server has an OAuth app and whether the account connected it.
func (s *Server) githubStatus(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	out := map[string]any{"available": s.GitHub != nil && s.githubStore() != nil, "connected": false}
	if out["available"] == true {
		// Preferences verifies on open, including sign-ins saved before Outpost tracked
		// expiry. The New session dialog can check availability without contacting GitHub.
		if r.URL.Query().Get("verify") == "1" {
			ctx := r.Context()
			err := s.withGitHubToken(ctx, owner, func(token string) error {
				return s.GitHub.get(ctx, token, "/user", &struct{}{})
			})
			if err != nil && !errors.Is(err, errGitHubNotConnected) && !errors.Is(err, errGitHubUnauthorized) {
				s.logf("github: verifying a connection: %v", err)
				out["verificationUnavailable"] = true
			}
		}
		a, err := s.githubStore().GitHubAccount(r.Context(), owner)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		if a != nil {
			out["connected"], out["login"], out["connectedAt"] = a.Token != "", a.Login, a.ConnectedAt
			if a.Token == "" {
				out["needsReconnect"] = true
			}
		}
	}
	writeJSON(w, out)
}

// githubState is signed with the app's secret, so it needs no server-side record and works on
// any replica. It names the account the connection is for and a nonce that must match a cookie
// set on the browser that asked: a link to GitHub carrying someone else's state cannot attach
// the victim's GitHub account to theirs.
func (g *GitHub) state(owner, nonce string, exp time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(exp.Unix(), 10) + "\x00" + nonce + "\x00" + owner))
	return payload + "." + g.sign(payload)
}

func (g *GitHub) sign(payload string) string {
	mac := hmac.New(sha256.New, []byte("outpost github state\x00"+g.ClientSecret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (g *GitHub) checkState(state, nonce string, now time.Time) (string, bool) {
	payload, sig, ok := strings.Cut(state, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(g.sign(payload))) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", false
	}
	parts := strings.SplitN(string(raw), "\x00", 3)
	if len(parts) != 3 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || now.Unix() > exp || nonce == "" || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(nonce)) != 1 {
		return "", false
	}
	return parts[2], true
}

func (s *Server) githubCallbackURL(r *http.Request) string {
	if s.GitHub.CallbackURL != "" {
		return s.GitHub.CallbackURL
	}
	scheme := "https"
	if r.TLS == nil && (s.Auth.Public().Dev || r.Header.Get("X-Forwarded-Proto") == "http") {
		scheme = "http"
	}
	return scheme + "://" + r.Host + "/api/v1/github/callback"
}

// githubAuthorize starts a connection: it sets the state cookie and returns the GitHub URL the
// browser goes to next. It is a POST with the bearer token, so only the signed-in web client
// can start one.
func (s *Server) githubAuthorize(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	if s.GitHub == nil || s.githubStore() == nil {
		http.Error(w, "GitHub is not set up on this server", http.StatusNotImplemented)
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	nonce := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: githubStateCookie, Value: nonce, Path: "/api/v1/github/callback",
		MaxAge: int(githubStateTTL / time.Second), HttpOnly: true, Secure: r.TLS != nil || !s.Auth.Public().Dev, SameSite: http.SameSiteLaxMode})
	q := url.Values{"client_id": {s.GitHub.ClientID}, "redirect_uri": {s.githubCallbackURL(r)}, "scope": {githubScope},
		"state": {s.GitHub.state(owner, nonce, time.Now().Add(githubStateTTL))}, "allow_signup": {"false"}}
	writeJSON(w, map[string]string{"url": s.GitHub.web() + "/login/oauth/authorize?" + q.Encode()})
}

// githubCallback finishes a connection and sends the browser back to Preferences, with
// ?github=connected or ?github=<reason>.
func (s *Server) githubCallback(w http.ResponseWriter, r *http.Request) {
	back := func(result string) {
		http.SetCookie(w, &http.Cookie{Name: githubStateCookie, Path: "/api/v1/github/callback", MaxAge: -1})
		http.Redirect(w, r, "/preferences?github="+url.QueryEscape(result), http.StatusSeeOther)
	}
	if s.GitHub == nil || s.githubStore() == nil {
		back("unavailable")
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		back("denied")
		return
	}
	cookie, _ := r.Cookie(githubStateCookie)
	nonce := ""
	if cookie != nil {
		nonce = cookie.Value
	}
	owner, ok := s.GitHub.checkState(q.Get("state"), nonce, time.Now())
	if !ok || q.Get("code") == "" {
		back("expired")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	err := s.githubStore().ConnectGitHubAccount(ctx, owner, func() (*GitHubAccount, error) {
		a, err := s.GitHub.exchange(ctx, url.Values{"code": {q.Get("code")}, "redirect_uri": {s.githubCallbackURL(r)}})
		if err != nil {
			return nil, err
		}
		var user struct {
			Login string `json:"login"`
		}
		if err := s.GitHub.get(ctx, a.Token, "/user", &user); err != nil {
			return nil, err
		}
		if user.Login == "" {
			return nil, errors.New("GitHub returned no login")
		}
		a.Login, a.ConnectedAt = user.Login, time.Now().UTC()
		return a, nil
	})
	if err != nil {
		s.logf("github: connecting an account: %v", err)
		back("failed")
		return
	}
	back("connected")
}

func (g *GitHub) exchange(ctx context.Context, form url.Values) (*GitHubAccount, error) {
	form.Set("client_id", g.ClientID)
	form.Set("client_secret", g.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.web()+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken  string `json:"access_token"`
		Scope        string `json:"scope"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return nil, err
	}
	if (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) &&
		(body.Error == "bad_refresh_token" || body.Error == "invalid_grant") {
		return nil, errGitHubUnauthorized
	}
	if resp.StatusCode != http.StatusOK || body.Error != "" || body.AccessToken == "" {
		return nil, fmt.Errorf("token exchange failed (status %d)", resp.StatusCode)
	}
	a := &GitHubAccount{Token: body.AccessToken, RefreshToken: body.RefreshToken, Scope: body.Scope}
	if body.ExpiresIn > 0 {
		expires := time.Now().Add(time.Duration(body.ExpiresIn) * time.Second)
		a.ExpiresAt = &expires
	}
	return a, nil
}

// errGitHubUnauthorized: GitHub refused the stored token (revoked or expired).
var errGitHubUnauthorized = errors.New("github refused the token")

func (g *GitHub) get(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errGitHubUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github %s: status %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

// githubDisconnect forgets the account's token and asks GitHub to revoke it.
func (s *Server) githubDisconnect(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	store := s.githubStore()
	if s.GitHub == nil || store == nil {
		writeJSON(w, map[string]bool{"revoked": true})
		return
	}
	a, err := store.RemoveGitHubAccount(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	// Outpost forgets the token either way; when GitHub could not revoke it, the person is told
	// to remove the grant on GitHub themselves.
	revoked := true
	if a != nil && a.Token == "" {
		revoked = false // We no longer have a usable token for revocation.
	} else if a != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.GitHub.revoke(ctx, a.Token); err != nil {
			s.logf("github: revoking a token: %v", err)
			revoked = false
		}
	}
	writeJSON(w, map[string]bool{"revoked": revoked})
}

func (g *GitHub) revoke(ctx context.Context, token string) error {
	body, _ := json.Marshal(map[string]string{"access_token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, g.api()+"/applications/"+url.PathEscape(g.ClientID)+"/grant", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.SetBasicAuth(g.ClientID, g.ClientSecret)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := g.client().Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// usableGitHubAccount renews an expiring access token before a listing or a machine uses it.
func (s *Server) usableGitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error) {
	a, err := s.githubStore().GitHubAccount(ctx, owner)
	if err != nil {
		return nil, errors.Join(errGitHubStorage, err)
	}
	if a == nil || a.Token == "" || a.ExpiresAt == nil {
		return a, nil
	}
	renewAt := time.Now()
	if a.RefreshToken != "" {
		renewAt = renewAt.Add(time.Minute)
	}
	if a.ExpiresAt.After(renewAt) {
		return a, nil
	}
	return s.renewGitHub(ctx, owner, a.Token)
}

func clearGitHubCredentials(a *GitHubAccount) error {
	a.Token, a.RefreshToken, a.ExpiresAt = "", "", nil
	return nil
}

func (s *Server) renewGitHub(ctx context.Context, owner, token string) (*GitHubAccount, error) {
	// GitHub rotates the refresh token on use. Only the holder of this account's store
	// lock may exchange it, including when two control-plane replicas renew at once.
	// Finish saving a rotated credential even if the browser leaves during the exchange.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()
	return s.githubStore().ChangeGitHubCredentials(ctx, owner, token, func(a *GitHubAccount) error {
		if a.RefreshToken == "" {
			return clearGitHubCredentials(a)
		}
		next, err := s.GitHub.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.RefreshToken}})
		if errors.Is(err, errGitHubUnauthorized) {
			return clearGitHubCredentials(a)
		}
		if err != nil {
			return err
		}
		a.Token, a.ExpiresAt = next.Token, next.ExpiresAt
		if next.RefreshToken != "" {
			a.RefreshToken = next.RefreshToken
		}
		return nil
	})
}

// Listing is also available to the MCP service forwarding a user token, while the account
// allows Outpost MCP: any client's token is taken here, so without that a client the person
// signed in to for something else could list their private repositories with MCP off. The
// account's own app lists whatever the setting. Each listing only writes a response after its
// upstream reads complete, so a 401 can retry the whole listing.
func (s *Server) githubListing(list func(http.ResponseWriter, *http.Request, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner, app, ok := s.relayCaller(w, r)
		if !ok {
			return
		}
		if !app {
			saved, err := s.savedPreferences(r.Context(), owner)
			if err != nil {
				http.Error(w, "storage error", http.StatusInternalServerError)
				return
			}
			if saved["mcp"] != true {
				http.Error(w, "Outpost MCP is off for this account", http.StatusForbidden)
				return
			}
		}
		if s.GitHub == nil || s.githubStore() == nil {
			http.Error(w, "GitHub is not set up on this server", http.StatusNotImplemented)
			return
		}
		err := s.withGitHubToken(r.Context(), owner, func(token string) error { return list(w, r, token) })
		switch {
		case err == nil:
			return
		case errors.Is(err, errGitHubStorage):
			http.Error(w, "storage error", http.StatusInternalServerError)
		case errors.Is(err, errGitHubNotConnected):
			http.Error(w, "GitHub is not connected", http.StatusConflict)
		case errors.Is(err, errGitHubUnauthorized):
			http.Error(w, "Reconnect GitHub under Preferences → Integrations.", http.StatusConflict)
		default:
			s.logf("github: %v", err)
			http.Error(w, "Could not load data from GitHub", http.StatusBadGateway)
		}
	}
}

var (
	errGitHubNotConnected = errors.New("github is not connected")
	errGitHubStorage      = errors.New("could not read the GitHub connection")
)

func (s *Server) withGitHubToken(ctx context.Context, owner string, read func(string) error) error {
	a, err := s.usableGitHubAccount(ctx, owner)
	for attempt := 0; ; attempt++ {
		switch {
		case err != nil:
			return err
		case a == nil:
			return errGitHubNotConnected
		case a.Token == "":
			return errGitHubUnauthorized
		}
		if err = read(a.Token); !errors.Is(err, errGitHubUnauthorized) {
			return err
		}
		if attempt == 1 {
			_, err = s.githubStore().ChangeGitHubCredentials(ctx, owner, a.Token, clearGitHubCredentials)
			if err != nil {
				return err
			}
			return errGitHubUnauthorized
		}
		a, err = s.renewGitHub(ctx, owner, a.Token)
	}
}

// GitHubRepo is one repository as the New session dialog lists it.
type GitHubRepo struct {
	FullName      string    `json:"fullName"`
	DefaultBranch string    `json:"defaultBranch"`
	Private       bool      `json:"private"`
	Description   string    `json:"description,omitempty"`
	PushedAt      time.Time `json:"pushedAt"`
}

type apiRepo struct {
	FullName      string    `json:"full_name"`
	DefaultBranch string    `json:"default_branch"`
	Private       bool      `json:"private"`
	Description   *string   `json:"description"`
	PushedAt      time.Time `json:"pushed_at"`
}

func (a apiRepo) repo() GitHubRepo {
	r := GitHubRepo{FullName: a.FullName, DefaultBranch: a.DefaultBranch, Private: a.Private, PushedAt: a.PushedAt}
	if a.Description != nil {
		r.Description = *a.Description
	}
	return r
}

// eachAccessibleRepo only visits repositories the connected account owns, collaborates on,
// or reaches through organization membership. GitHub's global search also returns public
// repositories with no such relationship, so discovery must never use it.
func (g *GitHub) eachAccessibleRepo(ctx context.Context, token string, visit func(apiRepo) bool) error {
	for page := 1; ; page++ {
		var list []apiRepo
		path := "/user/repos?sort=pushed&per_page=100&affiliation=owner,collaborator,organization_member&page=" + strconv.Itoa(page)
		if err := g.get(ctx, token, path, &list); err != nil {
			return err
		}
		for _, repo := range list {
			if !visit(repo) {
				return nil
			}
		}
		if len(list) < 100 {
			return nil
		}
	}
}

// githubRepos filters the connected account's repositories, most recently pushed first.
func (s *Server) githubRepos(w http.ResponseWriter, r *http.Request, token string) error {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 100 {
		http.Error(w, "query too long", http.StatusBadRequest)
		return nil
	}
	limit := 100
	if q != "" {
		limit = 50
	}
	out := []GitHubRepo{}
	err := s.GitHub.eachAccessibleRepo(r.Context(), token, func(repo apiRepo) bool {
		if strings.Contains(strings.ToLower(repo.FullName), q) {
			out = append(out, repo.repo())
		}
		return len(out) < limit
	})
	if err != nil {
		return err
	}
	writeJSON(w, map[string]any{"repos": out})
	return nil
}

// githubBranches lists a repository's branches, its default branch first.
func (s *Server) githubBranches(w http.ResponseWriter, r *http.Request, token string) error {
	repo := r.URL.Query().Get("repo")
	if !ValidGitHubRepo(repo) {
		http.Error(w, "repo must be owner/name", http.StatusBadRequest)
		return nil
	}
	// A guessed public repository must not bypass the discovery boundary.
	var info *apiRepo
	if err := s.GitHub.eachAccessibleRepo(r.Context(), token, func(candidate apiRepo) bool {
		if strings.EqualFold(candidate.FullName, repo) {
			info = &candidate
			return false
		}
		return true
	}); err != nil {
		return err
	}
	if info == nil {
		http.Error(w, "repository is not available through the connected GitHub account", http.StatusNotFound)
		return nil
	}
	type branch struct {
		Name string `json:"name"`
	}
	var list []branch
	// Up to 1000 branches, a page of 100 at a time.
	for page := 1; page <= 10; page++ {
		var more []branch
		if err := s.GitHub.get(r.Context(), token, "/repos/"+repo+"/branches?per_page=100&page="+strconv.Itoa(page), &more); err != nil {
			return err
		}
		list = append(list, more...)
		if len(more) < 100 {
			break
		}
	}
	names := []string{}
	if info.DefaultBranch != "" {
		names = append(names, info.DefaultBranch)
	}
	for _, b := range list {
		if b.Name != info.DefaultBranch {
			names = append(names, b.Name)
		}
	}
	writeJSON(w, map[string]any{"repo": info.repo(), "branches": names})
	return nil
}

// githubToken answers a machine's github.token: the token of the account it is enrolled to.
func (s *Server) githubToken(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	var p wire.GithubTokenParams
	if json.Unmarshal(msg.Params, &p) != nil || (p.Repo != nil && !ValidGitHubRepo(*p.Repo)) {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "repo must be owner/name")))
		return
	}
	store := s.githubStore()
	if !s.Features.On(FeatureGitHub) || s.GitHub == nil || store == nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "GitHub is not set up on this server")))
		return
	}
	if s.proxiesGitHub(h) {
		h.reply(wire.NewError(msg.ID, wire.Errorf(403, "this machine reaches GitHub through Outpost (githubProxy), not with the account's token")))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := s.usableGitHubAccount(ctx, h.owner)
	switch {
	case err != nil:
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not read the GitHub connection")))
	case a == nil:
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "GitHub is not connected. Connect it under Preferences → Integrations.")))
	case a.Token == "":
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "Reconnect GitHub under Preferences → Integrations.")))
	default:
		res, _ := wire.NewResult(msg.ID, wire.GithubTokenResult{Token: a.Token, Login: a.Login})
		h.reply(res)
	}
}

// githubList answers a machine's github.list: the web app's GitHub listing, for the account the
// machine is enrolled to, for its on-device MCP server. Off the socket's read loop: it waits on
// GitHub.
func (s *Server) githubList(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	var p wire.GithubListParams
	if json.Unmarshal(msg.Params, &p) != nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "bad params")))
		return
	}
	q := url.Values{}
	var list func(http.ResponseWriter, *http.Request, string) error
	switch p.Kind {
	case wire.KindRepos:
		list = s.githubRepos
		q.Set("q", wire.Val(p.Query, ""))
	case wire.KindBranches:
		list = s.githubBranches
		q.Set("repo", wire.Val(p.Repo, ""))
	default:
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "kind is repos or branches")))
		return
	}
	if !s.Features.On(FeatureGitHub) || s.GitHub == nil || s.githubStore() == nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "GitHub is not set up on this server")))
		return
	}
	// Each waits on GitHub: a machine has only so many under way at once.
	if h.listing.Add(1) > hostLists {
		h.listing.Add(-1)
		h.reply(wire.NewError(msg.ID, wire.Errorf(429, "too many GitHub requests at once; try again in a moment")))
		return
	}
	go func() {
		defer h.listing.Add(-1)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		err := s.withGitHubToken(ctx, h.owner, func(token string) error { return list(rec, r, token) })
		switch {
		case errors.Is(err, errGitHubNotConnected), errors.Is(err, errGitHubUnauthorized):
			h.reply(wire.NewError(msg.ID, wire.Errorf(404, "connect GitHub in Outpost Preferences → Integrations, then try again")))
		case err != nil:
			s.logf("github: %v", err)
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not load data from GitHub")))
		case rec.Code != http.StatusOK:
			h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "%s", strings.TrimSpace(rec.Body.String()))))
		default:
			h.reply(&wire.Message{JSONRPC: wire.Version, ID: msg.ID, Result: json.RawMessage(rec.Body.Bytes())})
		}
	}()
}
