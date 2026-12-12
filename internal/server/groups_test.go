package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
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

// Groups come in the account's order: a new one first, then as PUT /groups/order put them. A fold
// is kept per group, changes no revision, and null puts it back to the apps' default.
func TestGroupOrderAndFolds(t *testing.T) {
	r := newGroupsRig(t)
	const alice = "web:alice"
	ids := func() []string {
		_, l := r.list(alice)
		var out []string
		for _, g := range l.Groups {
			out = append(out, g.ID)
		}
		return out
	}
	_, a := r.create(alice, "k-a", "A")
	_, b := r.create(alice, "k-b", "B")
	_, c := r.create(alice, "k-c", "C")
	if got := ids(); fmt.Sprint(got) != fmt.Sprint([]string{c.ID, b.ID, a.ID}) {
		t.Fatalf("new groups first: %v", got)
	}
	order := func(body string) int {
		code, _ := r.do("PUT", "/api/v1/groups/order", alice, body)
		return code
	}
	if code := order(fmt.Sprintf(`{"order":[%q,%q,%q]}`, a.ID, c.ID, b.ID)); code != 204 {
		t.Fatalf("order: %d", code)
	}
	if got := ids(); fmt.Sprint(got) != fmt.Sprint([]string{a.ID, c.ID, b.ID}) {
		t.Fatalf("after order: %v", got)
	}
	// A group made since, left out of a stale list, goes first; a deleted id is ignored.
	_, d := r.create(alice, "k-d", "D")
	gone := "grp_" + strings.Repeat("0", 32)
	if code := order(fmt.Sprintf(`{"order":[%q,%q,%q,%q]}`, b.ID, gone, a.ID, c.ID)); code != 204 {
		t.Fatalf("stale order: %d", code)
	}
	if got := ids(); fmt.Sprint(got) != fmt.Sprint([]string{d.ID, b.ID, a.ID, c.ID}) {
		t.Fatalf("after stale order: %v", got)
	}
	for _, bad := range []string{`{}`, `{"order":["nope"]}`, fmt.Sprintf(`{"order":[%q,%q]}`, a.ID, a.ID)} {
		if code := order(bad); code != 422 {
			t.Fatalf("order %s: %d", bad, code)
		}
	}
	if code := order(`{"order":[]}`); code != 204 || fmt.Sprint(ids()) != fmt.Sprint([]string{d.ID, b.ID, a.ID, c.ID}) {
		t.Fatalf("empty order changes nothing: %d %v", code, ids())
	}

	fold := func(id, v string) int {
		code, _ := r.do("PUT", "/api/v1/groups/"+id+"/folded", alice, `{"folded":`+v+`}`)
		return code
	}
	if code := fold(b.ID, "true"); code != 204 {
		t.Fatalf("fold: %d", code)
	}
	_, l := r.list(alice)
	if l.Groups[1].Folded == nil || !*l.Groups[1].Folded || l.Groups[1].Revision != b.Revision || l.Groups[0].Folded != nil {
		t.Fatalf("folded: %+v", l.Groups)
	}
	if code := fold(b.ID, "null"); code != 204 {
		t.Fatalf("unfold: %d", code)
	}
	if _, l = r.list(alice); l.Groups[1].Folded != nil {
		t.Fatalf("back to the default: %+v", l.Groups[1])
	}
	if code := fold(gone, "true"); code != 404 {
		t.Fatalf("unknown group: %d", code)
	}
	if code, _ := r.do("PUT", "/api/v1/groups/"+a.ID+"/folded", "web:bob", `{"folded":true}`); code != 404 {
		t.Fatalf("bob: %d", code)
	}
}

