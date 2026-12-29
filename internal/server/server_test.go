package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// tokenAuth is a fake sign-in: "host:alice" is alice's host token, "web:alice" her browser's.
type tokenAuth struct{}

func (tokenAuth) split(token, kind string) (string, error) {
	k, owner, ok := strings.Cut(token, ":")
	if !ok || k != kind || owner == "" {
		return "", errors.New("bad token")
	}
	return owner, nil
}
func (a tokenAuth) HostToken(ctx context.Context, t string) (string, error) {
	owner, _, err := a.HostSession(ctx, t)
	return owner, err
}

// HostSession reads "host:alice#s1" as alice's host token in session s1.
func (a tokenAuth) HostSession(_ context.Context, t string) (string, string, error) {
	owner, err := a.split(t, "host")
	owner, sid, _ := strings.Cut(owner, "#")
	return owner, sid, err
}
func (a tokenAuth) ClientToken(_ context.Context, t string) (string, error) { return a.split(t, "web") }
func (a tokenAuth) RelayToken(_ context.Context, t string) (string, error)  { return a.split(t, "web") }
func (tokenAuth) Public() PublicConfig {
	return PublicConfig{Issuer: "https://issuer.example", ClientID: "outpost"}
}

type harness struct {
	t   *testing.T
	srv *httptest.Server
}

func newHarness(t *testing.T) *harness {
	s := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &harness{t, srv}
}

func (h *harness) do(method, path, token, body string) (int, string) {
	h.t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

func (h *harness) host(token, device string) (*websocket.Conn, int) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hdr := http.Header{"X-Device-Id": {device}}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(h.srv.URL, "http")+"/api/v1/hosts/connect", &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode
		}
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { ws.CloseNow() })
	return ws, 101
}

// client opens a client socket with ticket and dials device on it. It says "http_<status>" when
// the socket is refused, the reason when the dial is, and "open" when the dial is not refused
// in the moment a refusal takes.
func (h *harness) client(ticket, device string) string {
	h.t.Helper()
	cli, code := dialOne(h.t, h.srv.URL, ticket, device, nil)
	if cli == nil {
		return fmt.Sprintf("http_%d", code)
	}
	defer cli.ws.CloseNow()
	select {
	case b := <-cli.frames:
		if _, kind, reason, _ := sc.SplitFrame(b); kind == sc.KindClose {
			return string(reason)
		}
		return "open"
	case <-time.After(300 * time.Millisecond):
		return "open"
	}
}

func (h *harness) ticket(token string) string {
	code, body := h.do("POST", sc.TicketPath, token, "")
	if code != 200 {
		h.t.Fatalf("ticket: %d", code)
	}
	var out struct{ Ticket string }
	json.Unmarshal([]byte(body), &out)
	return out.Ticket
}

func TestEnrolmentTiesADeviceToOneAccount(t *testing.T) {
	h := newHarness(t)
	// Not enrolled: the socket is refused with 403, which stops the agent.
	if _, code := h.host("host:alice", "box1"); code != 403 {
		t.Fatalf("unenrolled host: %d", code)
	}
	// Only a host token enrols; a browser token does not.
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "web:alice", `{"deviceId":"box1"}`); code != 401 {
		t.Fatalf("enrol with a browser token: %d", code)
	}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1","name":"studio","os":"linux","user":"secret-user"}`); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	// Another account claiming the id is refused exactly as a malformed request is, so the
	// answer does not name the id as someone else's.
	foreignCode, foreignBody := h.do("POST", "/api/v1/devices/enrol", "host:bob", `{"deviceId":"box1"}`)
	badCode, badBody := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"../x"}`)
	if badCode != 400 || foreignCode != badCode || foreignBody != badBody {
		t.Fatalf("another account's id: %d %q; a bad id: %d %q", foreignCode, foreignBody, badCode, badBody)
	}
	// The owner enrolling the same machine again is unchanged.
	if code, body := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1","name":"studio"}`); code != 200 || !strings.Contains(body, `"name":"studio"`) {
		t.Fatalf("re-enrolling: %d %s", code, body)
	}
	if _, code := h.host("host:bob", "box1"); code != 403 {
		t.Fatalf("another account connecting as the device: %d", code)
	}
	if _, code := h.host("", "box1"); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	ws, code := h.host("host:alice", "box1")
	if code != 101 {
		t.Fatalf("the owner's host: %d", code)
	}
	key := strings.Repeat("ab", 32)
	ws.Write(context.Background(), websocket.MessageText, []byte(`{"jsonrpc":"2.0","method":"host.key","params":{"publicKey":"`+key+`"}}`))
	time.Sleep(50 * time.Millisecond)

	// The owner sees it online under its name, with the key it announced; nothing else the
	// agent sent was kept.
	code, body := h.do("GET", "/api/v1/hosts", "web:alice", "")
	if code != 200 || !strings.Contains(body, `"name":"studio"`) || !strings.Contains(body, `"online":true`) ||
		!strings.Contains(body, `"hostKey":"`+key+`"`) || strings.Contains(body, "secret-user") {
		t.Fatalf("alice's list: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/v1/hosts", "web:bob", ""); strings.Contains(body, "box1") {
		t.Fatalf("bob can see alice's machine: %s", body)
	}
	if code, _ := h.do("GET", "/api/v1/hosts", "host:alice", ""); code != 401 {
		t.Fatalf("a host token on the browser API: %d", code)
	}
}

