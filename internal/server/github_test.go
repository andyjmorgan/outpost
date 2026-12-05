package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestGitHubDiscoveryStaysWithinAccountRepositories(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer alice-github-token" {
			t.Error("wrong account credential")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user/repos":
			if r.URL.Query().Get("affiliation") != "owner,collaborator,organization_member" {
				t.Error("missing affiliation boundary")
			}
			list := []apiRepo{}
			if r.URL.Query().Get("page") == "1" {
				for i := 0; i < 100; i++ {
					list = append(list, apiRepo{FullName: fmt.Sprintf("acme/repo-%d", i)})
				}
			} else {
				// A public repo is eligible when it belongs to this account's accessible set.
				list = append(list, apiRepo{FullName: "alice/widget", DefaultBranch: "main"})
			}
			json.NewEncoder(w).Encode(list)
		case "/repos/alice/widget/branches":
			w.Write([]byte(`[{"name":"feature"},{"name":"main"}]`))
		default:
			t.Errorf("discovery escaped its boundary: %s", r.URL)
			http.Error(w, "forbidden", http.StatusForbidden)
		}
	}))
	defer gh.Close()
	store := &MemoryStore{}
	if err := store.SetGitHubAccount(context.Background(), "alice", &GitHubAccount{Token: "alice-github-token"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeatureGitHub: true}, GitHub: &GitHub{API: gh.URL}}).Handler())
	defer srv.Close()
	h := &harness{t, srv}
	for _, query := range []string{"ALICE/WID", "widget"} {
		if code, body := h.do("GET", "/api/v1/github/repos?q="+url.QueryEscape(query), "web:alice", ""); code != 200 || !strings.Contains(body, `"fullName":"alice/widget"`) || strings.Contains(body, "acme/repo") {
			t.Fatalf("filtered pagination: %d %s", code, body)
		}
	}
	for _, query := range []string{"unrelated/public", "widget OR is:public", "widget&affiliation=owner"} {
		if code, body := h.do("GET", "/api/v1/github/repos?q="+url.QueryEscape(query), "web:alice", ""); code != 200 || !strings.Contains(body, `"repos":[]`) {
			t.Fatalf("query broadened discovery: %d %s", code, body)
		}
	}
	if code, body := h.do("GET", "/api/v1/github/branches?repo=alice/widget", "web:alice", ""); code != 200 || !strings.Contains(body, `"branches":["main","feature"]`) {
		t.Fatalf("branches beyond first page: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/github/branches?repo=unrelated/public", "web:alice", ""); code != 404 {
		t.Fatalf("guessed public repo: %d", code)
	}
	if code, _ := h.do("GET", "/api/v1/github/repos", "web:bob", ""); code != 409 {
		t.Fatalf("another account read Alice's repos: %d", code)
	}
}

