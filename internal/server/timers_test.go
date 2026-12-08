package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// checkTimerSummary: a count and the soonest time per machine, for the account's own machines only.
func checkTimerSummary(t *testing.T, store DeviceStore) {
	t.Helper()
	ctx := context.Background()
	for _, d := range []Device{{ID: "timers-box1", Owner: "timers-alice"}, {ID: "timers-box2", Owner: "timers-alice"}, {ID: "timers-box3", Owner: "timers-bob"}} {
		if err := store.Enrol(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	put := func(owner, device, id string, at time.Time) {
		t.Helper()
		if err := store.putWake(ctx, owner, device, wake{ID: id, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	put("timers-alice", "timers-box1", "00000000-0000-4000-8000-000000000001", at.Add(time.Hour))
	put("timers-alice", "timers-box1", "00000000-0000-4000-8000-000000000002", at)
	put("timers-bob", "timers-box3", "00000000-0000-4000-8000-000000000003", at)
	got, err := store.timerSummary(ctx, "timers-alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Device != "timers-box1" || got[0].Count != 2 || !got[0].NextAt.Equal(at) {
		t.Fatalf("alice's timers: %+v", got)
	}
	if got, _ := store.timerSummary(ctx, "timers-nobody"); len(got) != 0 {
		t.Fatalf("an account with no machines: %+v", got)
	}
}

func TestTimerSummaryInMemory(t *testing.T) { checkTimerSummary(t, &MemoryStore{}) }

func TestTimerSummaryInPostgres(t *testing.T) {
	p := openTestPostgres(t)
	checkTimerSummary(t, p)
}

func TestTimersEndpointShowsOnlyTheAccountsCountsAndTimes(t *testing.T) {
	store := &MemoryStore{}
	s := &Server{Auth: tokenAuth{}, Devices: store}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	h := &harness{t, srv}
	if code, _ := h.do("POST", "/api/v1/devices/enrol", "host:alice", `{"deviceId":"box1"}`); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	if err := store.putWake(context.Background(), "alice", "box1", wake{ID: "00000000-0000-4000-8000-000000000001", At: time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	code, body := h.do("GET", "/api/v1/timers", "web:alice", "")
	if code != 200 || body != `{"machines":[{"device":"box1","count":1,"nextAt":"2026-12-08T14:00:00Z"}]}`+"\n" {
		t.Fatalf("alice: %d %q", code, body)
	}
	if code, body := h.do("GET", "/api/v1/timers", "web:bob", ""); code != 200 || strings.Contains(body, "box1") {
		t.Fatalf("bob: %d %s", code, body)
	}
	if code, _ := h.do("GET", "/api/v1/timers", "host:alice", ""); code != 401 {
		t.Fatalf("a host token: %d", code)
	}
}
