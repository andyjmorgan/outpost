package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func testSealer(t *testing.T) *Sealer {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	s, err := NewSealer(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSealerRoundTripsAndBindsItsPlace(t *testing.T) {
	s := testSealer(t)
	v, err := s.Seal("gho_secret", "github_accounts.token\x00alice")
	if err != nil {
		t.Fatal(err)
	}
	if !sealed(v) || strings.Contains(v, "gho_secret") {
		t.Fatalf("not sealed: %q", v)
	}
	if again, _ := s.Seal("gho_secret", "github_accounts.token\x00alice"); again == v {
		t.Fatal("sealing twice gave the same value: the nonce is not random")
	}
	if got, err := s.Open(v, "github_accounts.token\x00alice"); err != nil || got != "gho_secret" {
		t.Fatalf("open: %q %v", got, err)
	}
	for _, other := range []string{"github_accounts.token\x00bob", "github_accounts.refresh_token\x00alice"} {
		if _, err := s.Open(v, other); err == nil {
			t.Fatalf("opened in another place: %q", other)
		}
	}
	if _, err := testSealer(t).Open(v, "github_accounts.token\x00alice"); err == nil {
		t.Fatal("opened with another key")
	}
	var none *Sealer
	if _, err := none.Open(v, "github_accounts.token\x00alice"); !errors.Is(err, ErrNoSealer) {
		t.Fatalf("opened without a key: %v", err)
	}
	// Plain values (rows from before sealing) and the empty string pass through.
	if got, _ := s.Open("gho_plain", "x"); got != "gho_plain" {
		t.Fatalf("plain: %q", got)
	}
	if v, _ := s.Seal("", "x"); v != "" {
		t.Fatalf("empty sealed to %q", v)
	}
}

func TestNewSealerRefusesABadKey(t *testing.T) {
	for _, key := range []string{"", "not base64!", base64.StdEncoding.EncodeToString(make([]byte, 16))} {
		if _, err := NewSealer(key); err == nil {
			t.Fatalf("accepted %q", key)
		}
	}
}

func TestPostgresSealsGitHubTokensAtRest(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	// Owners unique to the run: the test deletes one, and a deleted account stays refused.
	run := base64.RawURLEncoding.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	alice, bob := "seal-alice-"+run, "seal-bob-"+run
	// Sealing covers the whole table, with a key that dies with the test: start it empty, and
	// leave no row behind that a later test could not open.
	clear := func() {
		if _, err := p.pool.Exec(ctx, `TRUNCATE github_accounts`); err != nil {
			t.Fatal(err)
		}
	}
	clear()
	t.Cleanup(clear)
	stored := func(owner string) (token, refresh string) {
		t.Helper()
		if err := p.pool.QueryRow(ctx, `SELECT token, refresh_token FROM github_accounts WHERE owner = $1`, owner).Scan(&token, &refresh); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Rows written before sealing: one with a refresh token, one without.
	if err := p.SetGitHubAccount(ctx, alice, &GitHubAccount{Login: "a", Token: "alice-token", RefreshToken: "alice-refresh"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetGitHubAccount(ctx, bob, &GitHubAccount{Login: "b", Token: "bob-token"}); err != nil {
		t.Fatal(err)
	}
	if tok, _ := stored(alice); tok != "alice-token" {
		t.Fatalf("without a sealer the token is stored as it is: %q", tok)
	}

	s := testSealer(t)
	if err := p.UseSealer(ctx, s); err != nil {
		t.Fatal(err)
	}
	for owner, want := range map[string][2]string{alice: {"alice-token", "alice-refresh"}, bob: {"bob-token", ""}} {
		tok, ref := stored(owner)
		if !sealed(tok) || (want[1] != "") != sealed(ref) || strings.Contains(tok+ref, want[0]) {
			t.Fatalf("%s not sealed at rest: %q %q", owner, tok, ref)
		}
		a, err := p.GitHubAccount(ctx, owner)
		if err != nil || a.Token != want[0] || a.RefreshToken != want[1] {
			t.Fatalf("%s reads back: %+v %v", owner, a, err)
		}
	}

	// A refresh is compared and written through the seal.
	a, err := p.ChangeGitHubCredentials(ctx, alice, "alice-token", func(a *GitHubAccount) error {
		a.Token, a.RefreshToken = "alice-token-2", "alice-refresh-2"
		return nil
	})
	if err != nil || a.Token != "alice-token-2" {
		t.Fatalf("refresh: %+v %v", a, err)
	}
	if tok, ref := stored(alice); !sealed(tok) || !sealed(ref) {
		t.Fatalf("refreshed tokens stored plain: %q %q", tok, ref)
	}
	if a, _ := p.GitHubAccount(ctx, alice); a.Token != "alice-token-2" || a.RefreshToken != "alice-refresh-2" {
		t.Fatalf("after refresh: %+v", a)
	}

	// Sealing again at the next start changes nothing, and a store without the key refuses.
	before, _ := stored(alice)
	if err := p.UseSealer(ctx, s); err != nil {
		t.Fatal(err)
	}
	if after, _ := stored(alice); after != before {
		t.Fatal("a sealed token was sealed again")
	}
	if _, err := (&PostgresStore{pool: p.pool}).GitHubAccount(ctx, alice); !errors.Is(err, ErrNoSealer) {
		t.Fatalf("read without the key: %v", err)
	}

	// Deleting the account hands the revoker the token in plain.
	var revoked string
	if err := p.DeleteAccount(ctx, bob, time.Now().Add(time.Hour), func(a *GitHubAccount) error { revoked = a.Token; return nil }); err != nil {
		t.Fatal(err)
	}
	if revoked != "bob-token" {
		t.Fatalf("revoked %q", revoked)
	}
}

func TestSealerLookupIsKeyedAndStable(t *testing.T) {
	s := testSealer(t)
	a := s.Lookup("token", pushLookupContext)
	if len(a) != 32 || !bytes.Equal(a, s.Lookup("token", pushLookupContext)) {
		t.Fatalf("not a stable 32-byte hash: %x", a)
	}
	if bytes.Equal(a, s.Lookup("token", "elsewhere")) || bytes.Equal(a, testSealer(t).Lookup("token", pushLookupContext)) {
		t.Fatal("the hash does not depend on its place and key")
	}
	if sum := sha256.Sum256([]byte("token")); bytes.Equal(a, sum[:]) {
		t.Fatal("a bare hash")
	}
	var none *Sealer
	if none.Lookup("token", pushLookupContext) != nil {
		t.Fatal("a hash without a key")
	}
}
