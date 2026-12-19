package server

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// signinSchema keeps each machine's sign-in session and the sessions removals listed
// (signin.go). Both stay empty while FeatureRemoveEndsSignIn is off.
const signinSchema = `
ALTER TABLE devices ADD COLUMN IF NOT EXISTS session_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS devices_owner_session ON devices (owner, session_id) WHERE session_id <> '';
CREATE TABLE IF NOT EXISTS ended_sessions (
	owner      text NOT NULL,
	session_id text NOT NULL,
	removed_at timestamptz NOT NULL DEFAULT now(),
	ended_at   timestamptz,
	PRIMARY KEY (owner, session_id)
);
CREATE INDEX IF NOT EXISTS ended_sessions_pending ON ended_sessions (removed_at) WHERE ended_at IS NULL;`

type fenceKey struct{ owner, sid string }

func (m *MemoryStore) NoteSession(_ context.Context, owner, id, sid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok && d.Owner == owner {
		d.SessionID = sid
		m.devices[id] = d
	}
	return nil
}

func (m *MemoryStore) RemoveFencing(_ context.Context, owner, id string) (bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return false, "", nil
	}
	if d.SessionID != "" {
		if m.fences == nil {
			m.fences = map[fenceKey]FencedSession{}
		}
		k := fenceKey{owner, d.SessionID}
		f, ok := m.fences[k]
		if !ok {
			f = FencedSession{Owner: owner, SessionID: d.SessionID}
		}
		f.RemovedAt = time.Now().UTC()
		m.fences[k] = f
	}
	m.removeDevice(owner, id)
	m.bump(owner)
	return true, d.SessionID, nil
}

func (m *MemoryStore) Fenced(_ context.Context, owner, sid string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.fences[fenceKey{owner, sid}]
	return ok, nil
}

func (m *MemoryStore) SessionDevices(_ context.Context, owner, sid string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, d := range m.devices {
		if d.Owner == owner && sid != "" && d.SessionID == sid {
			n++
		}
	}
	return n, nil
}

func (m *MemoryStore) PendingSessions(_ context.Context, limit int) ([]FencedSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []FencedSession
	for _, f := range m.fences {
		if f.EndedAt == nil {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RemovedAt.Before(out[j].RemovedAt) })
	return out[:min(len(out), limit)], nil
}

func (m *MemoryStore) SessionEnded(_ context.Context, owner, sid string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := fenceKey{owner, sid}
	if f, ok := m.fences[k]; ok && f.EndedAt == nil {
		f.EndedAt = &at
		m.fences[k] = f
	}
	return nil
}

func (m *MemoryStore) DropEndedSessions(_ context.Context, before time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, f := range m.fences {
		if f.EndedAt != nil && f.EndedAt.Before(before) {
			delete(m.fences, k)
			n++
		}
	}
	return n, nil
}

func (p *PostgresStore) NoteSession(ctx context.Context, owner, id, sid string) error {
	_, err := p.pool.Exec(ctx, `UPDATE devices SET session_id = $3 WHERE id = $1 AND owner = $2 AND session_id <> $3`, id, owner, sid)
	return err
}

func (p *PostgresStore) RemoveFencing(ctx context.Context, owner, id string) (bool, string, error) {
	return p.remove(ctx, owner, id, true)
}

func (p *PostgresStore) Fenced(ctx context.Context, owner, sid string) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ended_sessions WHERE owner = $1 AND session_id = $2)`, owner, sid).Scan(&ok)
	return ok, err
}

func (p *PostgresStore) SessionDevices(ctx context.Context, owner, sid string) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE owner = $1 AND session_id = $2 AND session_id <> ''`, owner, sid).Scan(&n)
	return n, err
}

func (p *PostgresStore) PendingSessions(ctx context.Context, limit int) ([]FencedSession, error) {
	rows, err := p.pool.Query(ctx, `SELECT owner, session_id, removed_at FROM ended_sessions
		WHERE ended_at IS NULL ORDER BY removed_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FencedSession, error) {
		var f FencedSession
		err := row.Scan(&f.Owner, &f.SessionID, &f.RemovedAt)
		return f, err
	})
}

func (p *PostgresStore) SessionEnded(ctx context.Context, owner, sid string, at time.Time) error {
	_, err := p.pool.Exec(ctx, `UPDATE ended_sessions SET ended_at = $3 WHERE owner = $1 AND session_id = $2 AND ended_at IS NULL`, owner, sid, at)
	return err
}

func (p *PostgresStore) DropEndedSessions(ctx context.Context, before time.Time) (int, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM ended_sessions WHERE ended_at < $1`, before)
	return int(tag.RowsAffected()), err
}