func TestTicketsAreSingleUseAndPerAccount(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`)
	h.host("host:alice", "box1")
	time.Sleep(50 * time.Millisecond)

	if got := h.client("", "box1"); got != "http_401" {
		t.Fatalf("no ticket: %s", got)
	}
	if got := h.client("made-up", "box1"); got != "http_401" {
		t.Fatalf("invented ticket: %s", got)
	}
	ticket := h.ticket("web:alice")
	if got := h.client(ticket, "box1"); got != "open" {
		t.Fatalf("alice's ticket: %s", got)
	}
	if got := h.client(ticket, "box1"); got != "http_401" {
		t.Fatalf("ticket reused: %s", got)
	}
	// Bob has a valid ticket of his own, and still cannot reach alice's machine. The answer
	// is the same as for a machine that does not exist, so ids cannot be probed.
	if got := h.client(h.ticket("web:bob"), "box1"); got != sc.ReasonHostOffline {
		t.Fatalf("bob reaching alice's machine: %s", got)
	}
	if got := h.client(h.ticket("web:alice"), "nope"); got != sc.ReasonHostOffline {
		t.Fatalf("unknown machine: %s", got)
	}
	// The socket per machine of API v1 is gone, and so is its ticket.
	if code, _ := h.do("POST", "/api/v1/ws-ticket", "web:alice", ""); code != 404 {
		t.Fatalf("the v1 ticket: %d", code)
	}
	if code, _ := h.do("GET", "/api/v1/clients/connect?host=box1&ticket="+h.ticket("web:alice"), "", ""); code != 404 {
		t.Fatalf("the v1 socket: %d", code)
	}
}

func TestRemovingADeviceDropsItsSocket(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`)
	ws, _ := h.host("host:alice", "box1")
	time.Sleep(50 * time.Millisecond)
	if code, _ := h.do("DELETE", "/api/v1/devices/box1", "web:bob", ""); code != 404 {
		t.Fatalf("bob removing alice's machine: %d", code)
	}
	if code, _ := h.do("DELETE", "/api/v1/devices/box1", "web:alice", ""); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if got := h.client(h.ticket("web:alice"), "box1"); got != sc.ReasonHostOffline {
		t.Fatalf("a browser reaching the removed machine: %s", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := readHost(ctx, ws)
	if websocket.CloseStatus(err) != closeRevoked {
		t.Fatalf("the host socket was not closed as revoked: %v", err)
	}
	if _, code := h.host("host:alice", "box1"); code != 403 {
		t.Fatalf("reconnecting after removal: %d", code)
	}
}

func TestRenamingADeviceSurvivesEnrollingAgain(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1","name":"studio-mbp"}`)
	for _, c := range []struct {
		token, body string
		want        int
	}{
		{"host:alice", `{"displayName":"Studio Mac"}`, 401},
		{"web:bob", `{"displayName":"Studio Mac"}`, 404},
		{"web:alice", `{}`, 400},
		{"web:alice", `{"displayName":"` + strings.Repeat("x", 65) + `"}`, 400},
		{"web:alice", `{"displayName":"a\nb"}`, 400},
		{"web:alice", `{"displayName":"  Studio Mac  "}`, 204},
	} {
		if code, body := h.do("PATCH", "/api/v1/devices/box1", c.token, c.body); code != c.want {
			t.Fatalf("%s renaming with %s: %d %s", c.token, c.body, code, body)
		}
	}
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1","name":"studio-mbp"}`)
	if _, body := h.do("GET", "/api/v1/hosts", "web:alice", ""); !strings.Contains(body, `"displayName":"Studio Mac"`) || !strings.Contains(body, `"name":"studio-mbp"`) {
		t.Fatalf("after enrolling again: %s", body)
	}
	h.do("PATCH", "/api/v1/devices/box1", "web:alice", `{"displayName":""}`)
	if _, body := h.do("GET", "/api/v1/hosts", "web:alice", ""); strings.Contains(body, "displayName") {
		t.Fatalf("clearing the name: %s", body)
	}
}

// OIDCAuth against a stand-in issuer: real discovery, real keys, real signatures.
func TestOIDCAuthChecksIssuerAudienceClientAndExpiry(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	var issuer string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "jwks_uri": issuer + "/keys", "authorization_endpoint": issuer + "/auth",
			"token_endpoint": issuer + "/token", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]string{"access_token": "at-for-" + r.PostForm.Get("code") + r.PostForm.Get("refresh_token")})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	issuer = srv.URL

	// mintTyp makes a token of the given Keycloak kind ("" leaves typ out); mint an access token.
	mintTyp := func(typ string, signWith *rsa.PrivateKey, iss, aud, azp, sub string, exp time.Time) string {
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: signWith}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
		if err != nil {
			t.Fatal(err)
		}
		claims := map[string]any{"iss": iss, "aud": []string{aud, "account"}, "azp": azp, "sub": sub,
			"exp": exp.Unix(), "iat": time.Now().Unix(), "sid": "session-of-" + sub}
		if typ != "" {
			claims["typ"] = typ
		}
		tok, err := jwt.Signed(signer).Claims(claims).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	mint := func(signWith *rsa.PrivateKey, iss, aud, azp, sub string, exp time.Time) string {
		return mintTyp("Bearer", signWith, iss, aud, azp, sub, exp)
	}
	ctx := context.Background()
	auth, err := NewOIDCAuth(ctx, issuer, "outpost", "outpost", "outpost-host")
	if err != nil {
		t.Fatal(err)
	}
	soon := time.Now().Add(time.Minute)

	if owner, err := auth.ClientToken(ctx, mint(key, issuer, "outpost", "outpost", "alice", soon)); err != nil || owner != "alice" {
		t.Fatalf("a good browser token: %q %v", owner, err)
	}
	if owner, err := auth.HostToken(ctx, mint(key, issuer, "outpost", "outpost-host", "alice", soon)); err != nil || owner != "alice" {
		t.Fatalf("a good host token: %q %v", owner, err)
	}
	if owner, sid, err := auth.HostSession(ctx, mint(key, issuer, "outpost", "outpost-host", "alice", soon)); err != nil || owner != "alice" || sid != "session-of-alice" {
		t.Fatalf("a host token's session: %q %q %v", owner, sid, err)
	}
	if _, _, err := auth.HostSession(ctx, mint(key, issuer, "outpost", "outpost", "alice", soon)); err == nil {
		t.Fatal("a browser token was taken for a host's")
	}
	bad := map[string]string{
		"a host token used as a browser": mint(key, issuer, "outpost", "outpost-host", "alice", soon),
		"another audience":               mint(key, issuer, "chalk", "outpost", "alice", soon),
		"another issuer":                 mint(key, "https://evil.example", "outpost", "outpost", "alice", soon),
		"expired":                        mint(key, issuer, "outpost", "outpost", "alice", time.Now().Add(-time.Minute)),
		"signed by another key":          mint(other, issuer, "outpost", "outpost", "alice", soon),
		"no subject":                     mint(key, issuer, "outpost", "outpost", "", soon),
		"empty":                          "",
		"garbage":                        "not.a.token",
		// The browser's identity token, as a machine receives it when pairing: same issuer,
		// audience, azp and subject as an access token, but not one.
		"an identity token": mintTyp("ID", key, issuer, "outpost", "outpost", "alice", soon),
		"a refresh token":   mintTyp("Refresh", key, issuer, "outpost", "outpost", "alice", soon),
	}
	for name, tok := range bad {
		if owner, err := auth.ClientToken(ctx, tok); err == nil {
			t.Errorf("%s was accepted as %q", name, owner)
		}
	}
	// An access token that does not name its kind is still an access token.
	if _, err := auth.ClientToken(ctx, mintTyp("", key, issuer, "outpost", "outpost", "alice", soon)); err != nil {
		t.Errorf("a token with no typ was refused: %v", err)
	}
	// Identity tokens are refused on every path, including the relay-only one, and a host's
	// identity token does not pass as a host either.
	idToken := mintTyp("ID", key, issuer, "outpost", "outpost", "alice", soon)
	if _, err := auth.RelayToken(ctx, idToken); err == nil {
		t.Error("an identity token was accepted for the relay")
	}
	if _, err := auth.HostToken(ctx, mintTyp("ID", key, issuer, "outpost", "outpost-host", "alice", soon)); err == nil {
		t.Error("an identity token was accepted as a host")
	}
	if _, err := auth.HostToken(ctx, mint(key, issuer, "outpost", "outpost", "alice", soon)); err == nil {
		t.Error("a browser token was accepted as a host")
	}

	// A token from claude.ai's on-the-fly client is refused until other clients are accepted;
	// then it may list machines and open sockets, and nothing else. A host agent's token is
	// refused as a client either way.
	dcr := mint(key, issuer, "outpost", "dcr-3f9a", "alice", soon)
	if _, err := auth.RelayToken(ctx, dcr); err == nil {
		t.Fatal("another client's token was accepted by default")
	}
	auth.OtherClients = true
	if owner, err := auth.RelayToken(ctx, dcr); err != nil || owner != "alice" {
		t.Fatalf("another client's token with OtherClients: %q %v", owner, err)
	}
	if _, err := auth.RelayToken(ctx, idToken); err == nil {
		t.Fatal("an identity token was accepted for the relay with OtherClients")
	}
	if _, err := auth.ClientToken(ctx, dcr); err == nil {
		t.Fatal("another client's token was accepted for account changes")
	}
	if _, err := auth.RelayToken(ctx, mint(key, issuer, "outpost", "outpost-host", "alice", soon)); err == nil {
		t.Fatal("a host token was accepted as a client with OtherClients")
	}
	otherStore := &MemoryStore{}
	otherAPI := httptest.NewServer((&Server{Auth: auth, Devices: otherStore, GitHub: &GitHub{}}).Handler())
	type otherCall struct {
		method, path string
		want         int
	}
	asOther := func(calls ...otherCall) {
		t.Helper()
		for _, c := range calls {
			req, _ := http.NewRequest(c.method, otherAPI.URL+c.path, strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+dcr)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != c.want {
				t.Errorf("another client's token on %s %s: %d, want %d", c.method, c.path, resp.StatusCode, c.want)
			}
		}
	}
	asOther(
		otherCall{"GET", "/api/v1/hosts", 200},
		otherCall{"POST", "/api/v2/ws-ticket", 200},
		otherCall{"DELETE", "/api/v1/devices/m1", 401},
		otherCall{"PATCH", "/api/v1/devices/m1", 401},
		otherCall{"PUT", "/api/v1/preferences", 401},
		otherCall{"GET", "/api/v1/preferences", 401},
		otherCall{"GET", "/api/v1/mcp-access", 200},
		// Discovery accepts another client's user token only while the account allows Outpost
		// MCP; connection changes remain web-only.
		otherCall{"GET", "/api/v1/github/repos", 403},
		otherCall{"GET", "/api/v1/github/branches?repo=acme/widget", 403},
		otherCall{"GET", "/api/v1/github", 401},
		otherCall{"POST", "/api/v1/github/authorize", 401},
		otherCall{"DELETE", "/api/v1/github", 401},
	)
	if err := otherStore.SetPreferences(ctx, "alice", json.RawMessage(`{"mcp":true}`)); err != nil {
		t.Fatal(err)
	}
	// Allowed, and answered that GitHub is not connected.
	asOther(otherCall{"GET", "/api/v1/github/repos", 409}, otherCall{"GET", "/api/v1/github/branches?repo=acme/widget", 409})
	// The web client's own token lists whatever the setting.
	if err := otherStore.SetPreferences(ctx, "alice", json.RawMessage(`{"mcp":false}`)); err != nil {
		t.Fatal(err)
	}
	dcr = mint(key, issuer, "outpost", "outpost", "alice", soon)
	asOther(otherCall{"GET", "/api/v1/github/repos", 409})
	otherAPI.Close()
	auth.OtherClients = false

	// The web client's exchanges go through this server, and only its own two grants do.
	api := httptest.NewServer((&Server{Auth: auth, Devices: &MemoryStore{}}).Handler())
	defer api.Close()
	post := func(form string) (int, string) {
		resp, err := http.Post(api.URL+"/api/v1/auth/token", "application/x-www-form-urlencoded", strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := make([]byte, 512)
		n, _ := resp.Body.Read(b)
		return resp.StatusCode, string(b[:n])
	}
	if code, body := post("grant_type=authorization_code&client_id=outpost&code=c0de&code_verifier=v"); code != 200 || !strings.Contains(body, "at-for-c0de") {
		t.Fatalf("code exchange: %d %s", code, body)
	}
	if code, body := post("grant_type=refresh_token&client_id=outpost&refresh_token=rt1"); code != 200 || !strings.Contains(body, "at-for-rt1") {
		t.Fatalf("refresh: %d %s", code, body)
	}
	for _, form := range []string{
		"grant_type=password&client_id=outpost&username=a&password=b",
		"grant_type=authorization_code&client_id=chalk&code=x",
		"grant_type=client_credentials&client_id=outpost",
		"grant_type=urn:ietf:params:oauth:grant-type:device_code&client_id=outpost-host&device_code=x",
	} {
		if code, _ := post(form); code != 400 {
			t.Errorf("%q was forwarded: %d", form, code)
		}
	}
	var cfg PublicConfig
	resp, _ := http.Get(api.URL + "/api/v1/config")
	json.NewDecoder(resp.Body).Decode(&cfg)
	resp.Body.Close()
	if cfg.AuthorizationEndpoint != issuer+"/auth" || cfg.ClientID != "outpost" {
		t.Fatalf("config: %+v", cfg)
	}
}

