package server

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Groups on Activity (docs/contract.md, section 10b). A group is the account's: an opaque id, a
// name and a revision. Members are sessions named by machine and session id, one group each.
// The name is sealed wherever it is kept; nothing else about a group is text from the person.

// Group is one group as the API serves it.
type Group struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Revision  string    `json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Folded says the group is folded on Activity, on every device, or nil for the apps' default
	// (folded while nothing in it is open). Changing it is not a rename: the revision stays.
	Folded   *bool `json:"folded,omitempty"`
	position int64 // the account's order, smallest first; a new group goes on top
}

// orderGroups puts groups in the account's order: by position, then newest first, so groups
// made before there was an order keep a stable one.
func orderGroups(gs []Group) {
	sort.SliceStable(gs, func(i, j int) bool {
		a, b := gs[i], gs[j]
		if a.position != b.position {
			return a.position < b.position
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID < b.ID
	})
}

// reorder is the order SetGroupOrder makes from the current one: groups the list leaves out
// (made since the caller last looked) first, as they were, then the listed ones in its order.
// Ids that name no group are ignored.
func reorder(current []Group, ids []string) []string {
	listed := map[string]bool{}
	exists := map[string]bool{}
	for _, g := range current {
		exists[g.ID] = true
	}
	var out []string
	for _, g := range current {
		if !slices.Contains(ids, g.ID) {
			out = append(out, g.ID)
		}
	}
	for _, id := range ids {
		if exists[id] && !listed[id] {
			listed[id] = true
			out = append(out, id)
		}
	}
	return out
}

// GroupMember puts one session (on one machine) in one group.
type GroupMember struct {
	GroupID   string `json:"groupId"`
	HostID    string `json:"hostId"`
	SessionID string `json:"sessionId"`
}

const (
	maxGroups       = 500
	maxGroupMembers = 10000
)

var (
	errGroupNotFound = errors.New("no such group")
	errGroupLimit    = errors.New("too many groups or members")
	errNoDataKey     = errors.New("groups need OUTPOST_DATA_KEY")
)

// staleGroup is a rename or delete based on an old revision; Current is the group as it is.
type staleGroup struct{ Current Group }

func (*staleGroup) Error() string { return "the group has changed" }

// GroupStore keeps groups and memberships.
type GroupStore interface {
	Groups(ctx context.Context, owner string) ([]Group, []GroupMember, error)
	// CreateGroup makes g unless owner already made one with requestKey; created says which.
	CreateGroup(ctx context.Context, owner, requestKey string, g Group) (Group, bool, error)
	// RenameGroup sets the name and the new revision if revision is current.
	RenameGroup(ctx context.Context, owner, id, revision, name, newRevision string, at time.Time) (Group, error)
	DeleteGroup(ctx context.Context, owner, id, revision string) error
	// SetGroupMember puts a session of one of owner's machines in one of owner's groups.
	SetGroupMember(ctx context.Context, owner string, m GroupMember) error
	RemoveGroupMember(ctx context.Context, owner, hostID, sessionID string) error
	// SetGroupOrder puts the account's groups in the order of ids (see reorder).
	SetGroupOrder(ctx context.Context, owner string, ids []string) error
	SetGroupFolded(ctx context.Context, owner, id string, folded *bool) error
}

// groupNameContext is the associated data a group's name is sealed with: its table and column,
// its account and its id, so a name copied to another row, column or account does not open.
func groupNameContext(owner, id string) string {
	return "groups.name\x00" + owner + "\x00" + id
}

// sealGroupName seals a name. Unlike the GitHub tokens there is no plain fallback: a store
// without a key keeps no names at all.
func sealGroupName(s *Sealer, owner, id, name string) (string, error) {
	if s == nil {
		return "", errNoDataKey
	}
	return s.Seal(name, groupNameContext(owner, id))
}

func openGroupName(s *Sealer, owner, id, sealedName string) (string, error) {
	if s == nil {
		return "", errNoDataKey
	}
	if !sealed(sealedName) {
		return "", errors.New("group name: not sealed")
	}
	return s.Open(sealedName, groupNameContext(owner, id))
}

// --- In memory ---

type memGroup struct {
	Group      // Name holds the sealed name
	requestKey string
}

type memoryGroups struct {
	mu      sync.Mutex
	groups  map[string]map[string]*memGroup // owner, id
	members map[string]map[[2]string]string // owner, {host, session}, group id
}

func (m *MemoryStore) groupsOf(owner string) (map[string]*memGroup, map[[2]string]string) {
	if m.grp.groups == nil {
		m.grp.groups = map[string]map[string]*memGroup{}
		m.grp.members = map[string]map[[2]string]string{}
	}
	if m.grp.groups[owner] == nil {
		m.grp.groups[owner] = map[string]*memGroup{}
		m.grp.members[owner] = map[[2]string]string{}
	}
	return m.grp.groups[owner], m.grp.members[owner]
}

func (m *MemoryStore) openGroup(owner string, g *memGroup) (Group, error) {
	out := g.Group
	var err error
	out.Name, err = openGroupName(m.Sealer, owner, g.ID, g.Name)
	return out, err
}

func (m *MemoryStore) Groups(_ context.Context, owner string) ([]Group, []GroupMember, error) {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, members := m.groupsOf(owner)
	gs := []Group{}
	for _, g := range groups {
		open, err := m.openGroup(owner, g)
		if err != nil {
			return nil, nil, err
		}
		gs = append(gs, open)
	}
	orderGroups(gs)
	ms := []GroupMember{}
	for k, id := range members {
		ms = append(ms, GroupMember{GroupID: id, HostID: k[0], SessionID: k[1]})
	}
	sort.Slice(ms, func(i, j int) bool {
		return ms[i].HostID < ms[j].HostID || ms[i].HostID == ms[j].HostID && ms[i].SessionID < ms[j].SessionID
	})
	return gs, ms, nil
}

func (m *MemoryStore) CreateGroup(_ context.Context, owner, requestKey string, g Group) (Group, bool, error) {
	m.mu.Lock()
	deleted := m.accountDeleted(owner)
	m.mu.Unlock()
	if deleted {
		return Group{}, false, errAccountDeleted
	}
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, _ := m.groupsOf(owner)
	for _, old := range groups {
		if old.requestKey == requestKey {
			open, err := m.openGroup(owner, old)
			return open, false, err
		}
	}
	if len(groups) >= maxGroups {
		return Group{}, false, errGroupLimit
	}
	name, err := sealGroupName(m.Sealer, owner, g.ID, g.Name)
	if err != nil {
		return Group{}, false, err
	}
	stored := &memGroup{Group: g, requestKey: requestKey}
	stored.Name = name
	for _, old := range groups {
		stored.position = min(stored.position, old.position-1)
	}
	g.position = stored.position
	groups[g.ID] = stored
	return g, true, nil
}

func (m *MemoryStore) RenameGroup(_ context.Context, owner, id, revision, name, newRevision string, at time.Time) (Group, error) {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, _ := m.groupsOf(owner)
	g, ok := groups[id]
	if !ok {
		return Group{}, errGroupNotFound
	}
	if g.Revision != revision {
		open, err := m.openGroup(owner, g)
		if err != nil {
			return Group{}, err
		}
		return Group{}, &staleGroup{open}
	}
	sealedName, err := sealGroupName(m.Sealer, owner, id, name)
	if err != nil {
		return Group{}, err
	}
	g.Name, g.Revision, g.UpdatedAt = sealedName, newRevision, at
	return m.openGroup(owner, g)
}

func (m *MemoryStore) DeleteGroup(_ context.Context, owner, id, revision string) error {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, members := m.groupsOf(owner)
	g, ok := groups[id]
	if !ok {
		return errGroupNotFound
	}
	if g.Revision != revision {
		open, err := m.openGroup(owner, g)
		if err != nil {
			return err
		}
		return &staleGroup{open}
	}
	delete(groups, id)
	for k, gid := range members {
		if gid == id {
			delete(members, k)
		}
	}
	return nil
}

func (m *MemoryStore) SetGroupMember(_ context.Context, owner string, gm GroupMember) error {
	m.mu.Lock()
	d, ok := m.devices[gm.HostID]
	m.mu.Unlock()
	if !ok || d.Owner != owner {
		return errGroupNotFound
	}
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, members := m.groupsOf(owner)
	if groups[gm.GroupID] == nil {
		return errGroupNotFound
	}
	k := [2]string{gm.HostID, gm.SessionID}
	if _, ok := members[k]; !ok && len(members) >= maxGroupMembers {
		return errGroupLimit
	}
	members[k] = gm.GroupID
	return nil
}

func (m *MemoryStore) RemoveGroupMember(_ context.Context, owner, hostID, sessionID string) error {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	_, members := m.groupsOf(owner)
	delete(members, [2]string{hostID, sessionID})
	return nil
}

func (m *MemoryStore) SetGroupOrder(_ context.Context, owner string, ids []string) error {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, _ := m.groupsOf(owner)
	current := []Group{}
	for _, g := range groups {
		current = append(current, g.Group)
	}
	orderGroups(current)
	for i, id := range reorder(current, ids) {
		groups[id].position = int64(i)
	}
	return nil
}

func (m *MemoryStore) SetGroupFolded(_ context.Context, owner, id string, folded *bool) error {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	groups, _ := m.groupsOf(owner)
	g, ok := groups[id]
	if !ok {
		return errGroupNotFound
	}
	g.Folded = folded
	return nil
}

// forgetGroups drops an account's groups, or with hostID only one machine's memberships.
func (m *MemoryStore) forgetGroups(owner, hostID string) {
	m.grp.mu.Lock()
	defer m.grp.mu.Unlock()
	if hostID == "" {
		delete(m.grp.groups, owner)
		delete(m.grp.members, owner)
		return
	}
	for k := range m.grp.members[owner] {
		if k[0] == hostID {
			delete(m.grp.members[owner], k)
		}
	}
}

// --- PostgreSQL ---

const groupsSchema = `
CREATE TABLE IF NOT EXISTS groups (
	id          text PRIMARY KEY,
	owner       text NOT NULL,
	request_key text NOT NULL,
	name        text NOT NULL,
	revision    text NOT NULL,
	created_at  timestamptz NOT NULL,
	updated_at  timestamptz NOT NULL,
	UNIQUE (owner, request_key)
);
CREATE INDEX IF NOT EXISTS groups_owner ON groups (owner);
CREATE TABLE IF NOT EXISTS group_members (
	owner      text NOT NULL,
	host_id    text NOT NULL,
	session_id text NOT NULL,
	group_id   text NOT NULL,
	PRIMARY KEY (owner, host_id, session_id)
);
CREATE INDEX IF NOT EXISTS group_members_group ON group_members (group_id);
ALTER TABLE groups ADD COLUMN IF NOT EXISTS position bigint NOT NULL DEFAULT 0;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS folded boolean;`

const groupColumns = `id, name, revision, created_at, updated_at, folded, position`

func (p *PostgresStore) scanGroup(owner string, row pgx.Row) (Group, error) {
	var g Group
	if err := row.Scan(&g.ID, &g.Name, &g.Revision, &g.CreatedAt, &g.UpdatedAt, &g.Folded, &g.position); err != nil {
		if isNoRows(err) {
			return Group{}, errGroupNotFound
		}
		return Group{}, err
	}
	var err error
	g.Name, err = openGroupName(p.sealer, owner, g.ID, g.Name)
	return g, err
}

func (p *PostgresStore) Groups(ctx context.Context, owner string) ([]Group, []GroupMember, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+groupColumns+` FROM groups WHERE owner = $1 ORDER BY position, created_at DESC, id`, owner)
	if err != nil {
		return nil, nil, err
	}
	gs := []Group{}
	for rows.Next() {
		g, err := p.scanGroup(owner, rows)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		gs = append(gs, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	mrows, err := p.pool.Query(ctx, `SELECT group_id, host_id, session_id FROM group_members WHERE owner = $1 ORDER BY host_id, session_id`, owner)
	if err != nil {
		return nil, nil, err
	}
	ms, err := pgx.CollectRows(mrows, func(r pgx.CollectableRow) (GroupMember, error) {
		var m GroupMember
		return m, r.Scan(&m.GroupID, &m.HostID, &m.SessionID)
	})
	if err != nil {
		return nil, nil, err
	}
	if ms == nil {
		ms = []GroupMember{}
	}
	return gs, ms, nil
}

func (p *PostgresStore) CreateGroup(ctx context.Context, owner, requestKey string, g Group) (Group, bool, error) {
	var out Group
	created := false
	err := p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		// One create at a time per account, so the count and the key check hold.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 7411003))`, owner); err != nil {
			return err
		}
		old, err := p.scanGroup(owner, tx.QueryRow(ctx, `SELECT `+groupColumns+` FROM groups WHERE owner = $1 AND request_key = $2`, owner, requestKey))
		if err == nil {
			out = old
			return nil
		}
		if !errors.Is(err, errGroupNotFound) {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM groups WHERE owner = $1`, owner).Scan(&n); err != nil {
			return err
		}
		if n >= maxGroups {
			return errGroupLimit
		}
		name, err := sealGroupName(p.sealer, owner, g.ID, g.Name)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO groups (id, owner, request_key, name, revision, created_at, updated_at, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, (SELECT coalesce(min(position), 1) - 1 FROM groups WHERE owner = $2)) RETURNING position`,
			g.ID, owner, requestKey, name, g.Revision, g.CreatedAt, g.UpdatedAt).Scan(&g.position); err != nil {
			return err
		}
		out, created = g, true
		return nil
	})
	return out, created, err
}

