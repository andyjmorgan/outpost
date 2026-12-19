package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Apple push follows its own settings, not a switch: office dropped OUTPOST_FEATURE_APNS once it
// was retired, and push must stay on.
func TestAPNSFollowsItsSettings(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0600); err != nil {
		t.Fatal(err)
	}
	from := func(vars map[string]string) (*APNS, error) {
		return APNSFromEnv(func(k string) string { return vars[k] })
	}
	full := map[string]string{"OUTPOST_APNS_TEAM_ID": "TEAM", "OUTPOST_APNS_KEY_ID": "KID", "OUTPOST_APNS_KEY_FILE": path}

	// Nothing set: off, and no error, whatever the old switch says.
	if a, err := from(map[string]string{"OUTPOST_FEATURE_APNS": "true"}); a != nil || err != nil {
		t.Fatalf("no settings: %v %v", a, err)
	}
	// All set: on, without the switch and with it set off, on the default topic.
	for _, extra := range []string{"", "false"} {
		vars := map[string]string{"OUTPOST_FEATURE_APNS": extra}
		for k, v := range full {
			vars[k] = v
		}
		a, err := from(vars)
		if err != nil || a == nil || a.topic != "com.andyjmorgan.outpost" || a.team != "TEAM" {
			t.Fatalf("full settings, switch %q: %+v %v", extra, a, err)
		}
		s := &Server{APNS: a, Features: FeaturesFromEnv([]string{"OUTPOST_FEATURE_APNS=" + extra})}
		if !s.applePushOn() {
			t.Fatalf("push off with the switch %q", extra)
		}
	}
	// End to end, with no OUTPOST_FEATURE_APNS anywhere: the apps are told push is on, and a phone
	// registers.
	a, err := from(full)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Auth: tokenAuth{}, Devices: &MemoryStore{}, APNS: a, Features: FeaturesFromEnv(nil)}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { ts.Close(); srv.Close() })
	h := &harness{t, ts}
	if code, body := h.do("GET", "/api/v1/features", "web:alice", ""); code != 200 || !strings.Contains(body, `"apns":true`) {
		t.Fatalf("features without the switch: %d %s", code, body)
	}
	if code, body := h.do("PUT", "/api/v1/push/installations/"+installID, "web:alice", `{"token":"aabb","environment":"sandbox"}`); code != 204 {
		t.Fatalf("registration without the switch: %d %s", code, body)
	}
	// A topic of its own.
	full["OUTPOST_APNS_TOPIC"] = "com.example.app"
	if a, err := from(full); err != nil || a.topic != "com.example.app" {
		t.Fatalf("topic: %+v %v", a, err)
	}
	// Some but not all: an error, so a half-made setup fails at start instead of going quiet.
	for _, missing := range []string{"OUTPOST_APNS_TEAM_ID", "OUTPOST_APNS_KEY_ID", "OUTPOST_APNS_KEY_FILE"} {
		vars := map[string]string{}
		for k, v := range full {
			if k != missing {
				vars[k] = v
			}
		}
		if a, err := from(vars); err == nil || a != nil {
			t.Fatalf("without %s: %v %v", missing, a, err)
		}
	}
	// A key file that is not there: an error.
	full["OUTPOST_APNS_KEY_FILE"] = filepath.Join(t.TempDir(), "missing.p8")
	if _, err := from(full); err == nil {
		t.Fatal("missing key file accepted")
	}
}
