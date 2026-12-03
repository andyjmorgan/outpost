package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/peer"
	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
	"github.com/andyjmorgan/outpost/internal/server"
)

// machine runs the real connection code for one device against srv, as the agent wires it.
func machine(t *testing.T, ctx context.Context, url, id string, prove bool) (*peer.Directory, context.CancelFunc) {
	t.Helper()
	static, err := sc.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	dir := &peer.Directory{Dir: t.TempDir(), Owner: "dev", DeviceID: id}
	cfg := conn.Config{URL: "ws" + strings.TrimPrefix(url, "http") + "/api/v1/hosts/connect", DeviceID: id,
		Hello:   func() wire.HostHelloParams { return wire.HostHelloParams{DeviceID: id, Protocol: wire.Protocol} },
		Backoff: []time.Duration{50 * time.Millisecond}, PingEvery: 200 * time.Millisecond,
		Announce: func(notify func(string, any) error) {
			_ = notify(wire.MethodHostKey, map[string]string{"publicKey": hex.EncodeToString(static.Public)})
		}}
	if prove {
		cfg.Directory = dir
		cfg.Prove = func(p wire.HostProveParams) (*wire.HostProveResult, error) { return peer.Prove(static, id, "dev", p) }
	}
	c := conn.New(cfg)
	cctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { c.Run(cctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return dir, func() { cancel(); <-done }
}

func listAccess(t *testing.T, url string) map[string]string {
	t.Helper()
	resp, err := http.Get(url + "/api/v1/hosts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Hosts []struct {
			HostID string `json:"hostId"`
			Online bool   `json:"online"`
			Access string `json:"access"`
		}
	}
	json.NewDecoder(resp.Body).Decode(&out)
	m := map[string]string{}
	for _, h := range out.Hosts {
		if h.Online {
			m[h.HostID] = h.Access
		}
	}
	return m
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMachinesProveTheirKeysAndLearnOfEachOther(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	srv := &server.Server{Auth: server.DevAuth{}, Devices: &server.MemoryStore{}, AutoEnrol: true, LocalMCP: true}
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	one, _ := machine(t, ctx, hs.URL, "one", true)
	two, stopTwo := machine(t, ctx, hs.URL, "two", true)
	// An agent from before host.prove still connects, and is shown as needing an update.
	machine(t, ctx, hs.URL, "old", false)
	waitFor(t, "both new machines to see each other", func() bool {
		return one.Ready() && two.Ready() && len(one.Siblings()) == 1 && len(two.Siblings()) == 1
	})
	if s := one.Siblings()[0]; s.DeviceID != "two" || s.Level != "view" {
		t.Fatalf("one sees %+v", s)
	}
	if local, sib := one.Switches(); !local || sib {
		t.Fatalf("switches: %t %t", local, sib)
	}
	waitFor(t, "the listing", func() bool {
		l := listAccess(t, hs.URL)
		return l["one"] == "applied" && l["two"] == "applied" && l["old"] == "update"
	})
	// Two goes away: one's cache is unchanged until something changes, and two's own cache
	// stops counting until it reconnects.
	stopTwo()
	if two.Ready() {
		t.Fatal("two's directory still counts after its socket ended")
	}
	if code := deleteDevice(t, hs.URL, "two"); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	waitFor(t, "the removal to reach one", func() bool { return len(one.Siblings()) == 0 })
}

func deleteDevice(t *testing.T, url, id string) int {
	req, _ := http.NewRequest("DELETE", url+"/api/v1/devices/"+id, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}