func TestPreferencesPreserveUnknownNumbers(t *testing.T) {
	h := newHarness(t)
	const path = "/api/v1/preferences"
	const token = "web:alice"
	const value = `"newer":{"large":9007199254740993}`
	for _, step := range []struct{ method, body string }{
		{"PUT", `{` + value + `}`},
		{"PUT", `{"quiet":false}`},
		{"GET", ""},
	} {
		code, body := h.do(step.method, path, token, step.body)
		if code != http.StatusOK || !strings.Contains(body, value) {
			t.Fatalf("%s = %d %s", step.method, code, body)
		}
	}
}

// How long machines keep completed sessions is one of the choices the apps offer, and each
// change moves a revision the server alone assigns, so machines can refuse an older one.
func TestSessionRetentionPreference(t *testing.T) {
	h := newHarness(t)
	const path = "/api/v1/preferences"
	var p struct {
		SessionRetentionDays     *int64
		SessionRetentionRevision int64
	}
	_, body := h.do("GET", path, "web:alice", "")
	json.Unmarshal([]byte(body), &p)
	if p.SessionRetentionDays == nil || *p.SessionRetentionDays != 0 || p.SessionRetentionRevision != 0 {
		t.Fatalf("by default: %s", body)
	}
	for _, bad := range []string{`3`, `"30"`, `30.5`, `-7`, `true`} {
		if code, _ := h.do("PUT", path, "web:alice", `{"sessionRetentionDays":`+bad+`}`); code != 422 {
			t.Fatalf("%s days: %d", bad, code)
		}
	}
	if code, _ := h.do("PUT", path, "web:alice", `{"sessionRetentionRevision":99999999999999}`); code != 422 {
		t.Fatalf("a client set the revision: %d", code)
	}
	code, body := h.do("PUT", path, "web:alice", `{"sessionRetentionDays":30}`)
	json.Unmarshal([]byte(body), &p)
	first := p.SessionRetentionRevision
	if code != 200 || *p.SessionRetentionDays != 30 || first == 0 {
		t.Fatalf("30 days: %d %s", code, body)
	}
	_, body = h.do("PUT", path, "web:alice", `{"quiet":false}`)
	json.Unmarshal([]byte(body), &p)
	if p.SessionRetentionRevision != first {
		t.Fatalf("another setting moved the revision: %s", body)
	}
	_, body = h.do("PUT", path, "web:alice", `{"sessionRetentionDays":null}`)
	p.SessionRetentionDays = nil
	json.Unmarshal([]byte(body), &p)
	if *p.SessionRetentionDays != 0 || p.SessionRetentionRevision <= first {
		t.Fatalf("back to the default: %s", body)
	}
}