// fakeGitHub answers the few GitHub endpoints Outpost calls. Code "good" signs in as octo.
func fakeGitHub(t *testing.T, revoked *atomic.Int32) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "shh" || r.Form.Get("code") != "good" {
			json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "gho_octo", "scope": "repo", "token_type": "bearer"})
	})
	authed := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer gho_octo" {
				http.Error(w, "bad credentials", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET /user", authed(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"login":"octo"}`))
	}))
	mux.HandleFunc("GET /user/repos", authed(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"full_name":"acme/widget","default_branch":"main","private":true,"pushed_at":"2026-12-01T00:00:00Z"}]`))
	}))
	mux.HandleFunc("GET /search/repositories", authed(func(w http.ResponseWriter, r *http.Request) {
		t.Error("discovery used global public search")
		http.Error(w, "global search is not allowed", http.StatusForbidden)
	}))
	mux.HandleFunc("GET /repos/acme/widget", authed(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"full_name":"acme/widget","default_branch":"main"}`))
	}))
	mux.HandleFunc("GET /repos/acme/widget/branches", authed(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"name":"dev"},{"name":"main"}]`))
	}))
	mux.HandleFunc("DELETE /applications/cid/grant", func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u == "cid" && p == "shh" {
			revoked.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func noRedirect(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// An account connects GitHub through the OAuth app; the server keeps the token, lists
// repositories and branches with it, and hands it only to that account's machines.
func TestGitHubConnection(t *testing.T) {
	var revoked atomic.Int32
	gh := fakeGitHub(t, &revoked)
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{FeatureGitHub: true}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	s.GitHub = &GitHub{ClientID: "cid", ClientSecret: "shh", Web: gh.URL, API: gh.URL, CallbackURL: srv.URL + "/api/v1/github/callback"}

	if code, body := h.do("GET", "/api/v1/github", "web:alice", ""); code != 200 || !strings.Contains(body, `"available":true`) || !strings.Contains(body, `"connected":false`) {
		t.Fatalf("status: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/github/repos", "web:alice", ""); code != http.StatusConflict {
		t.Fatalf("repos before connecting: %d", code)
	}

	authorize := func(token string) (state string, cookie *http.Cookie) {
		req, _ := http.NewRequest("POST", srv.URL+"/api/v1/github/authorize", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct{ URL string }
		json.NewDecoder(resp.Body).Decode(&out)
		u, _ := url.Parse(out.URL)
		if !strings.HasPrefix(out.URL, gh.URL+"/login/oauth/authorize?") || u.Query().Get("client_id") != "cid" || u.Query().Get("scope") != "repo" {
			t.Fatalf("authorize URL %q", out.URL)
		}
		for _, c := range resp.Cookies() {
			if c.Name == githubStateCookie {
				cookie = c
			}
		}
		if cookie == nil || !cookie.HttpOnly {
			t.Fatalf("state cookie %+v", cookie)
		}
		return u.Query().Get("state"), cookie
	}
	callback := func(state, code string, cookie *http.Cookie) string {
		req, _ := http.NewRequest("GET", srv.URL+"/api/v1/github/callback?"+url.Values{"state": {state}, "code": {code}}.Encode(), nil)
		if cookie != nil {
			req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		}
		resp := noRedirect(t, req)
		return resp.Header.Get("Location")
	}

	aliceState, aliceCookie := authorize("web:alice")
	_, bobCookie := authorize("web:bob")
	// Alice's state on a browser that did not ask for it (Bob's) attaches nothing.
	if loc := callback(aliceState, "good", bobCookie); loc != "/preferences?github=expired" {
		t.Fatalf("another browser's cookie: %s", loc)
	}
	if loc := callback(aliceState, "good", nil); loc != "/preferences?github=expired" {
		t.Fatalf("no cookie: %s", loc)
	}
	if loc := callback(aliceState+"x", "good", aliceCookie); loc != "/preferences?github=expired" {
		t.Fatalf("a forged state: %s", loc)
	}
	if loc := callback(aliceState, "bad", aliceCookie); loc != "/preferences?github=failed" {
		t.Fatalf("a bad code: %s", loc)
	}
	if loc := callback(aliceState, "good", aliceCookie); loc != "/preferences?github=connected" {
		t.Fatalf("connecting: %s", loc)
	}
	if code, body := h.do("GET", "/api/v1/github", "web:alice", ""); code != 200 || !strings.Contains(body, `"login":"octo"`) || strings.Contains(body, "gho_") {
		t.Fatalf("status after: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/v1/github", "web:bob", ""); !strings.Contains(body, `"connected":false`) {
		t.Fatalf("bob's status: %s", body)
	}

	if code, body := h.do("GET", "/api/v1/github/repos", "web:alice", ""); code != 200 || !strings.Contains(body, `"fullName":"acme/widget"`) || !strings.Contains(body, `"private":true`) {
		t.Fatalf("repos: %d %s", code, body)
	}
	if code, body := h.do("GET", "/api/v1/github/repos?q=acme/wid", "web:alice", ""); code != 200 || !strings.Contains(body, "acme/widget") {
		t.Fatalf("search: %d %s", code, body)
	}
	if code, body := h.do("GET", "/api/v1/github/branches?repo=acme/widget", "web:alice", ""); code != 200 || !strings.Contains(body, `"branches":["main","dev"]`) {
		t.Fatalf("branches: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/github/branches?repo=../etc", "web:alice", ""); code != 400 {
		t.Fatalf("a bad repo: %d", code)
	}
	if code, body := h.do("GET", "/api/v1/github/repos?q=unrelated/public", "web:alice", ""); code != 200 || !strings.Contains(body, `"repos":[]`) {
		t.Fatalf("unrelated public repo search: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/github/branches?repo=unrelated/public", "web:alice", ""); code != http.StatusNotFound {
		t.Fatalf("guessed public repo branches: %d", code)
	}

	// Alice's machine gets the token over its control socket; Bob's does not get hers.
	ask := func(hostToken, device, params string) (string, int) {
		if code, _ := h.do("POST", "/api/v1/devices/enrol", hostToken, `{"deviceId":"`+device+`"}`); code != 200 {
			t.Fatalf("enrol: %d", code)
		}
		ws, _ := h.host(hostToken, device)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"github.token","params":`+params+`}`))
		_, data, err := readHost(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		var msg struct {
			Result struct{ Token string }
			Error  *struct{ Code int }
		}
		json.Unmarshal(data, &msg)
		if msg.Error != nil {
			return "", msg.Error.Code
		}
		return msg.Result.Token, 0
	}
	if tok, code := ask("host:alice", "alice-box", `{"repo":"acme/widget"}`); tok != "gho_octo" {
		t.Fatalf("alice's machine: %q %d", tok, code)
	}
	if tok, code := ask("host:alice", "alice-refresh", `{}`); tok != "gho_octo" || code != 0 {
		t.Fatalf("PR status refresh: %q %d", tok, code)
	}
	if tok, code := ask("host:bob", "bob-box", `{}`); tok != "" || code != 404 {
		t.Fatalf("bob's machine: %q %d", tok, code)
	}

	if code, body := h.do("DELETE", "/api/v1/github", "web:alice", ""); code != 200 || !strings.Contains(body, `"revoked":true`) {
		t.Fatalf("disconnect: %d", code)
	}
	if revoked.Load() != 1 {
		t.Fatalf("revoked %d times", revoked.Load())
	}
	if _, body := h.do("GET", "/api/v1/github", "web:alice", ""); !strings.Contains(body, `"connected":false`) {
		t.Fatalf("after disconnect: %s", body)
	}
}

