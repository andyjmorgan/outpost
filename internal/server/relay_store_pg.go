package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// relayChannel carries Events between server processes (LISTEN/NOTIFY). A notification is
// sent when its transaction commits, and is lost by a process that is not listening then.
const relayChannel = "outpost_relay"

const relaySchema = `
ALTER TABLE devices ADD COLUMN IF NOT EXISTS conn_gen      bigint NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS owner_pod     text;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS connected_at  timestamptz;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS conn_proof    text NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS announced_key text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS relay_pods (
	id         text PRIMARY KEY,
	mesh_addr  text NOT NULL,
	mesh_token text NOT NULL,
	heartbeat  timestamptz NOT NULL
);
-- Whether the process reads sealed values (seal_store.go).
ALTER TABLE relay_pods ADD COLUMN IF NOT EXISTS seals boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS relay_tickets (
	hash        bytea PRIMARY KEY,
	owner       text NOT NULL,
	client_type text NOT NULL,
	expires     timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS relay_presence (
	owner   text NOT NULL,
	pod     text NOT NULL,
	expires timestamptz NOT NULL,
	PRIMARY KEY (owner, pod)
);
-- Unlogged: a lease lasts under a minute and is renewed every 15 seconds, so nothing is lost
-- with it, and its changes stay out of the write-ahead log and so out of archives and backups.
CREATE UNLOGGED TABLE IF NOT EXISTS relay_leases (
	owner   text NOT NULL,
	client  text NOT NULL,
	kind    text NOT NULL,
	state   text NOT NULL,
	expires timestamptz NOT NULL,
	PRIMARY KEY (owner, client)
);
ALTER TABLE relay_leases ADD COLUMN IF NOT EXISTS seen boolean NOT NULL DEFAULT false;
ALTER TABLE relay_leases ADD COLUMN IF NOT EXISTS notices boolean NOT NULL DEFAULT false;
-- Requests the person was shown and has not answered (alerts.go). Unlogged for the reason
-- leases are: a row lasts 15 minutes at most.
CREATE UNLOGGED TABLE IF NOT EXISTS relay_kept_alerts (
	owner     text NOT NULL,
	host      text NOT NULL,
	session   text NOT NULL,
	request   text NOT NULL,
	attention text NOT NULL,
	seen_at   timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (owner, host, session, request)
);`

// podLive is the SQL for "the process holding this device's socket is running".
func podLive() string {
	return fmt.Sprintf(`(devices.owner_pod IS NOT NULL AND EXISTS (SELECT 1 FROM relay_pods p
		WHERE p.id = devices.owner_pod AND p.heartbeat > now() - interval '%d milliseconds'))`, podStale.Milliseconds())
}

func notify(ctx context.Context, tx pgx.Tx, e Event) error {
	payload, _ := json.Marshal(e)
	_, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, relayChannel, string(payload))
	return err
}

func (p *PostgresStore) Tell(ctx context.Context, e Event) error {
	payload, _ := json.Marshal(e)
	_, err := p.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, relayChannel, string(payload))
	return err
}

func (p *PostgresStore) Heartbeat(ctx context.Context, pod Pod) error {
	token, err := p.sealNew(pod.MeshToken, meshTokenContext(pod.ID))
	if err != nil {
		return err
	}
	// seals says this process reads sealed values (seal_store.go).
	_, err = p.pool.Exec(ctx, `INSERT INTO relay_pods (id, mesh_addr, mesh_token, heartbeat, seals) VALUES ($1, $2, $3, now(), $4)
		ON CONFLICT (id) DO UPDATE SET mesh_addr = EXCLUDED.mesh_addr, mesh_token = EXCLUDED.mesh_token, heartbeat = now(), seals = EXCLUDED.seals`,
		pod.ID, pod.MeshAddr, token, p.sealer != nil)
	if err != nil {
		return err
	}
	if err := p.noteSealing(ctx); err != nil {
		return err
	}
	// Processes that ended without saying so, and what they left behind.
	_, _ = p.pool.Exec(ctx, `WITH old AS (DELETE FROM relay_pods WHERE heartbeat < now() - interval '1 hour' RETURNING id)
		DELETE FROM relay_presence WHERE pod IN (SELECT id FROM old) OR expires < now() - interval '1 hour'`)
	_, _ = p.pool.Exec(ctx, `DELETE FROM relay_leases WHERE expires <= now()`)
	_, err = p.pool.Exec(ctx, `DELETE FROM revoked_accounts WHERE expires <= now()`)
	return err
}