// S1: groups of sessions are never kept on the server (docs/contract.md, section 10a). A
// preferences key that looks like it holds them is refused, whatever its case, and nothing of it
// is stored.
func TestPreferencesRefuseGroupKeys(t *testing.T) {
	h := newHarness(t)
	const path = "/api/v1/preferences"
	const canary = "CANARY-grp-7f3a91"
	for _, key := range []string{"groups", "activityGroups", "GROUP", "folded_group_ids", "myGroupLayout"} {
		code, body := h.do("PUT", path, "web:alice", `{"`+key+`":{"grp_0123":"`+canary+`"},"quiet":false}`)
		if code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %s", key, code, body)
		}
	}
	_, body := h.do("GET", path, "web:alice", "")
	if strings.Contains(body, canary) || strings.Contains(strings.ToLower(body), "group") || !strings.Contains(body, `"quiet":true`) {
		t.Fatalf("stored after a refusal: %s", body)
	}
	// Removing such a key is let through, and every key the apps use today is untouched.
	if code, body := h.do("PUT", path, "web:alice", `{"groups":null}`); code != 200 {
		t.Fatalf("removing: %d %s", code, body)
	}
	for _, k := range []string{"defaultMode", "defaultHarness", "defaultModel", "quiet", "shapeTelemetry", "wireDebug", "followUp", "workPhrases", "mcp", "mcpSteer", "mcpFullAccess", "mcpRevision", "sessionRetentionDays", "sessionRetentionRevision", "features"} {
		if groupPreference(map[string]any{k: true}) != "" {
			t.Fatalf("%s would be refused", k)
		}
	}
}