// Without an OAuth app the server says so and serves nothing.
func TestGitHubUnavailable(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{FeatureGitHub: true}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if _, body := h.do("GET", "/api/v1/github", "web:alice", ""); !strings.Contains(body, `"available":false`) {
		t.Fatalf("status: %s", body)
	}
	if code, _ := h.do("POST", "/api/v1/github/authorize", "web:alice", ""); code != http.StatusNotImplemented {
		t.Fatalf("authorize: %d", code)
	}
	if code, _ := h.do("POST", "/api/v1/github/authorize", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("authorize without sign-in: %d", code)
	}
}

// With the github feature off, none of it is served, even with an OAuth app set up.
func TestGitHubBehindItsFeature(t *testing.T) {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, GitHub: &GitHub{ClientID: "cid", ClientSecret: "shh"}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, body := h.do("GET", "/api/v1/features", "", ""); code != 200 || strings.TrimSpace(body) != `{"presence":true}` {
		t.Fatalf("features: %d %s", code, body)
	}
	if code, _ := h.do("POST", "/api/v1/github/authorize", "web:alice", ""); code == 200 {
		t.Fatal("authorize served with the feature off")
	}
	s.Features = Features{FeatureGitHub: true}
	if _, body := h.do("GET", "/api/v1/features", "", ""); !strings.Contains(body, `"github":true`) {
		t.Fatalf("features: %s", body)
	}
}

func TestFeaturesFromEnv(t *testing.T) {
	f := FeaturesFromEnv([]string{"OUTPOST_FEATURE_GITHUB=true", "OUTPOST_FEATURE_OFF=false", "OUTPOST_FEATURE_=1", "OUTPOST_FEATURE_X=On", "HOME=/x"})
	if !f.On("github") || f.On("off") || !f.On("x") || len(f) != 2 {
		t.Fatalf("%v", f)
	}
}

