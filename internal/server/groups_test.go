package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const groupCanary = "CANARY-grp-7f3a91"

// groupsAuth is tokenAuth plus "mcp:<owner>": a token another client was issued, as the MCP
// service forwards it. Only RelayToken takes it.
type groupsAuth struct{ tokenAuth }

func (a groupsAuth) RelayToken(ctx context.Context, t string) (string, error) {
	if owner, err := a.split(t, "mcp"); err == nil {
		return owner, nil
	}
	return a.tokenAuth.RelayToken(ctx, t)
}

type groupsRig struct {
	*harness
	store *MemoryStore
}

// newGroupsRig is a server whose accounts alice and bob each have one machine, with the groups
// switch on for alice only.
func newGroupsRig(t *testing.T) *groupsRig {
	store := &MemoryStore{Sealer: testSealer(t)}
	s := &Server{Auth: groupsAuth{}, Devices: store}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	r := &groupsRig{&harness{t, srv}, store}
	ctx := context.Background()
	for _, d := range []Device{{ID: "host-a", Owner: "alice"}, {ID: "host-b", Owner: "bob"}} {
		if err := store.Enrol(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	r.switches("alice", true)
	return r
}

func (r *groupsRig) switches(owner string, on bool) {
	r.t.Helper()
	for _, name := range []string{FeatureActivityGroups} {
		if code, body := r.do("PUT", "/api/v1/features/options/"+name, "web:"+owner, fmt.Sprintf(`{"on":%v}`, on)); code != 200 {
			r.t.Fatalf("%s: %d %s", name, code, body)
		}
	}
}

func (r *groupsRig) create(token, key, name string) (int, Group) {
	r.t.Helper()
	raw, _ := json.Marshal(map[string]string{"requestKey": key, "name": name})
	code, body := r.do("POST", "/api/v1/groups", token, string(raw))
	var g Group
	_ = json.Unmarshal([]byte(body), &g)
	return code, g
}

func (r *groupsRig) list(token string) (int, struct {
	Groups  []Group
	Members []GroupMember
}) {
	r.t.Helper()
	code, body := r.do("GET", "/api/v1/groups", token, "")
	var out struct {
		Groups  []Group
		Members []GroupMember
	}
	_ = json.Unmarshal([]byte(body), &out)
	return code, out
}

func TestGroupsNeedTheSwitch(t *testing.T) {
	r := newGroupsRig(t)
	if code, _ := r.do("GET", "/api/v1/groups", "web:bob", ""); code != 404 {
		t.Fatalf("switch off: %d", code)
	}
	_, body := r.do("GET", "/api/v1/features/options", "web:bob", "")
	if !strings.Contains(body, `"name":"activity_groups"`) {
		t.Fatalf("not offered in Labs: %s", body)
	}
	r.do("PUT", "/api/v1/features/options/"+FeatureActivityGroups, "web:bob", `{"on":true}`)
	if code, _ := r.do("GET", "/api/v1/groups", "web:bob", ""); code != 200 {
		t.Fatalf("switch on: %d", code)
	}
}

func TestGroupsLifecycle(t *testing.T) {
	r := newGroupsRig(t)
	const alice = "web:alice"
	code, g := r.create(alice, "key-1", "  "+groupCanary+"  ")
	if code != 201 || g.Name != groupCanary || !groupIDForm.MatchString(g.ID) || !strings.HasPrefix(g.Revision, "rev_") {
		t.Fatalf("create: %d %+v", code, g)
	}
	// A retry with the same key is the same group.
	if code, again := r.create(alice, "key-1", "something else"); code != 200 || again.ID != g.ID || again.Name != groupCanary {
		t.Fatalf("retry: %d %+v", code, again)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", 65), "two\nlines", "tab\there", "bell\a"} {
		if code, _ := r.create(alice, "key-bad", bad); code != 422 {
			t.Fatalf("name %q: %d", bad, code)
		}
	}
	if code, _ := r.create(alice, "", "No key"); code != 422 {
		t.Fatalf("no request key: %d", code)
	}

	// Membership: one group per session, machine must be the account's, group must exist.
	_, other := r.create(alice, "key-2", "Other")
	put := func(token, host, session, group string) int {
		code, _ := r.do("PUT", "/api/v1/groups/members/"+host+"/"+session, token, fmt.Sprintf(`{"groupId":%q}`, group))
		return code
	}
	if c := put(alice, "host-a", "ses_1", g.ID); c != 204 {
		t.Fatalf("add: %d", c)
	}
	if c := put(alice, "host-a", "ses_2", g.ID); c != 204 {
		t.Fatalf("add second: %d", c)
	}
	if c := put(alice, "host-a", "ses_2", other.ID); c != 204 {
		t.Fatalf("move: %d", c)
	}
	if c := put(alice, "host-b", "ses_9", g.ID); c != 404 {
		t.Fatalf("bob's machine: %d", c)
	}
	if c := put(alice, "host-a", "ses_3", "grp_"+strings.Repeat("0", 32)); c != 404 {
		t.Fatalf("unknown group: %d", c)
	}
	_, l := r.list(alice)
	if len(l.Groups) != 2 || len(l.Members) != 2 || l.Members[0] != (GroupMember{g.ID, "host-a", "ses_1"}) || l.Members[1] != (GroupMember{other.ID, "host-a", "ses_2"}) {
		t.Fatalf("list: %+v", l)
	}

	// Rename needs the current revision; a stale one gets the group as it is.
	code, body := r.do("PATCH", "/api/v1/groups/"+g.ID, alice, `{"name":"Renamed","revision":"`+g.Revision+`"}`)
	var renamed Group
	_ = json.Unmarshal([]byte(body), &renamed)
	if code != 200 || renamed.Name != "Renamed" || renamed.Revision == g.Revision {
		t.Fatalf("rename: %d %s", code, body)
	}
	if code, body := r.do("PATCH", "/api/v1/groups/"+g.ID, alice, `{"name":"Again","revision":"`+g.Revision+`"}`); code != 409 || !strings.Contains(body, renamed.Revision) {
		t.Fatalf("stale rename: %d %s", code, body)
	}
	if code, _ := r.do("DELETE", "/api/v1/groups/"+g.ID, alice, `{"revision":"`+g.Revision+`"}`); code != 409 {
		t.Fatalf("stale delete: %d", code)
	}
	// Delete takes its memberships with it.
	if code, _ := r.do("DELETE", "/api/v1/groups/"+g.ID, alice, `{"revision":"`+renamed.Revision+`"}`); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := r.do("DELETE", "/api/v1/groups/"+g.ID, alice, `{"revision":"`+renamed.Revision+`"}`); code != 404 {
		t.Fatalf("delete again: %d", code)
	}
	_, l = r.list(alice)
	if len(l.Groups) != 1 || len(l.Members) != 1 || l.Members[0].GroupID != other.ID {
		t.Fatalf("after delete: %+v", l)
	}
	// Taking a session out, also of none, is fine.
	for range 2 {
		if code, _ := r.do("DELETE", "/api/v1/groups/members/host-a/ses_2", alice, ""); code != 204 {
			t.Fatalf("remove member: %d", code)
		}
	}
	// Removing a machine forgets its memberships; deleting the account forgets the rest.
	put(alice, "host-a", "ses_4", other.ID)
	if _, err := r.store.Remove(context.Background(), "alice", "host-a"); err != nil {
		t.Fatal(err)
	}
	if _, l = r.list(alice); len(l.Members) != 0 || len(l.Groups) != 1 {
		t.Fatalf("after removing the machine: %+v", l)
	}
	if err := r.store.DeleteAccount(context.Background(), "alice", time.Now().Add(time.Hour), func(*GitHubAccount) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if gs, ms, _ := r.store.Groups(context.Background(), "alice"); len(gs) != 0 || len(ms) != 0 {
		t.Fatalf("after deleting the account: %v %v", gs, ms)
	}
}

// The groups API answers the account's own app, and Outpost MCP only at the level the account
// allows. Another account never learns a group exists.
func TestGroupsAuthorisation(t *testing.T) {
	r := newGroupsRig(t)
	_, g := r.create("web:alice", "key-1", groupCanary)
	r.do("PUT", "/api/v1/groups/members/host-a/ses_1", "web:alice", `{"groupId":"`+g.ID+`"}`)
	r.switches("bob", true)

	// Another account: its own empty list, and 404 for alice's group.
	if code, l := r.list("web:bob"); code != 200 || len(l.Groups) != 0 || len(l.Members) != 0 {
		t.Fatalf("bob lists: %d %+v", code, l)
	}
	for _, c := range []struct{ method, path, body string }{
		{"PATCH", "/api/v1/groups/" + g.ID, `{"name":"Mine","revision":"` + g.Revision + `"}`},
		{"DELETE", "/api/v1/groups/" + g.ID, `{"revision":"` + g.Revision + `"}`},
		{"PUT", "/api/v1/groups/members/host-b/ses_1", `{"groupId":"` + g.ID + `"}`},
		{"PUT", "/api/v1/groups/members/host-a/ses_1", `{"groupId":"` + g.ID + `"}`},
	} {
		if code, body := r.do(c.method, c.path, "web:bob", c.body); code != 404 || strings.Contains(body, groupCanary) {
			t.Fatalf("bob %s %s: %d %s", c.method, c.path, code, body)
		}
	}
	// bob's delete of alice's membership touches only his own (none).
	r.do("DELETE", "/api/v1/groups/members/host-a/ses_1", "web:bob", "")
	if _, l := r.list("web:alice"); len(l.Members) != 1 {
		t.Fatalf("bob removed alice's member: %+v", l)
	}

	// No sign-in, a host token: 401.
	for _, token := range []string{"", "host:alice"} {
		if code, _ := r.do("GET", "/api/v1/groups", token, ""); code != 401 {
			t.Fatalf("%q: %d", token, code)
		}
	}

	// Outpost MCP (a forwarded token): refused while the account does not allow MCP, read-only
	// until it allows steering.
	write := func() int {
		code, _ := r.create("mcp:alice", "key-mcp", "From MCP")
		return code
	}
	if code, body := r.do("GET", "/api/v1/groups", "mcp:alice", ""); code != 403 || strings.Contains(body, groupCanary) {
		t.Fatalf("mcp off: %d %s", code, body)
	}
	r.do("PUT", "/api/v1/preferences", "web:alice", `{"mcp":true}`)
	if code, l := r.list("mcp:alice"); code != 200 || len(l.Groups) != 1 || l.Groups[0].Name != groupCanary {
		t.Fatalf("mcp view lists: %d %+v", code, l)
	}
	if c := write(); c != 403 {
		t.Fatalf("mcp view writes: %d", c)
	}
	r.do("PUT", "/api/v1/preferences", "web:alice", `{"mcpSteer":true}`)
	if c := write(); c != 201 {
		t.Fatalf("mcp steer writes: %d", c)
	}
	// bob's forwarded token never sees alice's groups.
	r.do("PUT", "/api/v1/preferences", "web:bob", `{"mcp":true,"mcpSteer":true}`)
	if code, l := r.list("mcp:bob"); code != 200 || len(l.Groups) != 0 {
		t.Fatalf("bob's mcp: %d %+v", code, l)
	}
}

// Names are kept sealed, bound to their account and group, and a store with no key keeps none.
func TestGroupNamesAreSealed(t *testing.T) {
	r := newGroupsRig(t)
	_, g := r.create("web:alice", "key-1", groupCanary)
	r.store.grp.mu.Lock()
	stored := r.store.grp.groups["alice"][g.ID].Name
	r.store.grp.mu.Unlock()
	if !sealed(stored) || strings.Contains(stored, groupCanary) {
		t.Fatalf("stored as %q", stored)
	}
	if _, err := r.store.Sealer.Open(stored, groupNameContext("bob", g.ID)); err == nil {
		t.Fatal("opened for another account")
	}
	if _, err := r.store.Sealer.Open(stored, groupNameContext("alice", "grp_other")); err == nil {
		t.Fatal("opened for another group")
	}

	var logs strings.Builder
	keyless := &MemoryStore{}
	s := &Server{Auth: groupsAuth{}, Devices: keyless, Logf: func(f string, a ...any) { fmt.Fprintf(&logs, f+"\n", a...) }}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	h := &harness{t, srv}
	for _, name := range []string{FeatureActivityGroups} {
		h.do("PUT", "/api/v1/features/options/"+name, "web:alice", `{"on":true}`)
	}
	if code, body := h.do("POST", "/api/v1/groups", "web:alice", `{"requestKey":"k","name":"`+groupCanary+`"}`); code != 500 || strings.Contains(body, groupCanary) {
		t.Fatalf("without a key: %d %s", code, body)
	}
	if strings.Contains(logs.String(), groupCanary) || !strings.Contains(logs.String(), errNoDataKey.Error()) {
		t.Fatalf("logged: %q", logs.String())
	}
}

// The same against PostgreSQL: the row holds only the sealed name, and every way a group leaves
// the database opens it again.
func TestGroupsInPostgres(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	p.sealer = testSealer(t)
	for _, table := range []string{"groups", "group_members", "preferences"} {
		if _, err := p.pool.Exec(ctx, "DELETE FROM "+table); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Enrol(ctx, Device{ID: "host-pg", Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	g := Group{ID: "grp_" + randomHex(16), Name: groupCanary, Revision: "rev_1", CreatedAt: now, UpdatedAt: now}
	if _, created, err := p.CreateGroup(ctx, "alice", "k1", g); err != nil || !created {
		t.Fatalf("create: %v %v", created, err)
	}
	if again, created, err := p.CreateGroup(ctx, "alice", "k1", Group{ID: "grp_" + randomHex(16), Name: "x", Revision: "rev_x", CreatedAt: now, UpdatedAt: now}); err != nil || created || again.ID != g.ID || again.Name != groupCanary {
		t.Fatalf("retry: %+v %v %v", again, created, err)
	}
	var raw string
	if err := p.pool.QueryRow(ctx, `SELECT name FROM groups WHERE id = $1`, g.ID).Scan(&raw); err != nil || !sealed(raw) || strings.Contains(raw, groupCanary) {
		t.Fatalf("row: %q %v", raw, err)
	}
	if err := p.SetGroupMember(ctx, "alice", GroupMember{GroupID: g.ID, HostID: "host-pg", SessionID: "ses_1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetGroupMember(ctx, "bob", GroupMember{GroupID: g.ID, HostID: "host-pg", SessionID: "ses_1"}); !errors.Is(err, errGroupNotFound) {
		t.Fatalf("bob: %v", err)
	}
	gs, ms, err := p.Groups(ctx, "alice")
	if err != nil || len(gs) != 1 || gs[0].Name != groupCanary || len(ms) != 1 {
		t.Fatalf("groups: %+v %+v %v", gs, ms, err)
	}
	var stale *staleGroup
	if _, err := p.RenameGroup(ctx, "alice", g.ID, "rev_old", "New", "rev_2", now); !errors.As(err, &stale) || stale.Current.Name != groupCanary {
		t.Fatalf("stale rename: %v", err)
	}
	renamed, err := p.RenameGroup(ctx, "alice", g.ID, "rev_1", "New", "rev_2", now)
	if err != nil || renamed.Name != "New" || renamed.Revision != "rev_2" {
		t.Fatalf("rename: %+v %v", renamed, err)
	}
	if _, err := p.Remove(ctx, "alice", "host-pg"); err != nil {
		t.Fatal(err)
	}
	if _, ms, _ := p.Groups(ctx, "alice"); len(ms) != 0 {
		t.Fatalf("members after removing the machine: %+v", ms)
	}
	if err := p.DeleteGroup(ctx, "alice", g.ID, "rev_2"); err != nil {
		t.Fatal(err)
	}
	if gs, _, _ := p.Groups(ctx, "alice"); len(gs) != 0 {
		t.Fatalf("after delete: %+v", gs)
	}
}