func TestPreferencesBelongToTheAccount(t *testing.T) {
	h := newHarness(t)
	if code, _ := h.do("GET", "/api/v1/preferences", "", ""); code != 401 {
		t.Fatalf("no sign-in: %d", code)
	}
	// Nothing saved: the defaults, with full access as the mode.
	code, body := h.do("GET", "/api/v1/preferences", "web:alice", "")
	if code != 200 || !strings.Contains(body, `"defaultMode":"full-access"`) || !strings.Contains(body, `"shapeTelemetry":false`) || !strings.Contains(body, `"wireDebug":false`) || !strings.Contains(body, `"workPhrases":true`) {
		t.Fatalf("defaults: %d %s", code, body)
	}
	// A change merges; a key this server does not know is kept for the client that does.
	code, body = h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultMode":"ask","somethingNewer":{"a":1}}`)
	if code != 200 || !strings.Contains(body, `"defaultMode":"ask"`) || !strings.Contains(body, `"somethingNewer":{"a":1}`) || !strings.Contains(body, `"quiet":true`) {
		t.Fatalf("after a change: %d %s", code, body)
	}
	_, body = h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultHarness":"codex"}`)
	if !strings.Contains(body, `"defaultMode":"ask"`) || !strings.Contains(body, `"defaultHarness":"codex"`) {
		t.Fatalf("a second change lost the first: %s", body)
	}
	// Another account sees none of it.
	if _, body := h.do("GET", "/api/v1/preferences", "web:bob", ""); !strings.Contains(body, `"defaultMode":"full-access"`) || strings.Contains(body, "codex") {
		t.Fatalf("bob sees: %s", body)
	}
	// The MCP service reads the Outpost MCP setting: off until turned on, and steering only
	// counts while MCP itself is on.
	if code, body := h.do("GET", "/api/v1/mcp-access", "web:alice", ""); code != 200 || body != `{"defaultMode":"ask","enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}`+"\n" {
		t.Fatalf("mcp access by default: %d %s", code, body)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpSteer":true}`)
	if _, body := h.do("GET", "/api/v1/mcp-access", "web:alice", ""); body != `{"defaultMode":"ask","enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}`+"\n" {
		t.Fatalf("steer without mcp: %s", body)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":true}`)
	if _, body := h.do("GET", "/api/v1/mcp-access", "web:alice", ""); body != `{"defaultMode":"ask","enabled":true,"fullAccess":true,"grok":true,"mcp_usage":true,"steer":true}`+"\n" {
		t.Fatalf("mcp and steer: %s", body)
	}
	_, before := h.do("GET", "/api/v1/preferences", "web:alice", "")
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpSteer":true}`)
	_, after := h.do("GET", "/api/v1/preferences", "web:alice", "")
	var b1, b2 struct{ McpRevision int64 }
	json.Unmarshal([]byte(before), &b1)
	json.Unmarshal([]byte(after), &b2)
	if b1.McpRevision == 0 || b2.McpRevision <= b1.McpRevision {
		t.Fatalf("the MCP revision did not move on: %d then %d", b1.McpRevision, b2.McpRevision)
	}
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpRevision":99999999999999}`); code != 422 {
		t.Fatalf("a client set the MCP revision: %d", code)
	}
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":"yes"}`); code != 422 {
		t.Fatalf("a bad mcp setting: %d", code)
	}
	// Steering is the whole grant. An app from when full access was a setting of its own still
	// sends mcpFullAccess: it is taken, not kept, moves no revision, and is reported as
	// steering is.
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpFullAccess":"yes"}`); code != 422 {
		t.Fatalf("a bad full access setting: %d", code)
	}
	code, body = h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpFullAccess":false}`)
	var b3 struct{ McpRevision int64 }
	json.Unmarshal([]byte(body), &b3)
	if code != 200 || !strings.Contains(body, `"mcpFullAccess":true`) || b3.McpRevision != b2.McpRevision {
		t.Fatalf("the old full access key: %d %s", code, body)
	}
	if _, body := h.do("GET", "/api/v1/mcp-access", "web:alice", ""); body != `{"defaultMode":"ask","enabled":true,"fullAccess":true,"grok":true,"mcp_usage":true,"steer":true}`+"\n" {
		t.Fatalf("mcp access with steering: %s", body)
	}
	_, body = h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpSteer":false}`)
	json.Unmarshal([]byte(body), &b3)
	if !strings.Contains(body, `"mcpFullAccess":false`) || b3.McpRevision <= b2.McpRevision {
		t.Fatalf("turning steering off left full access, or the revision: %s", body)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpSteer":true}`)
	if _, body := h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":false}`); !strings.Contains(body, `"mcpFullAccess":false`) {
		t.Fatalf("turning MCP off left full access: %s", body)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":true}`)
	if _, body := h.do("GET", "/api/v1/mcp-access", "web:bob", ""); body != `{"enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}`+"\n" {
		t.Fatalf("bob's mcp access: %s", body)
	}
	// A value a known key cannot have is refused, and null puts a key back to its default.
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"wireDebug":"yes"}`); code != 422 {
		t.Fatalf("invalid wire debug preference: %d", code)
	}
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultMode":"everything"}`); code != 422 {
		t.Fatalf("a bad mode: %d", code)
	}
	// palette is no longer a setting: an app from when it was may still send it, and it is kept
	// like any key this server does not know.
	if code, body := h.do("PUT", "/api/v1/preferences", "web:alice", `{"palette":"outpost"}`); code != 200 || !strings.Contains(body, `"palette":"outpost"`) {
		t.Fatalf("an old app's palette: %d %s", code, body)
	}
	if code, _ := h.do("PUT", "/api/v1/preferences", "web:alice", `[1]`); code != 400 {
		t.Fatalf("not an object: %d", code)
	}
	if _, body := h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultMode":null}`); !strings.Contains(body, `"defaultMode":"full-access"`) {
		t.Fatalf("after a reset: %s", body)
	}
}