func TestGitHubRenewal(t *testing.T) {
	var refreshes, rejected atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_id") != "cid" || r.FormValue("client_secret") != "secret" {
			t.Error("exchange missing app credentials")
		}
		if r.FormValue("code") == "good" {
			fmt.Fprint(w, `{"access_token":"original","refresh_token":"refresh-one","expires_in":28800}`)
			return
		}
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "refresh-one" {
			t.Error("unexpected refresh grant")
		}
		refreshes.Add(1)
		fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"refresh-two","expires_in":28800}`)
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"login":"octo"}`)
	})
	mux.HandleFunc("GET /user/repos", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer original":
			rejected.Add(1)
			w.WriteHeader(401)
		case "Bearer renewed":
			fmt.Fprint(w, `[{"full_name":"octo/widget","default_branch":"main"}]`)
		default:
			t.Error("unexpected repository token")
			w.WriteHeader(401)
		}
	})
	mux.HandleFunc("GET /repos/octo/widget/branches", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name":"main"}]`)
	})
	upstream := httptest.NewServer(mux)
	defer upstream.Close()
	g := &GitHub{ClientID: "cid", ClientSecret: "secret", Web: upstream.URL, API: upstream.URL}
	for _, expired := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired=%t", expired), func(t *testing.T) {
			ctx := context.Background()
			store := &MemoryStore{}
			srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeatureGitHub: true}, GitHub: g}).Handler())
			defer srv.Close()
			h := &harness{t, srv}
			state := g.state("alice", "nonce", time.Now().Add(time.Minute))
			req, _ := http.NewRequest("GET", srv.URL+"/api/v1/github/callback?code=good&state="+state, nil)
			req.AddCookie(&http.Cookie{Name: githubStateCookie, Value: "nonce"})
			if loc := noRedirect(t, req).Header.Get("Location"); loc != "/preferences?github=connected" {
				t.Fatalf("callback: %s", loc)
			}
			a, err := store.GitHubAccount(ctx, "alice")
			if err != nil || a == nil || a.RefreshToken != "refresh-one" || a.ExpiresAt == nil || time.Until(*a.ExpiresAt) < 7*time.Hour {
				t.Fatal("callback failed to save the renewable grant")
			}
			if expired {
				past := time.Now().Add(-time.Hour)
				a.ExpiresAt = &past
				if err := store.SetGitHubAccount(ctx, "alice", a); err != nil {
					t.Fatal(err)
				}
			}
			refreshes.Store(0)
			rejected.Store(0)
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Go(func() {
					path, want := "/api/v1/github/repos", "octo/widget"
					if i%2 == 0 {
						path, want = "/api/v1/github/branches?repo=octo/widget", `"branches":["main"]`
					}
					if code, body := h.do("GET", path, "web:alice", ""); code != 200 || !strings.Contains(body, want) {
						t.Errorf("listing: %d %s", code, body)
					}
				})
			}
			wg.Wait()
			if refreshes.Load() != 1 || (rejected.Load() == 0) != expired {
				t.Fatalf("refreshes=%d rejected=%d", refreshes.Load(), rejected.Load())
			}
			saved, err := store.GitHubAccount(ctx, "alice")
			if err != nil || saved == nil || saved.Token != "renewed" || saved.RefreshToken != "refresh-two" || !a.ConnectedAt.Equal(saved.ConnectedAt) {
				t.Fatal("rotated tokens were not saved with the original connection")
			}
			if _, body := h.do("GET", "/api/v1/github", "web:alice", ""); !strings.Contains(body, `"connected":true`) || strings.Contains(body, "renewed") || strings.Contains(body, "refresh-two") {
				t.Fatalf("status after renewal: %s", body)
			}
		})
	}
}

func TestGitHubReconnectStatus(t *testing.T) {
	for _, tc := range []struct {
		name, refresh, response                string
		reposStatus, refreshStatus, wantStatus int
		needsReconnect                         bool
	}{
		{"legacy token rejected", "", "", 401, 0, 409, true},
		{"refresh revoked", "refresh", `{"error":"bad_refresh_token"}`, 401, 200, 409, true},
		{"renewed token rejected", "refresh", `{"access_token":"rejected-again","refresh_token":"rotated"}`, 401, 200, 409, true},
		{"refresh unavailable", "refresh", `{}`, 401, 503, 502, false},
		{"repo permission denied", "", "", 403, 0, 502, false},
		{"repo rate limited", "", "", 429, 0, 502, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.reposStatus) })
			mux.HandleFunc("GET /user/repos", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.reposStatus) })
			mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
				if tc.refreshStatus == 0 {
					t.Error("unexpected exchange")
					w.WriteHeader(400)
					return
				}
				w.WriteHeader(tc.refreshStatus)
				fmt.Fprint(w, tc.response)
			})
			gh := httptest.NewServer(mux)
			defer gh.Close()
			store := &MemoryStore{}
			a := &GitHubAccount{Login: "octo", Token: "saved", RefreshToken: tc.refresh}
			if err := store.SetGitHubAccount(context.Background(), "alice", a); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeatureGitHub: true}, GitHub: &GitHub{Web: gh.URL, API: gh.URL}}).Handler())
			defer srv.Close()
			h := &harness{t, srv}
			_, checked := h.do("GET", "/api/v1/github?verify=1", "web:alice", "")
			if strings.Contains(checked, `"needsReconnect":true`) != tc.needsReconnect || strings.Contains(checked, `"verificationUnavailable":true`) == tc.needsReconnect {
				t.Fatalf("verified status: %s", checked)
			}
			if code, _ := h.do("GET", "/api/v1/github/repos", "web:alice", ""); code != tc.wantStatus {
				t.Fatalf("listing: %d", code)
			}
			_, body := h.do("GET", "/api/v1/github", "web:alice", "")
			var status struct {
				Connected, NeedsReconnect bool
				Login                     string
			}
			if err := json.Unmarshal([]byte(body), &status); err != nil || status.Login != "octo" || status.Connected == tc.needsReconnect || status.NeedsReconnect != tc.needsReconnect {
				t.Fatalf("status: %s", body)
			}
			saved, err := store.GitHubAccount(context.Background(), "alice")
			if err != nil || saved == nil || (tc.needsReconnect && (saved.Token != "" || saved.RefreshToken != "")) || (!tc.needsReconnect && (saved.Token != a.Token || saved.RefreshToken != a.RefreshToken)) {
				t.Fatal("unexpected saved credentials")
			}
		})
	}
}