// lockGroup reads a group for update inside tx and checks its revision.
func (p *PostgresStore) lockGroup(ctx context.Context, tx pgx.Tx, owner, id, revision string) error {
	g, err := p.scanGroup(owner, tx.QueryRow(ctx, `SELECT `+groupColumns+` FROM groups WHERE owner = $1 AND id = $2 FOR UPDATE`, owner, id))
	if err != nil {
		return err
	}
	if g.Revision != revision {
		return &staleGroup{g}
	}
	return nil
}

func (p *PostgresStore) RenameGroup(ctx context.Context, owner, id, revision, name, newRevision string, at time.Time) (Group, error) {
	var out Group
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := p.lockGroup(ctx, tx, owner, id, revision); err != nil {
			return err
		}
		sealedName, err := sealGroupName(p.sealer, owner, id, name)
		if err != nil {
			return err
		}
		out, err = p.scanGroup(owner, tx.QueryRow(ctx, `UPDATE groups SET name = $3, revision = $4, updated_at = $5 WHERE owner = $1 AND id = $2 RETURNING `+groupColumns,
			owner, id, sealedName, newRevision, at))
		return err
	})
	return out, err
}

func (p *PostgresStore) DeleteGroup(ctx context.Context, owner, id, revision string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := p.lockGroup(ctx, tx, owner, id, revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM group_members WHERE owner = $1 AND group_id = $2`, owner, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM groups WHERE owner = $1 AND id = $2`, owner, id)
		return err
	})
}