// The MCP service reads the saved Default permissions for agent_create: only a mode the person
// saved, never the web app's own default, and never a value this server does not know.
func TestMCPAccessCarriesOnlyASavedDefaultMode(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	access := func() string {
		t.Helper()
		code, body := h.do("GET", "/api/v1/mcp-access", "web:alice", "")
		if code != 200 {
			t.Fatalf("mcp access: %d %s", code, body)
		}
		return strings.TrimSpace(body)
	}
	// Unset: no defaultMode, though the preferences document shows full access.
	if got := access(); got != `{"enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}` {
		t.Fatalf("unset: %s", got)
	}
	for _, mode := range []string{"ask", "accept-edits", "auto", "full-access"} {
		h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultMode":"`+mode+`"}`)
		if got := access(); got != `{"defaultMode":"`+mode+`","enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}` {
			t.Fatalf("%s: %s", mode, got)
		}
	}
	// A full-access default grants nothing: fullAccess follows steering alone.
	if got := access(); got != `{"defaultMode":"full-access","enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}` {
		t.Fatalf("full-access default without the grant: %s", got)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":true,"mcpSteer":true}`)
	if got := access(); got != `{"defaultMode":"full-access","enabled":true,"fullAccess":true,"grok":true,"mcp_usage":true,"steer":true}` {
		t.Fatalf("full-access default with steering: %s", got)
	}
	// A stored value the server does not know (an older or newer client wrote it) is left out.
	for _, bad := range []string{`"everything"`, `true`, `{"a":1}`} {
		if err := store.SetPreferences(context.Background(), "alice", json.RawMessage(`{"defaultMode":`+bad+`,"mcp":true,"mcpSteer":true}`)); err != nil {
			t.Fatal(err)
		}
		if got := access(); got != `{"enabled":true,"fullAccess":true,"grok":true,"mcp_usage":true,"steer":true}` {
			t.Fatalf("invalid %s: %s", bad, got)
		}
	}
	// Reset to the default: unset again.
	if err := store.SetPreferences(context.Background(), "alice", json.RawMessage(`{"defaultMode":"auto"}`)); err != nil {
		t.Fatal(err)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultMode":null}`)
	if got := access(); got != `{"enabled":false,"fullAccess":false,"grok":true,"mcp_usage":true,"steer":false}` {
		t.Fatalf("after a reset: %s", got)
	}
}

func TestShapesAreSharedOnlyByChoiceAndOnlyAsOutlines(t *testing.T) {
	h := newHarness(t)
	report := `{"agentVersion":"abc","shapes":[{"where":"item hologram","shape":{"type":"string","depth":"number","parts":[{"id":"string"}]}}]}`
	// Off by default: nothing is taken.
	if code, _ := h.do("POST", "/api/v1/shapes", "web:alice", report); code != 403 {
		t.Fatalf("reporting without the preference: %d", code)
	}
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"shapeTelemetry":true}`)
	if code, body := h.do("POST", "/api/v1/shapes", "web:alice", report); code != 200 || !strings.Contains(body, `"recorded":1`) {
		t.Fatalf("reporting: %d %s", code, body)
	}
	h.do("POST", "/api/v1/shapes", "web:alice", report)
	_, body := h.do("GET", "/api/v1/shapes", "web:alice", "")
	if strings.Count(body, `"where":"item hologram"`) != 1 || !strings.Contains(body, `"count":1`) {
		t.Fatalf("the same report twice: %s", body)
	}
	// Anything that is not an outline (a value where a type name belongs) is dropped.
	if _, body := h.do("POST", "/api/v1/shapes", "web:alice", `{"shapes":[{"where":"x","shape":{"text":"the user's secret prompt"}}]}`); !strings.Contains(body, `"recorded":0`) {
		t.Fatalf("content was accepted as a shape: %s", body)
	}
	if _, body := h.do("GET", "/api/v1/shapes", "web:bob", ""); strings.Contains(body, "hologram") {
		t.Fatalf("bob sees alice's shapes: %s", body)
	}
}

// removeAfterAdmission is a store where the owner's removal lands just after the first look at
// the device: the moment between admitting a reconnecting machine and registering its socket,
// when the removal finds no socket to close.
type removeAfterAdmission struct {
	*MemoryStore
	once sync.Once
}

func (s *removeAfterAdmission) Get(ctx context.Context, id string) (*Device, error) {
	d, err := s.MemoryStore.Get(ctx, id)
	if d != nil {
		s.once.Do(func() { s.MemoryStore.Remove(ctx, d.Owner, id) })
	}
	return d, err
}

func TestARemovalDuringAdmissionStillDropsTheSocket(t *testing.T) {
	store := &removeAfterAdmission{MemoryStore: &MemoryStore{}}
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store}).Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	ws, code := h.host("host:alice", "box1")
	if code != 101 {
		t.Fatalf("connect: %d", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := readHost(ctx, ws); websocket.CloseStatus(err) != closeRevoked {
		t.Fatalf("the removed machine's socket was not closed as revoked: %v", err)
	}
	if got := h.client(h.ticket("web:alice"), "box1"); got != sc.ReasonHostOffline {
		t.Fatalf("a browser reaching the removed machine: %s", got)
	}
}

func send(t *testing.T, method, url string, header map[string]string, body string) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// Every endpoint that changes state from a JSON body refuses a body not declared as JSON: a
// browser sends another page's form or text/plain post without asking first.
func TestJSONEndpointsRefuseOtherContentTypes(t *testing.T) {
	h := newHarness(t)
	h.do("PUT", "/api/v1/preferences", "web:alice", `{"shapeTelemetry":true}`)
	for _, c := range []struct{ method, path, token, body string }{
		{"POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`},
		{"PUT", "/api/v1/preferences", "web:alice", `{"quiet":false}`},
		{"POST", "/api/v1/shapes", "web:alice", `{"shapes":[{"where":"x","shape":{"a":"string"}}]}`},
	} {
		for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
			hdr := map[string]string{"Authorization": "Bearer " + c.token}
			if ct != "" {
				hdr["Content-Type"] = ct
			}
			if code := send(t, c.method, h.srv.URL+c.path, hdr, c.body); code != http.StatusUnsupportedMediaType {
				t.Errorf("%s %s as %q: %d", c.method, c.path, ct, code)
			}
		}
		hdr := map[string]string{"Authorization": "Bearer " + c.token, "Content-Type": "application/json; charset=utf-8"}
		if code := send(t, c.method, h.srv.URL+c.path, hdr, c.body); code != 200 {
			t.Errorf("%s %s as JSON: %d", c.method, c.path, code)
		}
	}
	if _, body := h.do("GET", "/api/v1/preferences", "web:alice", ""); !strings.Contains(body, `"quiet":false`) {
		t.Fatalf("preferences: %s", body)
	}
}

