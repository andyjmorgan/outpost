package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore keeps enrolments, agent wakes, account preferences and shared shapes in
// PostgreSQL. It holds account-to-device ownership, opaque wake ids and times, settings and
// message outlines, and nothing from inside a session.
type PostgresStore struct {
	pool *pgxpool.Pool
	// sealer encrypts the secrets the store keeps (UseSealer). Nil stores them as they are.
	sealer *Sealer
	// sealing is set while every live process can read sealed values (seal_store.go), and
	// swept once the rows stored before have been sealed.
	sealing, swept atomic.Bool
	warnOpen       sync.Once
}

const schema = `
CREATE TABLE IF NOT EXISTS revoked_accounts (
	subject_hash bytea PRIMARY KEY,
	expires timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS devices (
	id            text PRIMARY KEY,
	owner         text NOT NULL,
	os            text NOT NULL DEFAULT '',
	arch          text NOT NULL DEFAULT '',
	agent_version text NOT NULL DEFAULT '',
	enrolled_at   timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS agent_wakes (
	device_id text NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
	owner text NOT NULL,
	id text NOT NULL,
	due_at timestamptz NOT NULL,
	PRIMARY KEY (device_id,owner,id)
);
CREATE INDEX IF NOT EXISTS agent_wakes_due ON agent_wakes(device_id,owner,due_at);
CREATE INDEX IF NOT EXISTS devices_owner ON devices (owner);
ALTER TABLE devices ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS push_installations (
	owner text NOT NULL,
	installation text NOT NULL,
	topic text NOT NULL,
	environment text NOT NULL,
	token text NOT NULL,
	kinds text[] NOT NULL,
	registered_at timestamptz NOT NULL,
	PRIMARY KEY (owner, installation),
	UNIQUE (topic, environment, token)
);
CREATE TABLE IF NOT EXISTS preferences (
	owner      text PRIMARY KEY,
	doc        jsonb NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS shapes (
	owner         text NOT NULL,
	id            text NOT NULL,
	place         text NOT NULL,
	shape         jsonb NOT NULL,
	agent_version text NOT NULL DEFAULT '',
	seen          integer NOT NULL DEFAULT 1,
	first_seen    timestamptz NOT NULL DEFAULT now(),
	last_seen     timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (owner, id)
);
CREATE TABLE IF NOT EXISTS shape_sightings (
	owner    text NOT NULL,
	id       text NOT NULL,
	recorded text NOT NULL,
	PRIMARY KEY (owner, id, recorded),
	FOREIGN KEY (owner, id) REFERENCES shapes (owner, id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS migrations (
	name       text PRIMARY KEY,
	applied_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS github_accounts (
	owner        text PRIMARY KEY,
	login        text NOT NULL,
	token        text NOT NULL,
	scope        text NOT NULL DEFAULT '',
	connected_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE github_accounts ADD COLUMN IF NOT EXISTS refresh_token text NOT NULL DEFAULT '';
ALTER TABLE github_accounts ADD COLUMN IF NOT EXISTS expires_at timestamptz;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS noise_pub      bytea;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS key_proven_at  timestamptz;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS key_changed_at timestamptz;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS level          text NOT NULL DEFAULT 'view'
	CHECK (level IN ('view','steer','terminal'));
CREATE TABLE IF NOT EXISTS directory (
	owner    text PRIMARY KEY,
	revision bigint NOT NULL DEFAULT 0
);
-- A sealed token can't be compared in SQL: registrations find one by its keyed hash.
ALTER TABLE push_installations ADD COLUMN IF NOT EXISTS token_hash bytea;
CREATE INDEX IF NOT EXISTS push_installations_token_hash ON push_installations (topic, environment, token_hash);
-- Retire the machine-access log and erase its history on upgrade.
DROP TABLE IF EXISTS access_events;`

// deviceColumns is what Get, List and Directory read, in scanDevice's order.
func deviceColumns() string {
	return `id, owner, os, arch, agent_version, enrolled_at, name, display_name, noise_pub, key_proven_at, key_changed_at, level, session_id, ` +
		podLive() + `, connected_at, conn_proof, announced_key`
}

func scanDevice(row pgx.Row) (Device, error) {
	var d Device
	var since *time.Time
	err := row.Scan(&d.ID, &d.Owner, &d.OS, &d.Arch, &d.AgentVersion, &d.EnrolledAt, &d.Name, &d.DisplayName,
		&d.NoisePub, &d.KeyProvenAt, &d.KeyChangedAt, &d.Level, &d.SessionID, &d.Live, &since, &d.Proof, &d.AnnouncedKey)
	if d.Live {
		d.LiveSince = since
	} else {
		d.Proof, d.AnnouncedKey = "", ""
	}
	return d, err
}