func (p *PostgresStore) SetGroupMember(ctx context.Context, owner string, m GroupMember) error {
	return p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM devices WHERE id = $1 AND owner = $2) AND EXISTS (SELECT 1 FROM groups WHERE id = $3 AND owner = $2)`,
			m.HostID, owner, m.GroupID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errGroupNotFound
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM group_members WHERE owner = $1`, owner).Scan(&n); err != nil {
			return err
		}
		if n >= maxGroupMembers {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM group_members WHERE owner = $1 AND host_id = $2 AND session_id = $3)`, owner, m.HostID, m.SessionID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return errGroupLimit
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO group_members (owner, host_id, session_id, group_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (owner, host_id, session_id) DO UPDATE SET group_id = EXCLUDED.group_id`, owner, m.HostID, m.SessionID, m.GroupID)
		return err
	})
}

func (p *PostgresStore) RemoveGroupMember(ctx context.Context, owner, hostID, sessionID string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM group_members WHERE owner = $1 AND host_id = $2 AND session_id = $3`, owner, hostID, sessionID)
	return err
}

func (p *PostgresStore) SetGroupOrder(ctx context.Context, owner string, ids []string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// The same lock as a create, so a group made meanwhile is either seen here or goes on top after.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 7411003))`, owner); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, created_at, position FROM groups WHERE owner = $1`, owner)
		if err != nil {
			return err
		}
		current, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Group, error) {
			var g Group
			return g, r.Scan(&g.ID, &g.CreatedAt, &g.position)
		})
		if err != nil {
			return err
		}
		orderGroups(current)
		order := reorder(current, ids)
		_, err = tx.Exec(ctx, `UPDATE groups SET position = o.n - 1 FROM unnest($2::text[]) WITH ORDINALITY AS o(id, n) WHERE groups.owner = $1 AND groups.id = o.id`, owner, order)
		return err
	})
}

func (p *PostgresStore) SetGroupFolded(ctx context.Context, owner, id string, folded *bool) error {
	tag, err := p.pool.Exec(ctx, `UPDATE groups SET folded = $3 WHERE owner = $1 AND id = $2`, owner, id, folded)
	if err == nil && tag.RowsAffected() == 0 {
		return errGroupNotFound
	}
	return err
}