// Without sign-in every request acts for the one account, so the development server refuses
// what a page from another origin sends, and still serves its own page and plain clients.
func TestDevModeRefusesOtherOrigins(t *testing.T) {
	srv := httptest.NewServer((&Server{Auth: DevAuth{}, Devices: &MemoryStore{}, AutoEnrol: true}).Handler())
	t.Cleanup(srv.Close)
	own := srv.URL
	asJSON := map[string]string{"Content-Type": "application/json"}
	with := func(origin string) map[string]string {
		return map[string]string{"Content-Type": "application/json", "Origin": origin}
	}
	for _, origin := range []string{"https://evil.example", "http://localhost:1", "null", "file://"} {
		if code := send(t, "PUT", srv.URL+"/api/v1/preferences", with(origin), `{"quiet":false}`); code != 403 {
			t.Errorf("preferences from %q: %d", origin, code)
		}
		if code := send(t, "POST", srv.URL+"/api/v1/devices/enrol", with(origin), `{"deviceId":"box1"}`); code != 403 {
			t.Errorf("enrol from %q: %d", origin, code)
		}
		if code := send(t, "DELETE", srv.URL+"/api/v1/devices/box1", with(origin), ""); code != 403 {
			t.Errorf("remove from %q: %d", origin, code)
		}
	}
	if code := send(t, "PUT", srv.URL+"/api/v1/preferences", with(own), `{"quiet":false}`); code != 200 {
		t.Errorf("preferences from the server's own page: %d", code)
	}
	if code := send(t, "PUT", srv.URL+"/api/v1/preferences", asJSON, `{"quiet":true}`); code != 200 {
		t.Errorf("preferences with no Origin: %d", code)
	}
	if code := send(t, "PUT", srv.URL+"/api/v1/preferences", nil, `{"quiet":true}`); code != http.StatusUnsupportedMediaType {
		t.Errorf("preferences without a JSON content type: %d", code)
	}
}

// host.auth answers with the schema's result, ok included, for a token it takes.
func TestHostAuthAnswersOK(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`)
	ws, _ := h.host("host:alice", "box1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":"a1","method":"host.auth","params":{"token":"host:alice"}}`)); err != nil {
		t.Fatal(err)
	}
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var resp struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(data, &resp) != nil || resp.ID != "a1" {
			continue
		}
		if string(resp.Result) != `{"ok":true}` {
			t.Fatalf("host.auth result: %s", resp.Result)
		}
		return
	}
}

// readHost reads a raw host socket the way an agent from before host.prove sees it, minus the
// host.prove request itself, which such an agent answers with -32601 and the tests ignore.
func readHost(ctx context.Context, ws *websocket.Conn) (websocket.MessageType, []byte, error) {
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil || typ != websocket.MessageText || !strings.Contains(string(data), `"host.prove"`) {
			return typ, data, err
		}
	}
}

// The hosted MCP service receives the server's switches with the account's access level.
func TestMCPAccessCarriesHarnessSwitches(t *testing.T) {
	// And Inbox, which the service's question tools answer by.
	for _, feature := range []string{FeatureOpenCode, FeaturePi, FeatureInbox} {
		for _, enabled := range []bool{false, true} {
			var env []string
			if enabled {
				env = []string{"OUTPOST_FEATURE_" + strings.ToUpper(feature) + "=true"}
			}
			srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: FeaturesFromEnv(env)}).Handler())
			t.Cleanup(srv.Close)
			h := &harness{t: t, srv: srv}
			for _, path := range []string{"/api/v1/features", "/api/v1/mcp-access"} {
				code, body := h.do("GET", path, "web:alice", "")
				var values map[string]bool
				if code != 200 || json.Unmarshal([]byte(body), &values) != nil || values[feature] != enabled {
					t.Fatalf("%s %s=%v: %d %s", path, feature, enabled, code, body)
				}
				if path == "/api/v1/mcp-access" {
					want := map[string]bool{"enabled": false, "fullAccess": false, "steer": false, "mcp_usage": true, "grok": true}
					if enabled {
						want[feature] = true
					}
					if !maps.Equal(want, values) {
						t.Fatalf("MCP access %v, want %v", values, want)
					}
				}
			}
		}
	}
}

// Grok is not a switch any more: it is listed for every client and every MCP service, and the
// old setting changes nothing.
func TestGrokIsOnForEveryone(t *testing.T) {
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{FeatureGrok: false}}).Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	for _, path := range []string{"/api/v1/features", "/api/v1/mcp-access"} {
		if code, body := h.do("GET", path, "web:alice", ""); code != 200 || !strings.Contains(body, `"grok":true`) {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if code, body := h.do("PUT", "/api/v1/preferences", "web:alice", `{"defaultHarness":"grok"}`); code != 200 {
		t.Fatalf("grok as the default agent: %d %s", code, body)
	}
}

// Pi is a Labs option: each person turns it on for themselves, and only then may it be their
// default agent or reach the MCP tools.
func TestPiFollowsEachPersonsLabsChoice(t *testing.T) {
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}).Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, body := h.do("GET", "/api/v1/features/options", "web:alice", ""); code != 200 || !strings.Contains(body, `"name":"pi"`) {
		t.Fatalf("Labs options: %d %s", code, body)
	}
	pi := func(user string) (features, access bool) {
		for _, path := range []string{"/api/v1/features", "/api/v1/mcp-access"} {
			var values map[string]bool
			if code, body := h.do("GET", path, "web:"+user, ""); code != 200 || json.Unmarshal([]byte(body), &values) != nil {
				t.Fatalf("%s %s: %d %s", user, path, code, body)
			}
			if path == "/api/v1/features" {
				features = values["pi"]
			} else {
				access = values["pi"]
			}
		}
		return features, access
	}
	setDefault := func(user string) int {
		h.do("PUT", "/api/v1/preferences", "web:"+user, `{"defaultHarness":"codex"}`)
		code, _ := h.do("PUT", "/api/v1/preferences", "web:"+user, `{"defaultHarness":"pi"}`)
		return code
	}
	if f, a := pi("alice"); f || a || setDefault("alice") != 422 {
		t.Fatal("Pi before opting in")
	}
	if code, body := h.do("PUT", "/api/v1/features/options/pi", "web:alice", `{"on":true}`); code != 200 || !strings.Contains(body, `"choice":true`) {
		t.Fatalf("opt in: %d %s", code, body)
	}
	if f, a := pi("alice"); !f || !a || setDefault("alice") != 200 {
		t.Fatal("Pi after opting in")
	}
	if f, a := pi("bob"); f || a || setDefault("bob") != 422 {
		t.Fatal("Pi for someone who did not opt in")
	}
	if code, body := h.do("PUT", "/api/v1/features/options/pi", "web:alice", `{"on":null}`); code != 200 || strings.Contains(body, `"choice"`) {
		t.Fatalf("reset: %d %s", code, body)
	}
	if f, a := pi("alice"); f || a || setDefault("alice") != 422 {
		t.Fatal("Pi after the reset")
	}
}

