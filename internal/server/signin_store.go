package server

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// EndedSession is an identity-provider session a removed machine signed in with. While it is
// listed, a token from it adds no machine and changes no machine's key (signin.go).
type EndedSession struct {
	Owner, Session string
	RemovedAt      time.Time
	// EndedAt is when the identity provider was seen to no longer have the session. Nil while
	// it still has it: the call has not been made yet, or the session is shared with a machine
	// or a client that was not removed.
	EndedAt *time.Time
}

type signInStore interface {
	// NoteSession records the identity-provider session owner's device id signs in with.
	NoteSession(ctx context.Context, owner, id, session string) error
	// RemoveEnding is Remove, and in the same step lists the session the device signed in
	// with as ended. session is "" when none was known.
	RemoveEnding(ctx context.Context, owner, id string) (found bool, session string, err error)
	// EndedSession is owner's listing for session, or nil when it is not listed.
	EndedSession(ctx context.Context, owner, session string) (*EndedSession, error)
	// SessionMachines is how many of owner's devices sign in with session, or with one the
	// relay has not seen yet (a machine that has not connected since sessions were recorded):
	// any of those may be on this one.
	SessionMachines(ctx context.Context, owner, session string) (int, error)
	// DueSessionEnds takes up to n listed sessions the identity provider still has and that
	// are due a try, and puts their next try retry from now, so two processes asking at once
	// are given different ones.
	DueSessionEnds(ctx context.Context, n int, retry time.Duration) ([]EndedSession, error)
	// MarkSessionEnded records that the identity provider no longer has the session. The
	// listing is dropped at forget (ForgetEndedSessions).
	MarkSessionEnded(ctx context.Context, owner, session string, forget time.Time) error
	ForgetEndedSessions(ctx context.Context) error
}

const signInSchema = `
ALTER TABLE devices ADD COLUMN IF NOT EXISTS session_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS devices_session ON devices (owner, session_id) WHERE session_id <> '';
CREATE TABLE IF NOT EXISTS ended_sessions (
	owner      text NOT NULL,
	session    text NOT NULL,
	removed_at timestamptz NOT NULL DEFAULT now(),
	ended_at   timestamptz,
	forget_at  timestamptz,
	next_try   timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (owner, session)
);
CREATE INDEX IF NOT EXISTS ended_sessions_due ON ended_sessions (next_try) WHERE ended_at IS NULL;`

// ---- MemoryStore ----

type memEnded struct {
	EndedSession
	forget  *time.Time
	nextTry time.Time
}

type endedKey struct{ owner, session string }

func (m *MemoryStore) NoteSession(_ context.Context, owner, id, session string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok && d.Owner == owner {
		d.SessionID = session
		m.devices[id] = d
	}
	return nil
}

func (m *MemoryStore) RemoveEnding(_ context.Context, owner, id string) (bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok || d.Owner != owner {
		return false, "", nil
	}
	if d.SessionID != "" {
		if m.ended == nil {
			m.ended = map[endedKey]memEnded{}
		}
		now := time.Now().UTC()
		m.ended[endedKey{owner, d.SessionID}] = memEnded{EndedSession: EndedSession{Owner: owner, Session: d.SessionID, RemovedAt: now}, nextTry: now}
	}
	m.removeDevice(owner, id)
	m.bump(owner)
	return true, d.SessionID, nil
}

func (m *MemoryStore) EndedSession(_ context.Context, owner, session string) (*EndedSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.ended[endedKey{owner, session}]
	if !ok {
		return nil, nil
	}
	out := e.EndedSession
	return &out, nil
}

func (m *MemoryStore) SessionMachines(_ context.Context, owner, session string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, d := range m.devices {
		if d.Owner == owner && (d.SessionID == session || d.SessionID == "") {
			n++
		}
	}
	return n, nil
}

func (m *MemoryStore) DueSessionEnds(_ context.Context, n int, retry time.Duration) ([]EndedSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	var out []EndedSession
	for k, e := range m.ended {
		if len(out) == n {
			break
		}
		if e.EndedAt == nil && !e.nextTry.After(now) {
			e.nextTry = now.Add(retry)
			m.ended[k] = e
			out = append(out, e.EndedSession)
		}
	}
	return out, nil
}

func (m *MemoryStore) MarkSessionEnded(_ context.Context, owner, session string, forget time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.ended[endedKey{owner, session}]; ok && e.EndedAt == nil {
		now := time.Now().UTC()
		e.EndedAt, e.forget = &now, &forget
		m.ended[endedKey{owner, session}] = e
	}
	return nil
}

func (m *MemoryStore) ForgetEndedSessions(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, e := range m.ended {
		if e.forget != nil && e.forget.Before(now) {
			delete(m.ended, k)
		}
	}
	return nil
}

// ---- PostgresStore ----

func (p *PostgresStore) NoteSession(ctx context.Context, owner, id, session string) error {
	_, err := p.pool.Exec(ctx, `UPDATE devices SET session_id = $3 WHERE id = $1 AND owner = $2 AND session_id IS DISTINCT FROM $3`, id, owner, session)
	return err
}

func (p *PostgresStore) RemoveEnding(ctx context.Context, owner, id string) (found bool, session string, err error) {
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `DELETE FROM devices WHERE id = $1 AND owner = $2 RETURNING session_id`, id, owner).Scan(&session)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if session != "" {
			// Listed again when a machine on a session made anew under the same id is removed.
			if _, err := tx.Exec(ctx, `INSERT INTO ended_sessions (owner, session) VALUES ($1, $2)
				ON CONFLICT (owner, session) DO UPDATE SET removed_at = now(), ended_at = NULL, forget_at = NULL, next_try = now()`, owner, session); err != nil {
				return err
			}
		}
		return removedInTx(ctx, tx, owner, id)
	})
	return found, session, err
}

func (p *PostgresStore) EndedSession(ctx context.Context, owner, session string) (*EndedSession, error) {
	e := EndedSession{Owner: owner, Session: session}
	err := p.pool.QueryRow(ctx, `SELECT removed_at, ended_at FROM ended_sessions WHERE owner = $1 AND session = $2`, owner, session).Scan(&e.RemovedAt, &e.EndedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (p *PostgresStore) SessionMachines(ctx context.Context, owner, session string) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM devices WHERE owner = $1 AND session_id IN ($2, '')`, owner, session).Scan(&n)
	return n, err
}

func (p *PostgresStore) DueSessionEnds(ctx context.Context, n int, retry time.Duration) ([]EndedSession, error) {
	rows, err := p.pool.Query(ctx, `UPDATE ended_sessions SET next_try = now() + make_interval(secs => $2)
		WHERE (owner, session) IN (
			SELECT owner, session FROM ended_sessions WHERE ended_at IS NULL AND next_try <= now()
			ORDER BY next_try LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING owner, session, removed_at`, n, retry.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (EndedSession, error) {
		var e EndedSession
		err := row.Scan(&e.Owner, &e.Session, &e.RemovedAt)
		return e, err
	})
}

func (p *PostgresStore) MarkSessionEnded(ctx context.Context, owner, session string, forget time.Time) error {
	_, err := p.pool.Exec(ctx, `UPDATE ended_sessions SET ended_at = now(), forget_at = $3 WHERE owner = $1 AND session = $2 AND ended_at IS NULL`, owner, session, forget)
	return err
}

func (p *PostgresStore) ForgetEndedSessions(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM ended_sessions WHERE forget_at < now()`)
	return err
}
