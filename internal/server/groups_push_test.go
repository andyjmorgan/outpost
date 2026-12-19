package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// quickGroupNotices shortens the notice's waits for a test.
func quickGroupNotices(t *testing.T) {
	tune(t, &groupsQuiet, 250*time.Millisecond)
	tune(t, &groupsMost, time.Second)
}

// groupsNotices counts the relay.groups notices m hears within d, failing on any other message.
func groupsNotices(t *testing.T, m *muxClient, d time.Duration) int {
	t.Helper()
	n := 0
	end := time.After(d)
	for {
		select {
		case msg := <-m.texts:
			if msg.Method != MethodRelayGroups || msg.ID != nil {
				t.Fatalf("an unexpected message: %s %s", msg.Method, msg.Params)
			}
			n++
		case err := <-m.closed:
			t.Fatalf("the socket closed: %v", err)
		case <-end:
			return n
		}
	}
}

// awaitGroupsNotice waits for one relay.groups notice and then for the socket to stay quiet,
// so a second notice for the same change would be seen.
func awaitGroupsNotice(t *testing.T, m *muxClient, what string) {
	t.Helper()
	select {
	case msg := <-m.texts:
		if msg.Method != MethodRelayGroups {
			t.Fatalf("%s: an unexpected message: %s %s", what, msg.Method, msg.Params)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the app was not told its groups changed", what)
	}
	if n := groupsNotices(t, m, groupsMost+500*time.Millisecond); n != 0 {
		t.Fatalf("%s: %d more notices for one change", what, n)
	}
}

// A membership change a machine makes over its socket (the on-device MCP server) reaches the
// account's open apps as one relay.groups, a burst of moves as one, and no other account.
func TestGroupChangesReachOpenApps(t *testing.T) {
	quickGroupNotices(t)
	r := newDirRig(t, &MemoryStore{Sealer: testSealer(t)})
	r.enrol("alice", "box1")
	r.enrol("bob", "box9")
	box := startRelayHost(t, r, "alice", "box1")
	browser := http.Header{"X-Outpost-Client": {"browser"}}
	app, _ := openMux(t, r.h.srv.URL, r.h.ticket("web:alice"), browser)
	phone, _ := openMux(t, r.h.srv.URL, r.h.ticketAs("web:alice", "ios"), http.Header{"X-Outpost-Client": {"ios"}})
	other, _ := openMux(t, r.h.srv.URL, r.h.ticket("web:bob"), browser)

	code, body := r.h.do("POST", "/api/v1/groups", "web:alice", `{"requestKey":"k1","name":"Outpost"}`)
	if code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	awaitGroupsNotice(t, app, "create")
	awaitGroupsNotice(t, phone, "create")
	list := box.ask(t, wire.MethodGroupsList, `{}`)
	var listed struct{ Groups []Group }
	if err := json.Unmarshal(list.Result, &listed); err != nil || len(listed.Groups) != 1 {
		t.Fatalf("list: %v %s", err, list.Result)
	}
	id := listed.Groups[0].ID

	if msg := box.ask(t, wire.MethodGroupsMember, `{"hostId":"box1","sessionId":"ses_0","groupId":"`+id+`"}`); msg.Error != nil {
		t.Fatalf("member: %+v", msg.Error)
	}
	awaitGroupsNotice(t, app, "one move")
	awaitGroupsNotice(t, phone, "one move")

	// Eight moves in a burst: one notice.
	for i := range 8 {
		if msg := box.ask(t, wire.MethodGroupsMember, fmt.Sprintf(`{"hostId":"box1","sessionId":"ses_%d","groupId":"%s"}`, i+1, id)); msg.Error != nil {
			t.Fatalf("member %d: %+v", i, msg.Error)
		}
	}
	if n := groupsNotices(t, app, groupsMost+500*time.Millisecond); n != 1 {
		t.Fatalf("a burst of eight moves sent %d notices, want 1", n)
	}

	// A refused change changes nothing and says nothing.
	if msg := box.ask(t, wire.MethodGroupsMember, `{"hostId":"box1","sessionId":"ses_1","groupId":"grp_`+fmt.Sprintf("%032d", 0)+`"}`); msg.Error == nil {
		t.Fatal("a move into an unknown group was taken")
	}
	if n := groupsNotices(t, app, groupsQuiet+500*time.Millisecond); n != 0 {
		t.Fatalf("a refused change sent %d notices", n)
	}
	if n := groupsNotices(t, other, 100*time.Millisecond); n != 0 {
		t.Fatalf("another account was told of alice's groups %d times", n)
	}
}

// A change made at one process reaches the account's app whose socket is at another.
func TestGroupChangesReachOtherProcesses(t *testing.T) {
	quickGroupNotices(t)
	c := newCluster(t, 2)
	for _, s := range c.s {
		switch st := s.Devices.(type) {
		case *MemoryStore:
			st.Sealer = testSealer(t)
		case *PostgresStore:
			st.sealer = testSealer(t)
			if _, err := st.pool.Exec(context.Background(), `DELETE FROM group_members; DELETE FROM groups`); err != nil {
				t.Fatal(err)
			}
		}
	}
	c.enrol("alice", "box1")
	app := c.mux(0, 1, "alice")
	code, body := c.h[0].do("POST", "/api/v1/groups", "web:alice", `{"requestKey":"k1","name":"Outpost"}`)
	if code != 201 {
		t.Fatalf("create: %d %s", code, body)
	}
	awaitGroupsNotice(t, app, "create at the other process")
	var g Group
	if err := json.Unmarshal([]byte(body), &g); err != nil {
		t.Fatal(err)
	}
	if code, body := c.h[0].do("PUT", "/api/v1/groups/members/box1/ses_1", "web:alice", `{"groupId":"`+g.ID+`"}`); code != 204 {
		t.Fatalf("member: %d %s", code, body)
	}
	awaitGroupsNotice(t, app, "a move at the other process")
}