// Activity's layout that is not about groups follows the person in their preferences.
func TestActivityPreference(t *testing.T) {
	r := newGroupsRig(t)
	put := func(body string) int {
		code, _ := r.do("PUT", "/api/v1/preferences", "web:alice", body)
		return code
	}
	if code := put(`{"activity":{"groupBy":"groups","view":"cards","folded":{"complete":false,"ungrouped":true}}}`); code != 200 {
		t.Fatalf("set: %d", code)
	}
	_, body := r.do("GET", "/api/v1/preferences", "web:alice", "")
	if !strings.Contains(body, `"activity":{"folded":{"complete":false,"ungrouped":true},"groupBy":"groups","view":"cards"}`) {
		t.Fatalf("get: %s", body)
	}
	for _, bad := range []string{`{"activity":"rows"}`, `{"activity":{"groupBy":"machine"}}`, `{"activity":{"view":"grid"}}`,
		`{"activity":{"folded":{"grp_00000000000000000000000000000000":true}}}`, `{"activity":{"folded":{"complete":"yes"}}}`} {
		if code := put(bad); code != 422 {
			t.Fatalf("%s: %d", bad, code)
		}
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
	g2 := Group{ID: "grp_" + randomHex(16), Name: "Second", Revision: "rev_s", CreatedAt: now, UpdatedAt: now}
	if _, _, err := p.CreateGroup(ctx, "alice", "k2", g2); err != nil {
		t.Fatal(err)
	}
	if gs, _, _ := p.Groups(ctx, "alice"); len(gs) != 2 || gs[0].ID != g2.ID {
		t.Fatalf("a new group goes first: %+v", gs)
	}
	if err := p.SetGroupOrder(ctx, "alice", []string{g.ID, g2.ID}); err != nil {
		t.Fatal(err)
	}
	on := true
	if err := p.SetGroupFolded(ctx, "alice", g2.ID, &on); err != nil {
		t.Fatal(err)
	}
	if err := p.SetGroupFolded(ctx, "bob", g2.ID, &on); !errors.Is(err, errGroupNotFound) {
		t.Fatalf("bob's fold: %v", err)
	}
	if gs, _, _ := p.Groups(ctx, "alice"); len(gs) != 2 || gs[0].ID != g.ID || gs[1].Folded == nil || !*gs[1].Folded || gs[0].Folded != nil {
		t.Fatalf("order and fold: %+v", gs)
	}
	if err := p.DeleteGroup(ctx, "alice", g2.ID, "rev_s"); err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteGroup(ctx, "alice", g.ID, "rev_2"); err != nil {
		t.Fatal(err)
	}
	if gs, _, _ := p.Groups(ctx, "alice"); len(gs) != 0 {
		t.Fatalf("after delete: %+v", gs)
	}
}

// A machine's own connection reaches its account's groups (groups.*), for its on-device MCP
// server, with the HTTP API's rules and codes, and never another account's.
func TestGroupsOverAMachinesSocket(t *testing.T) {
	var mu sync.Mutex
	var logs strings.Builder
	r := newDirRig(t, &MemoryStore{Sealer: testSealer(t)})
	r.s.Logf = func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&logs, f+"\n", a...)
	}
	r.enrol("alice", "box1")
	r.enrol("bob", "box9")
	alice, bob := startRelayHost(t, r, "alice", "box1"), startRelayHost(t, r, "bob", "box9")
	refused := func(what string, msg *wire.Message, code int) {
		t.Helper()
		if msg.Error == nil || msg.Error.Code != code || strings.Contains(msg.Error.Message, groupCanary) {
			t.Fatalf("%s: want %d, got %+v %s", what, code, msg.Error, msg.Result)
		}
	}
	result := func(what string, msg *wire.Message, out any) {
		t.Helper()
		if msg.Error != nil || json.Unmarshal(msg.Result, out) != nil {
			t.Fatalf("%s: %+v %s", what, msg.Error, msg.Result)
		}
	}
	switches := func(owner string, on bool) {
		t.Helper()
		if code, body := r.h.do("PUT", "/api/v1/features/options/"+FeatureActivityGroups, "web:"+owner, fmt.Sprintf(`{"on":%v}`, on)); code != 200 {
			t.Fatalf("switch: %d %s", code, body)
		}
	}

	// The switch is the account's: off, every call is 404.
	refused("list, off", alice.ask(t, wire.MethodGroupsList, `{}`), 404)
	refused("create, off", alice.ask(t, wire.MethodGroupsCreate, `{"requestKey":"k1","name":"`+groupCanary+`"}`), 404)
	switches("alice", true)

	var group Group
	result("create", alice.ask(t, wire.MethodGroupsCreate, `{"requestKey":"k1","name":"  `+groupCanary+`  "}`), &group)
	if group.Name != groupCanary || !groupIDForm.MatchString(group.ID) {
		t.Fatalf("created %+v", group)
	}
	var again Group
	if result("retry", alice.ask(t, wire.MethodGroupsCreate, `{"requestKey":"k1","name":"other"}`), &again); again.ID != group.ID {
		t.Fatalf("a retry made another group: %+v", again)
	}
	refused("bad name", alice.ask(t, wire.MethodGroupsCreate, `{"requestKey":"k2","name":"two\nlines"}`), 422)
	refused("no key", alice.ask(t, wire.MethodGroupsCreate, `{"requestKey":"","name":"ok"}`), 422)
	refused("bad params", alice.ask(t, wire.MethodGroupsCreate, `{"name":7}`), wire.CodeBadParams)

	// Membership on the account's own machines, in its own groups; null takes a session out.
	ok := func(what, params string) {
		t.Helper()
		var empty map[string]any
		result(what, alice.ask(t, wire.MethodGroupsMember, params), &empty)
	}
	ok("member", `{"hostId":"box1","sessionId":"ses_1","groupId":"`+group.ID+`"}`)
	ok("member 2", `{"hostId":"box1","sessionId":"ses_2","groupId":"`+group.ID+`"}`)
	refused("bob's machine", alice.ask(t, wire.MethodGroupsMember, `{"hostId":"box9","sessionId":"ses_1","groupId":"`+group.ID+`"}`), 404)
	refused("unknown group", alice.ask(t, wire.MethodGroupsMember, `{"hostId":"box1","sessionId":"ses_1","groupId":"grp_`+strings.Repeat("0", 32)+`"}`), 404)
	ok("out", `{"hostId":"box1","sessionId":"ses_2","groupId":null}`)
	ok("out, absent", `{"hostId":"box1","sessionId":"ses_3"}`)
	var listed struct {
		Groups  []Group
		Members []GroupMember
	}
	if code, _ := r.h.do("PUT", "/api/v1/groups/"+group.ID+"/folded", "web:alice", `{"folded":true}`); code != 204 {
		t.Fatalf("fold: %d", code)
	}
	raw := alice.ask(t, wire.MethodGroupsList, `{}`)
	if strings.Contains(string(raw.Result), "folded") {
		t.Fatalf("a fold is the apps' layout, not on the machine wire: %s", raw.Result)
	}
	result("list", raw, &listed)
	if len(listed.Groups) != 1 || listed.Groups[0].Name != groupCanary || len(listed.Members) != 1 || listed.Members[0] != (GroupMember{group.ID, "box1", "ses_1"}) {
		t.Fatalf("list: %+v", listed)
	}

	// Rename needs the current revision; a stale one is 409 with the group as it is.
	var renamed Group
	result("rename", alice.ask(t, wire.MethodGroupsRename, `{"id":"`+group.ID+`","name":"Renamed","revision":"`+group.Revision+`"}`), &renamed)
	stale := alice.ask(t, wire.MethodGroupsRename, `{"id":"`+group.ID+`","name":"Again","revision":"`+group.Revision+`"}`)
	refused("stale rename", stale, 409)
	if current, _ := json.Marshal(stale.Error.Data); !strings.Contains(string(current), renamed.Revision) || !strings.Contains(string(current), `"Renamed"`) {
		t.Fatalf("stale rename's data: %s", current)
	}
	refused("rename, bad name", alice.ask(t, wire.MethodGroupsRename, `{"id":"`+group.ID+`","name":"","revision":"`+renamed.Revision+`"}`), 422)
	refused("rename, unknown", alice.ask(t, wire.MethodGroupsRename, `{"id":"grp_nope","name":"x","revision":"`+renamed.Revision+`"}`), 404)

	// Another account, its switch on, sees none of it and can change none of it.
	switches("bob", true)
	var theirs struct {
		Groups  []Group
		Members []GroupMember
	}
	if result("bob lists", bob.ask(t, wire.MethodGroupsList, `{}`), &theirs); len(theirs.Groups) != 0 || len(theirs.Members) != 0 {
		t.Fatalf("bob sees %+v", theirs)
	}
	refused("bob renames", bob.ask(t, wire.MethodGroupsRename, `{"id":"`+group.ID+`","name":"Mine","revision":"`+renamed.Revision+`"}`), 404)
	refused("bob joins", bob.ask(t, wire.MethodGroupsMember, `{"hostId":"box9","sessionId":"ses_1","groupId":"`+group.ID+`"}`), 404)
	var empty map[string]any
	result("bob takes out", bob.ask(t, wire.MethodGroupsMember, `{"hostId":"box1","sessionId":"ses_1"}`), &empty)
	if result("list again", alice.ask(t, wire.MethodGroupsList, `{}`), &listed); len(listed.Members) != 1 {
		t.Fatalf("bob took alice's session out: %+v", listed)
	}

	// The switch turned off again closes the socket's way too.
	switches("alice", false)
	refused("list, off again", alice.ask(t, wire.MethodGroupsList, `{}`), 404)

	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(logs.String(), groupCanary) {
		t.Fatalf("a group name was logged: %s", logs.String())
	}
}