func (p *PostgresStore) RemovePod(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		for _, q := range []string{`DELETE FROM relay_pods WHERE id = $1`, `DELETE FROM relay_presence WHERE pod = $1`,
			`UPDATE devices SET owner_pod = NULL WHERE owner_pod = $1`} {
			if _, err := tx.Exec(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (p *PostgresStore) LivePods(ctx context.Context) ([]Pod, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, mesh_addr, mesh_token FROM relay_pods WHERE heartbeat > now() - make_interval(secs => $1)`, podStale.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Pod, error) {
		var pod Pod
		if err := row.Scan(&pod.ID, &pod.MeshAddr, &pod.MeshToken); err != nil {
			return pod, err
		}
		return pod, p.openMeshToken(&pod)
	})
}

// claim takes the device for pod under the next generation, inside tx.
func claim(ctx context.Context, tx pgx.Tx, id, pod, proof string) (int64, error) {
	var gen int64
	err := tx.QueryRow(ctx, `UPDATE devices SET conn_gen = conn_gen + 1, owner_pod = $2, connected_at = now(), conn_proof = $3, announced_key = ''
		WHERE id = $1 RETURNING conn_gen`, id, pod, proof).Scan(&gen)
	if err != nil {
		return 0, err
	}
	return gen, notify(ctx, tx, Event{Kind: EventClaim, ID: id, Gen: gen})
}

func (p *PostgresStore) Connect(ctx context.Context, owner, id, pod string) (gen int64, mustProve bool, err error) {
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var proven, live bool
		err := tx.QueryRow(ctx, `SELECT noise_pub IS NOT NULL, `+podLive()+` FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, id, owner).Scan(&proven, &live)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotEnrolled
		}
		if err != nil {
			return err
		}
		if proven && live {
			mustProve = true
			return nil
		}
		gen, err = claim(ctx, tx, id, pod, ProofStatePending)
		return err
	})
	return gen, mustProve, err
}

// proveInTx stores a proven key over old as ProveKey does, inside tx.
func proveInTx(ctx context.Context, tx pgx.Tx, owner, id string, old, pub []byte) (KeyOutcome, error) {
	var err error
	out := KeyFirst
	switch {
	case bytes.Equal(old, pub):
		return KeySame, nil
	case old == nil:
		_, err = tx.Exec(ctx, `UPDATE devices SET noise_pub = $2, key_proven_at = now() WHERE id = $1`, id, pub)
	default:
		out = KeyChanged
		_, err = tx.Exec(ctx, `UPDATE devices SET noise_pub = $2, key_proven_at = now(), key_changed_at = now(), level = 'view' WHERE id = $1`, id, pub)
	}
	if err != nil {
		return out, err
	}
	return out, bumpRevision(ctx, tx, owner)
}