// bumpRevision raises owner's directory revision inside tx, and tells every server process
// when tx commits.
func bumpRevision(ctx context.Context, tx pgx.Tx, owner string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO directory (owner, revision) VALUES ($1, 1)
		ON CONFLICT (owner) DO UPDATE SET revision = directory.revision + 1`, owner); err != nil {
		return err
	}
	return notify(ctx, tx, Event{Kind: EventDirectory, Owner: owner})
}

// OpenPostgres connects and applies the schema (idempotent).
func OpenPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	// Several processes start at once on a deploy: one applies the schema at a time.
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7411001)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema+relaySchema+agentVersionsSchema+groupsSchema+signinSchema)
		return err
	})
	if err != nil {
		pool.Close()
		return nil, err
	}
	p := &PostgresStore{pool: pool}
	if err := p.collapseShapes(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return p, nil
}

// Ping checks the database is reachable (readiness).
func (p *PostgresStore) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

func (p *PostgresStore) Enrol(ctx context.Context, d Device) error {
	return p.withActiveAccount(ctx, d.Owner, func(tx pgx.Tx) error {
		var oldName *string
		if err := tx.QueryRow(ctx, `SELECT name FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, d.ID, d.Owner).Scan(&oldName); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if oldName != nil {
			*oldName = p.openShown(*oldName, deviceNameContext("name", d.Owner, d.ID))
		}
		name, err := p.sealNew(d.Name, deviceNameContext("name", d.Owner, d.ID))
		if err != nil {
			return err
		}
		if oldName == nil {
			// A new machine for this account. Two enrolled in the same instant may both be
			// counted before either is stored, so the bound can be passed by a few: it is there
			// to stop thousands.
			var n int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM devices WHERE owner = $1`, d.Owner).Scan(&n); err != nil {
				return err
			}
			if n >= maxDevices {
				return ErrTooManyDevices
			}
		}
		// The owner never changes on conflict: the WHERE makes a foreign owner update zero rows.
		tag, err := tx.Exec(ctx, `
		INSERT INTO devices (id, owner, os, arch, agent_version, name) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET os = EXCLUDED.os, arch = EXCLUDED.arch, agent_version = EXCLUDED.agent_version, name = EXCLUDED.name
		WHERE devices.owner = EXCLUDED.owner`, d.ID, d.Owner, d.OS, d.Arch, d.AgentVersion, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrOtherOwner
		}
		// A machine the siblings already know, under a new name.
		if oldName != nil && *oldName != d.Name {
			return bumpRevision(ctx, tx, d.Owner)
		}
		return nil
	})
}

func (p *PostgresStore) Get(ctx context.Context, id string) (*Device, error) {
	d, err := scanDevice(p.pool.QueryRow(ctx, `SELECT `+deviceColumns()+` FROM devices WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.openDevice(&d)
	return &d, nil
}

func (p *PostgresStore) List(ctx context.Context, owner string) ([]Device, error) {
	return p.listDevices(ctx, p.pool, owner)
}

func (p *PostgresStore) listDevices(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, owner string) ([]Device, error) {
	rows, err := q.Query(ctx, `SELECT `+deviceColumns()+` FROM devices WHERE owner = $1 ORDER BY enrolled_at`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Device, error) {
		d, err := scanDevice(row)
		p.openDevice(&d)
		return d, err
	})
}

func (p *PostgresStore) Rename(ctx context.Context, owner, id, name string) (bool, error) {
	stored, err := p.sealNew(name, deviceNameContext("display_name", owner, id))
	if err != nil {
		return false, err
	}
	return p.changeAndBump(ctx, owner, `UPDATE devices SET display_name = $3 WHERE id = $1 AND owner = $2`, id, owner, stored)
}

func (p *PostgresStore) Remove(ctx context.Context, owner, id string) (bool, error) {
	found, _, err := p.remove(ctx, owner, id, false)
	return found, err
}

// remove deletes owner's device and, with fence, lists the session recorded for it in the
// same transaction (signin_store.go).
func (p *PostgresStore) remove(ctx context.Context, owner, id string, fence bool) (bool, string, error) {
	found, sid := false, ""
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `DELETE FROM devices WHERE id = $1 AND owner = $2 RETURNING session_id`, id, owner).Scan(&sid)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if _, err := tx.Exec(ctx, `DELETE FROM group_members WHERE owner = $1 AND host_id = $2`, owner, id); err != nil {
			return err
		}
		if fence && sid != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO ended_sessions (owner, session_id) VALUES ($1, $2)
				ON CONFLICT (owner, session_id) DO UPDATE SET removed_at = now()`, owner, sid); err != nil {
				return err
			}
		}
		if err := bumpRevision(ctx, tx, owner); err != nil {
			return err
		}
		// Whichever process holds the machine's socket closes it.
		return notify(ctx, tx, Event{Kind: EventGone, ID: id, Owner: owner})
	})
	if !fence || !found {
		sid = ""
	}
	return found, sid, err
}

// changeAndBump runs one statement and, when it changed a row, bumps owner's directory revision
// in the same transaction.
func (p *PostgresStore) changeAndBump(ctx context.Context, owner, sql string, args ...any) (bool, error) {
	found := false
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, args...)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		found = true
		return bumpRevision(ctx, tx, owner)
	})
	return found, err
}

func (p *PostgresStore) ProveKey(ctx context.Context, owner, id string, pub []byte) (KeyOutcome, error) {
	out := KeySame
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var old []byte
		err := tx.QueryRow(ctx, `SELECT noise_pub FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, id, owner).Scan(&old)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotEnrolled
		}
		if err != nil {
			return err
		}
		out, err = proveInTx(ctx, tx, owner, id, old, pub)
		return err
	})
	return out, err
}

func (p *PostgresStore) Directory(ctx context.Context, owner string) (rev int64, devices []Device, err error) {
	err = pgx.BeginTxFunc(ctx, p.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT revision FROM directory WHERE owner = $1`, owner).Scan(&rev); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		devices, err = p.listDevices(ctx, tx, owner)
		return err
	})
	return rev, devices, err
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func (p *PostgresStore) CountDevices(ctx context.Context) (int64, error) {
	var n int64
	err := p.pool.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&n)
	return n, err
}

// Close closes the connections (a one-off command; the server keeps its store open).
func (p *PostgresStore) Close() { p.pool.Close() }
