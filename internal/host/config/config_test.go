package config

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"
)

// The keyring adds a secret on every write. Unenrol must remove all of them, and a later write
// must not leave the previous token in place.
func TestKeychainKeepsASingleRefreshToken(t *testing.T) {
	items := map[string][]string{}
	key := func(service, user string) string { return service + "\x00" + user }
	keychainSet = func(service, user, password string) error {
		k := key(service, user)
		items[k] = append(items[k], password)
		return nil
	}
	keychainGet = func(service, user string) (string, error) {
		v := items[key(service, user)]
		if len(v) == 0 {
			return "", keyring.ErrNotFound
		}
		return v[0], nil
	}
	keychainDelete = func(service, user string) error {
		k := key(service, user)
		v := items[k]
		if len(v) == 0 {
			return keyring.ErrNotFound
		}
		items[k] = v[1:]
		return nil
	}
	t.Cleanup(func() {
		keychainSet = keyring.Set
		keychainGet = keyring.Get
		keychainDelete = keyring.Delete
	})

	st := &keychainStore{user: "dev"}
	items[key(keyringService, "dev")] = []string{"old", "current"}
	if err := st.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("after delete: %v", err)
	}
	if err := st.Set("new"); err != nil {
		t.Fatal(err)
	}
	if err := st.Set("newer"); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get()
	if err != nil || got != "newer" {
		t.Fatalf("token = %q, %v", got, err)
	}
	if n := len(items[key(keyringService, "dev")]); n != 1 {
		t.Fatalf("copies left = %d", n)
	}
}
