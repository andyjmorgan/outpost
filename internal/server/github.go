package server

import (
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
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	Login       string    `json:"login"`
	Token       string    `json:"-"`
	Scope       string    `json:"scope"`
	ConnectedAt time.Time `json:"connectedAt"`
}

// GitHubStore keeps one connection per account.
type GitHubStore interface {
	GitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error)
	SetGitHubAccount(ctx context.Context, owner string, a *GitHubAccount) error
	RemoveGitHubAccount(ctx context.Context, owner string) error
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

func (g *GitHub) web() string { return strings.TrimRight(cmpOr(g.Web, "https://github.com"), "/") }
func (g *GitHub) api() string { return strings.TrimRight(cmpOr(g.API, "https://api.github.com"), "/") }
func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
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
	mux.HandleFunc("GET /api/v1/github/repos", s.githubRepos)
	mux.HandleFunc("GET /api/v1/github/branches", s.githubBranches)
}

// githubStatus says whether the server has an OAuth app and whether the account connected it.
func (s *Server) githubStatus(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.client(w, r)
	if !ok {
		return
	}
	out := map[string]any{"available": s.GitHub != nil && s.githubStore() != nil, "connected": false}
	if out["available"] == true {
		a, err := s.githubStore().GitHubAccount(r.Context(), owner)
		if err != nil {
			http.Error(w, "storage error", http.StatusInternalServerError)
			return
		}
		if a != nil {
			out["connected"], out["login"], out["connectedAt"] = true, a.Login, a.ConnectedAt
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
	token, scope, err := s.GitHub.exchange(ctx, q.Get("code"), s.githubCallbackURL(r))
	if err != nil {
		s.logf("github: exchanging a code: %v", err)
		back("failed")
		return
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := s.GitHub.get(ctx, token, "/user", &user); err != nil || user.Login == "" {
		s.logf("github: reading the user: %v", err)
		back("failed")
		return
	}
	if err := s.githubStore().SetGitHubAccount(ctx, owner, &GitHubAccount{Login: user.Login, Token: token, Scope: scope, ConnectedAt: time.Now().UTC()}); err != nil {
		s.logf("github: saving a connection: %v", err)
		back("failed")
		return
	}
	back("connected")
}

func (g *GitHub) exchange(ctx context.Context, code, redirect string) (token, scope string, err error) {
	form := url.Values{"client_id": {g.ClientID}, "client_secret": {g.ClientSecret}, "code": {code}, "redirect_uri": {redirect}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.web()+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.client().Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return "", "", err
	}
	if body.AccessToken == "" {
		return "", "", fmt.Errorf("no token (status %d, %s)", resp.StatusCode, body.Error)
	}
	return body.AccessToken, body.Scope, nil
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
	a, err := store.GitHubAccount(r.Context(), owner)
	if err == nil {
		err = store.RemoveGitHubAccount(r.Context(), owner)
	}
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	// Outpost forgets the token either way; when GitHub could not revoke it, the person is told
	// to remove the grant on GitHub themselves.
	revoked := true
	if a != nil {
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

// githubAccount reads the caller's connection for a listing call, answering for it when there
// is none.
func (s *Server) githubAccount(w http.ResponseWriter, r *http.Request) (*GitHubAccount, bool) {
	// Listing is also available to the MCP service forwarding a user token. Connecting
	// or disconnecting GitHub still requires the web client's token.
	owner, ok := s.relayClient(w, r)
	if !ok {
		return nil, false
	}
	if s.GitHub == nil || s.githubStore() == nil {
		http.Error(w, "GitHub is not set up on this server", http.StatusNotImplemented)
		return nil, false
	}
	a, err := s.githubStore().GitHubAccount(r.Context(), owner)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return nil, false
	}
	if a == nil {
		http.Error(w, "GitHub is not connected", http.StatusConflict)
		return nil, false
	}
	return a, true
}

func (s *Server) githubFailed(w http.ResponseWriter, err error) {
	if errors.Is(err, errGitHubUnauthorized) {
		http.Error(w, "GitHub refused the saved sign-in. Connect GitHub again under Preferences → Integrations.", http.StatusConflict)
		return
	}
	s.logf("github: %v", err)
	http.Error(w, "GitHub did not answer", http.StatusBadGateway)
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
func (s *Server) githubRepos(w http.ResponseWriter, r *http.Request) {
	a, ok := s.githubAccount(w, r)
	if !ok {
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 100 {
		http.Error(w, "query too long", http.StatusBadRequest)
		return
	}
	limit := 100
	if q != "" {
		limit = 50
	}
	out := []GitHubRepo{}
	err := s.GitHub.eachAccessibleRepo(r.Context(), a.Token, func(repo apiRepo) bool {
		if strings.Contains(strings.ToLower(repo.FullName), q) {
			out = append(out, repo.repo())
		}
		return len(out) < limit
	})
	if err != nil {
		s.githubFailed(w, err)
		return
	}
	writeJSON(w, map[string]any{"repos": out})
}

// githubBranches lists a repository's branches, its default branch first.
func (s *Server) githubBranches(w http.ResponseWriter, r *http.Request) {
	a, ok := s.githubAccount(w, r)
	if !ok {
		return
	}
	repo := r.URL.Query().Get("repo")
	if !ValidGitHubRepo(repo) {
		http.Error(w, "repo must be owner/name", http.StatusBadRequest)
		return
	}
	// A guessed public repository must not bypass the discovery boundary.
	var info *apiRepo
	if err := s.GitHub.eachAccessibleRepo(r.Context(), a.Token, func(candidate apiRepo) bool {
		if strings.EqualFold(candidate.FullName, repo) {
			info = &candidate
			return false
		}
		return true
	}); err != nil {
		s.githubFailed(w, err)
		return
	}
	if info == nil {
		http.Error(w, "repository is not available through the connected GitHub account", http.StatusNotFound)
		return
	}
	type branch struct {
		Name string `json:"name"`
	}
	var list []branch
	// Up to 1000 branches, a page of 100 at a time.
	for page := 1; page <= 10; page++ {
		var more []branch
		if err := s.GitHub.get(r.Context(), a.Token, "/repos/"+repo+"/branches?per_page=100&page="+strconv.Itoa(page), &more); err != nil {
			s.githubFailed(w, err)
			return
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
}

// githubToken answers a machine's github.token: the token of the account it is enrolled to.
func (s *Server) githubToken(h *hostConn, msg *wire.Message) {
	if !msg.IsRequest() {
		return
	}
	var p wire.GithubTokenParams
	if json.Unmarshal(msg.Params, &p) != nil || !ValidGitHubRepo(p.Repo) {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "repo must be owner/name")))
		return
	}
	store := s.githubStore()
	if !s.Features.On(FeatureGitHub) || s.GitHub == nil || store == nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "GitHub is not set up on this server")))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := store.GitHubAccount(ctx, h.owner)
	switch {
	case err != nil:
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not read the GitHub connection")))
	case a == nil:
		h.reply(wire.NewError(msg.ID, wire.Errorf(404, "GitHub is not connected. Connect it under Preferences → Integrations.")))
	default:
		res, _ := wire.NewResult(msg.ID, wire.GithubTokenResult{Token: a.Token, Login: a.Login})
		h.reply(res)
	}
}

type memoryGitHub struct {
	mu       sync.Mutex
	accounts map[string]GitHubAccount
}

func (m *MemoryStore) GitHubAccount(_ context.Context, owner string) (*GitHubAccount, error) {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	a, ok := m.github.accounts[owner]
	if !ok {
		return nil, nil
	}
	return &a, nil
}

func (m *MemoryStore) SetGitHubAccount(_ context.Context, owner string, a *GitHubAccount) error {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	if m.github.accounts == nil {
		m.github.accounts = map[string]GitHubAccount{}
	}
	m.github.accounts[owner] = *a
	return nil
}

func (m *MemoryStore) RemoveGitHubAccount(_ context.Context, owner string) error {
	m.github.mu.Lock()
	defer m.github.mu.Unlock()
	delete(m.github.accounts, owner)
	return nil
}

func (p *PostgresStore) GitHubAccount(ctx context.Context, owner string) (*GitHubAccount, error) {
	var a GitHubAccount
	err := p.pool.QueryRow(ctx, `SELECT login, token, scope, connected_at FROM github_accounts WHERE owner = $1`, owner).
		Scan(&a.Login, &a.Token, &a.Scope, &a.ConnectedAt)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (p *PostgresStore) SetGitHubAccount(ctx context.Context, owner string, a *GitHubAccount) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO github_accounts (owner, login, token, scope, connected_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (owner) DO UPDATE SET login = EXCLUDED.login, token = EXCLUDED.token, scope = EXCLUDED.scope, connected_at = EXCLUDED.connected_at`,
		owner, a.Login, a.Token, a.Scope, a.ConnectedAt)
	return err
}

func (p *PostgresStore) RemoveGitHubAccount(ctx context.Context, owner string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM github_accounts WHERE owner = $1`, owner)
	return err
}