// Usage in MCP is on for the MCP service, and it is not a flag.
func TestMCPUsageIsOnForEveryone(t *testing.T) {
	check := func(features Features) {
		t.Helper()
		srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: features}).Handler())
		t.Cleanup(srv.Close)
		h := &harness{t, srv}
		if code, body := h.do("GET", "/api/v1/features", "web:alice", ""); code != 200 || strings.Contains(body, `"mcp_usage"`) {
			t.Fatalf("still a flag: %d %s", code, body)
		}
		if code, body := h.do("GET", "/api/v1/mcp-access", "web:alice", ""); code != 200 || !strings.Contains(body, `"mcp_usage":true`) {
			t.Fatalf("mcp access: %d %s", code, body)
		}
	}
	check(nil)
	check(Features{"mcp_usage": false})
}

// Every harness a session can run may be the default agent, and the most headroom; nothing
// else. An optional harness requires its switch.
func TestDefaultAgentIsAnyHarness(t *testing.T) {
	for _, on := range []bool{false, true} {
		srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, Features: Features{FeatureOpenCode: !on, FeaturePi: on}}).Handler())
		t.Cleanup(srv.Close)
		h := &harness{t, srv}
		const path = "/api/v1/preferences"
		for _, agent := range append(slices.Clone(wire.Harnesses), "lowest-usage") {
			code, body := h.do("PUT", path, "web:alice", `{"defaultHarness":"`+string(agent)+`"}`)
			if agent == wire.HarnessPi && !on || agent == wire.HarnessOpencode && on {
				if code != 422 {
					t.Fatalf("%s with its switch off: %d %s", agent, code, body)
				}
				continue
			}
			if code != 200 || !strings.Contains(body, `"defaultHarness":"`+string(agent)+`"`) {
				t.Fatalf("pi %v, %s: %d %s", on, agent, code, body)
			}
		}
		for _, bad := range []string{`"unknown-cli"`, `"Claude"`, `""`, `1`, `true`, `["claude"]`} {
			if code, _ := h.do("PUT", path, "web:alice", `{"defaultHarness":`+bad+`}`); code != 422 {
				t.Fatalf("%s: %d", bad, code)
			}
		}
		// What an older client saved is kept: it is still valid, and changing something else
		// leaves it.
		h.do("PUT", path, "web:bob", `{"defaultHarness":"codex"}`)
		if code, body := h.do("PUT", path, "web:bob", `{"quiet":false}`); code != 200 || !strings.Contains(body, `"defaultHarness":"codex"`) {
			t.Fatalf("an older client's default: %d %s", code, body)
		}
	}
	// Pi saved while its switch was on stays saved when it goes off, and a client sending the
	// whole document back is not refused for it.
	store := &MemoryStore{}
	on := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store, Features: Features{FeaturePi: true}}).Handler())
	t.Cleanup(on.Close)
	(&harness{t, on}).do("PUT", "/api/v1/preferences", "web:carol", `{"defaultHarness":"pi"}`)
	off := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: store}).Handler())
	t.Cleanup(off.Close)
	h := &harness{t, off}
	if code, body := h.do("PUT", "/api/v1/preferences", "web:carol", `{"defaultHarness":"pi","quiet":false}`); code != 200 || !strings.Contains(body, `"defaultHarness":"pi"`) {
		t.Fatalf("pi kept after the switch went off: %d %s", code, body)
	}
}

// Claude artifacts is a Labs option for the web client alone: each person turns it on for
// themselves, and the MCP service is not told.
func TestClaudeArtifactsFollowsEachPersonsLabsChoice(t *testing.T) {
	srv := httptest.NewServer((&Server{Auth: tokenAuth{}, Devices: &MemoryStore{}}).Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, body := h.do("GET", "/api/v1/features/options", "web:alice", ""); code != 200 || !strings.Contains(body, `"name":"claude_artifacts"`) {
		t.Fatalf("Labs options: %d %s", code, body)
	}
	on := func(user, path string) bool {
		var values map[string]bool
		if code, body := h.do("GET", path, "web:"+user, ""); code != 200 || json.Unmarshal([]byte(body), &values) != nil {
			t.Fatalf("%s %s: %d %s", user, path, code, body)
		}
		_, listed := values[FeatureClaudeArtifacts]
		if path == "/api/v1/mcp-access" && listed {
			t.Fatalf("MCP access lists %s: %v", FeatureClaudeArtifacts, values)
		}
		return values[FeatureClaudeArtifacts]
	}
	if on("alice", "/api/v1/features") {
		t.Fatal("on before opting in")
	}
	if code, body := h.do("PUT", "/api/v1/features/options/claude_artifacts", "web:alice", `{"on":true}`); code != 200 || !strings.Contains(body, `"choice":true`) {
		t.Fatalf("opt in: %d %s", code, body)
	}
	if !on("alice", "/api/v1/features") || on("bob", "/api/v1/features") {
		t.Fatal("not alice's alone after opting in")
	}
	on("alice", "/api/v1/mcp-access")
	if code, body := h.do("PUT", "/api/v1/features/options/claude_artifacts", "web:alice", `{"on":null}`); code != 200 || strings.Contains(body, `"choice"`) {
		t.Fatalf("reset: %d %s", code, body)
	}
	if on("alice", "/api/v1/features") {
		t.Fatal("on after the reset")
	}
}
