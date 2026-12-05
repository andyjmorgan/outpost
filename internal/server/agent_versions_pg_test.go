package server

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

// Two server processes on one database: a change made through either (or by the CLI) is what
// both offer on the next request, with no restart.
func TestPostgresAgentVersionsAcrossPods(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	if _, err := p.pool.Exec(ctx, `TRUNCATE agent_target, agent_pins`); err != nil {
		t.Fatal(err)
	}
	if v, err := p.AgentTarget(ctx); err != nil || v != "" {
		t.Fatalf("no target yet: %q %v", v, err)
	}
	if err := p.SetAgentTarget(ctx, "latest"); err == nil {
		t.Fatal("a target that is not a version was stored")
	}
	for _, d := range []Device{{ID: "canary", Owner: "alice", Name: "easternkingdoms"}, {ID: "box2", Owner: "alice", Name: "twin"}, {ID: "box3", Owner: "bob", Name: "twin"}} {
		if err := p.Enrol(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if id, err := p.FindDevice(ctx, "EasternKingdoms"); err != nil || id != "canary" {
		t.Fatalf("by name: %q %v", id, err)
	}
	if _, err := p.FindDevice(ctx, "twin"); err == nil {
		t.Fatal("a name two machines share picked one")
	}
	if _, err := p.FindDevice(ctx, "nowhere"); err == nil {
		t.Fatal("a name nobody has")
	}
	if err := p.SetAgentPin(ctx, "nobody", "v0.1.3"); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("pinning a device that isn't enrolled: %v", err)
	}

	key := testSigningKey(t)
	bucket := newFakeR2(t)
	bucket.publish(key, "v0.1.2")
	bucket.publish(key, "v0.1.3")
	pods := make([]*pod, 2)
	for i := range pods {
		a := &AgentReleases{BaseURL: bucket.srv.URL, CacheDir: t.TempDir(), Versions: p, Auth: tokenAuth{}, Devices: p, Keys: trusted(key)}
		srv := httptest.NewServer(a.Handler())
		t.Cleanup(srv.Close)
		pods[i] = &pod{t: t, a: a, srv: srv}
	}
	canary := map[string][]string{"X-Device-Id": {"canary"}, "Authorization": {"Bearer host:alice"}}
	for _, step := range []struct {
		target, pin   string
		plain, pinned string
	}{
		{"v0.1.2", "", "v0.1.2", "v0.1.2"},
		{"v0.1.2", "v0.1.3", "v0.1.2", "v0.1.3"},
		{"v0.1.3", "", "v0.1.3", "v0.1.3"},
	} {
		if err := p.SetAgentTarget(ctx, step.target); err != nil {
			t.Fatal(err)
		}
		if err := p.SetAgentPin(ctx, "canary", step.pin); err != nil {
			t.Fatal(err)
		}
		for i, pd := range pods {
			if v := pd.latest(nil); v != step.plain {
				t.Errorf("pod %d, target %s: offers %s", i, step.target, v)
			}
			if v := pd.latest(canary); v != step.pinned {
				t.Errorf("pod %d, pin %q: the canary is offered %s", i, step.pin, v)
			}
		}
	}
	if err := p.SetAgentPin(ctx, "canary", "v0.1.3"); err != nil {
		t.Fatal(err)
	}
	if pins, err := p.AgentPins(ctx); err != nil || pins["canary"] != "v0.1.3" || len(pins) != 1 {
		t.Fatalf("pins: %v %v", pins, err)
	}
	// Removing the machine removes its pin.
	if _, err := p.Remove(ctx, "alice", "canary"); err != nil {
		t.Fatal(err)
	}
	if pins, _ := p.AgentPins(ctx); len(pins) != 0 {
		t.Fatalf("pins after removing the machine: %v", pins)
	}
	if err := p.SetAgentTarget(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if v, _ := p.AgentTarget(ctx); v != "" {
		t.Fatalf("cleared, yet %q", v)
	}
}
