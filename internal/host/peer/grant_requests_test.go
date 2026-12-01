package peer

import (
	"testing"
	"time"
)

func TestPendingRequestSurvivesRestartUntilItsDeadline(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	now := time.Now().UTC()
	request := GrantRequest{ClientID: "example", Scope: ScopeSteer, RequestedAt: now}
	if err := store.requestGrant(request); err != nil {
		t.Fatal(err)
	}
	later := &Store{Dir: store.Dir}
	retry := request
	retry.Scope, retry.RequestedAt = ScopeView, now.Add(time.Hour)
	if err := later.requestGrant(retry); err != nil {
		t.Fatal(err)
	}
	err := later.update(func(st *state) error {
		if len(st.Requests) != 1 || st.Requests[0] != request {
			t.Fatalf("duplicate changed the pending request: %+v", st.Requests)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	later.Expire(now.Add(requestLifetime))
	err = later.update(func(st *state) error {
		if len(st.Requests) != 0 || len(st.Peers) != 0 {
			t.Fatal("expired request left a request or a grant")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