func (p *PostgresStore) ProveConn(ctx context.Context, owner, id, pod string, gen int64, pub []byte) (out KeyOutcome, now int64, err error) {
	err = pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var old []byte
		var curGen int64
		var curPod *string
		var live bool
		err := tx.QueryRow(ctx, `SELECT noise_pub, conn_gen, owner_pod, `+podLive()+` FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, id, owner).
			Scan(&old, &curGen, &curPod, &live)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotEnrolled
		}
		if err != nil {
			return err
		}
		switch {
		case gen != 0 && (curGen != gen || curPod == nil || *curPod != pod):
			return ErrSuperseded
		case gen == 0 && old != nil && live && !bytes.Equal(old, pub):
			return ErrKeyHeld
		}
		if out, err = proveInTx(ctx, tx, owner, id, old, pub); err != nil {
			return err
		}
		if gen == 0 {
			now, err = claim(ctx, tx, id, pod, ProofStateOK)
			return err
		}
		now = gen
		_, err = tx.Exec(ctx, `UPDATE devices SET conn_proof = $2 WHERE id = $1`, id, ProofStateOK)
		return err
	})
	return out, now, err
}

func (p *PostgresStore) NoteConn(ctx context.Context, id, pod string, gen int64, note ConnNote) error {
	if note.Hello != nil {
		if _, err := p.pool.Exec(ctx, `UPDATE devices SET os = $4, arch = $5, agent_version = $6
			WHERE id = $1 AND owner_pod = $2 AND conn_gen = $3 AND (os, arch, agent_version) IS DISTINCT FROM ($4, $5, $6)`,
			id, pod, gen, note.Hello.OS, note.Hello.Arch, note.Hello.AgentVersion); err != nil {
			return err
		}
	}
	if note.Key != nil {
		if _, err := p.pool.Exec(ctx, `UPDATE devices SET announced_key = $4 WHERE id = $1 AND owner_pod = $2 AND conn_gen = $3`, id, pod, gen, *note.Key); err != nil {
			return err
		}
	}
	if note.Proof != "" {
		if _, err := p.pool.Exec(ctx, `UPDATE devices SET conn_proof = $4 WHERE id = $1 AND owner_pod = $2 AND conn_gen = $3`, id, pod, gen, note.Proof); err != nil {
			return err
		}
	}
	return nil
}

func (p *PostgresStore) Release(ctx context.Context, id, pod string, gen int64) error {
	_, err := p.pool.Exec(ctx, `UPDATE devices SET owner_pod = NULL WHERE id = $1 AND owner_pod = $2 AND conn_gen = $3`, id, pod, gen)
	return err
}

func (p *PostgresStore) Route(ctx context.Context, id string) (*Route, error) {
	var r Route
	err := p.pool.QueryRow(ctx, `SELECT d.owner, d.conn_gen, p.id, p.mesh_addr, p.mesh_token FROM devices d JOIN relay_pods p ON p.id = d.owner_pod
		WHERE d.id = $1 AND p.heartbeat > now() - make_interval(secs => $2)`, id, podStale.Seconds()).
		Scan(&r.Owner, &r.Gen, &r.Pod.ID, &r.Pod.MeshAddr, &r.Pod.MeshToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := p.openMeshToken(&r.Pod); err != nil {
		return nil, err
	}
	return &r, nil
}

// openMeshToken opens the token a process stored for the others to present to it.
func (p *PostgresStore) openMeshToken(pod *Pod) error {
	t, err := p.sealer.Open(pod.MeshToken, meshTokenContext(pod.ID))
	if err != nil {
		return fmt.Errorf("mesh token of %s: %w", pod.ID, err)
	}
	pod.MeshToken = t
	return nil
}

func (p *PostgresStore) Claims(ctx context.Context, ids []string) (map[string]Claim, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, COALESCE(owner_pod, ''), conn_gen FROM devices WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Claim{}
	for rows.Next() {
		var id string
		var c Claim
		if err := rows.Scan(&id, &c.Pod, &c.Gen); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

func (p *PostgresStore) Revisions(ctx context.Context, owners []string) (map[string]int64, error) {
	out := map[string]int64{}
	for _, o := range owners {
		out[o] = 0
	}
	rows, err := p.pool.Query(ctx, `SELECT owner, revision FROM directory WHERE owner = ANY($1)`, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o string
		var r int64
		if err := rows.Scan(&o, &r); err != nil {
			return nil, err
		}
		out[o] = r
	}
	return out, rows.Err()
}

func (p *PostgresStore) NewTicket(ctx context.Context, hash []byte, owner, clientType string, ttl time.Duration) error {
	return p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `WITH expired AS (DELETE FROM relay_tickets WHERE expires < now())
		INSERT INTO relay_tickets (hash, owner, client_type, expires) VALUES ($1, $2, $3, now() + make_interval(secs => $4))`,
			hash, owner, clientType, ttl.Seconds())
		return err
	})
}

func (p *PostgresStore) SpendTicket(ctx context.Context, hash []byte) (owner, clientType string, ok bool, err error) {
	err = p.pool.QueryRow(ctx, `DELETE FROM relay_tickets WHERE hash = $1 RETURNING owner, client_type, expires > now()`, hash).Scan(&owner, &clientType, &ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	return owner, clientType, ok, err
}

func (p *PostgresStore) SetPresence(ctx context.Context, pod string, owners []string, ttl time.Duration) error {
	if owners == nil {
		owners = []string{}
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		// A heartbeat computed before deletion must not recreate presence after it.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended(o, 7411002)) FROM unnest($1::text[]) o ORDER BY o`, owners); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM relay_presence WHERE pod = $1 AND NOT (owner = ANY($2))`, pod, owners); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO relay_presence (owner, pod, expires) SELECT o, $1, now() + make_interval(secs => $3) FROM unnest($2::text[]) o
			WHERE NOT EXISTS (SELECT 1 FROM revoked_accounts WHERE subject_hash = sha256(convert_to(o, 'UTF8')) AND expires > now())
			ON CONFLICT (owner, pod) DO UPDATE SET expires = EXCLUDED.expires`, pod, owners, ttl.Seconds())
		return err
	})
}

func (p *PostgresStore) Present(ctx context.Context, owner string) (bool, error) {
	var ok bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM relay_presence r JOIN relay_pods p ON p.id = r.pod
		WHERE r.owner = $1 AND r.expires > now() AND p.heartbeat > now() - make_interval(secs => $2))`, owner, podStale.Seconds()).Scan(&ok)
	return ok, err
}

func (p *PostgresStore) SetLease(ctx context.Context, l Lease, ttl time.Duration) error {
	return p.withActiveAccount(ctx, l.Owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO relay_leases (owner, client, kind, state, seen, notices, expires) VALUES ($1, $2, $3, $4, $5, $6, now() + make_interval(secs => $7))
			ON CONFLICT (owner, client) DO UPDATE SET kind = EXCLUDED.kind, state = EXCLUDED.state, seen = EXCLUDED.seen, notices = EXCLUDED.notices, expires = EXCLUDED.expires`,
			l.Owner, l.Client, l.Kind, l.State, l.Seen, l.Notices, ttl.Seconds())
		return err
	})
}

func (p *PostgresStore) DropLease(ctx context.Context, owner, client string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM relay_leases WHERE owner = $1 AND client = $2`, owner, client)
	return err
}

func (p *PostgresStore) LeaseHeld(ctx context.Context, owner, state string) (l Leased, err error) {
	err = p.pool.QueryRow(ctx, `SELECT count(*) > 0, coalesce(bool_and(seen), false), coalesce(bool_and(notices), false) FROM relay_leases
		WHERE owner = $1 AND state = $2 AND expires > now()`, owner, state).Scan(&l.Held, &l.Seen, &l.Notices)
	return l, err
}

func (p *PostgresStore) KeepAlert(ctx context.Context, a KeptAlert) error {
	return p.withActiveAccount(ctx, a.Owner, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO relay_kept_alerts (owner, host, session, request, attention) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT DO NOTHING`, a.Owner, a.Host, a.Session, a.Request, a.Attention)
		return err
	})
}

func (p *PostgresStore) ClearAlert(ctx context.Context, a KeptAlert) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM relay_kept_alerts WHERE owner = $1 AND host = $2 AND session = $3 AND request = $4`,
		a.Owner, a.Host, a.Session, a.Request)
	return tag.RowsAffected() > 0, err
}

func (p *PostgresStore) DueAlerts(ctx context.Context, after time.Duration) ([]DueAlert, error) {
	rows, err := p.pool.Query(ctx, `DELETE FROM relay_kept_alerts k
		WHERE k.seen_at <= now() - make_interval(secs => $1)
		   OR NOT EXISTS (SELECT 1 FROM relay_leases l WHERE l.owner = k.owner AND l.state = $2 AND l.expires > now())
		RETURNING k.owner, k.host, k.session, k.request, k.attention, k.seen_at <= now() - make_interval(secs => $1)`,
		after.Seconds(), PresenceActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []DueAlert
	for rows.Next() {
		var d DueAlert
		if err := rows.Scan(&d.Owner, &d.Host, &d.Session, &d.Request, &d.Attention, &d.Late); err != nil {
			return nil, err
		}
		due = append(due, d)
	}
	return due, rows.Err()
}

func (p *PostgresStore) UpdatePreferences(ctx context.Context, owner string, refreshDirectory bool, change func(json.RawMessage) (json.RawMessage, error)) error {
	return p.withActiveAccount(ctx, owner, func(tx pgx.Tx) error {
		// The account may have no row to lock yet, so lock its name.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('outpost-preferences:' || $1, 0))`, owner); err != nil {
			return err
		}
		var old []byte
		if err := tx.QueryRow(ctx, `SELECT doc FROM preferences WHERE owner = $1`, owner).Scan(&old); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		doc, err := change(old)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO preferences (owner, doc) VALUES ($1, $2)
			ON CONFLICT (owner) DO UPDATE SET doc = EXCLUDED.doc, updated_at = now()`, owner, []byte(doc))
		if err == nil && refreshDirectory {
			return bumpRevision(ctx, tx, owner)
		}
		return err
	})
}

// Subscribe listens on its own connection, outside the pool's turn-taking, and starts again
// when that connection is lost. Each time it starts it sends EventResync, since whatever was
// notified in between is gone. The connection must reach PostgreSQL directly: a pooler in
// transaction mode does not carry LISTEN.
func (p *PostgresStore) Subscribe(ctx context.Context, fn func(Event)) {
	for ctx.Err() == nil {
		_ = p.listen(ctx, fn)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (p *PostgresStore) listen(ctx context.Context, fn func(Event)) error {
	held, err := p.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	conn := held.Hijack()
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, `LISTEN `+relayChannel); err != nil {
		return err
	}
	fn(Event{Kind: EventResync})
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var e Event
		if json.Unmarshal([]byte(n.Payload), &e) == nil && e.Kind != "" {
			fn(e)
		}
	}
}
