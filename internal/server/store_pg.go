package server

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore keeps enrolments, agent wakes, account preferences and shared shapes in
// PostgreSQL. It holds account-to-device ownership, opaque wake ids and times, settings and
// message outlines, and nothing from inside a session.
type PostgresStore struct{ pool *pgxpool.Pool }

const schema = `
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
CREATE TABLE IF NOT EXISTS access_events (
	id            bigserial PRIMARY KEY,
	owner         text NOT NULL,
	at            timestamptz NOT NULL DEFAULT now(),
	source_device text NOT NULL,
	target_device text NOT NULL,
	class         text NOT NULL,
	method        text NOT NULL,
	outcome       text NOT NULL,
	count         integer NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS access_events_owner_at ON access_events (owner, at DESC);`

// deviceColumns is what Get, List and Directory read, in scanDevice's order.
const deviceColumns = `id, owner, os, arch, agent_version, enrolled_at, name, display_name, noise_pub, key_proven_at, key_changed_at, level`

func scanDevice(row pgx.Row) (Device, error) {
	var d Device
	err := row.Scan(&d.ID, &d.Owner, &d.OS, &d.Arch, &d.AgentVersion, &d.EnrolledAt, &d.Name, &d.DisplayName,
		&d.NoisePub, &d.KeyProvenAt, &d.KeyChangedAt, &d.Level)
	return d, err
}

// bumpRevision raises owner's directory revision inside tx.
func bumpRevision(ctx context.Context, tx pgx.Tx, owner string) error {
	_, err := tx.Exec(ctx, `INSERT INTO directory (owner, revision) VALUES ($1, 1)
		ON CONFLICT (owner) DO UPDATE SET revision = directory.revision + 1`, owner)
	return err
}

// OpenPostgres connects and applies the schema (idempotent).
func OpenPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if _, err := pool.Exec(ctx, schema); err != nil {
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
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var oldName *string
		if err := tx.QueryRow(ctx, `SELECT name FROM devices WHERE id = $1 AND owner = $2 FOR UPDATE`, d.ID, d.Owner).Scan(&oldName); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// The owner never changes on conflict: the WHERE makes a foreign owner update zero rows.
		tag, err := tx.Exec(ctx, `
		INSERT INTO devices (id, owner, os, arch, agent_version, name) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET os = EXCLUDED.os, arch = EXCLUDED.arch, agent_version = EXCLUDED.agent_version, name = EXCLUDED.name
		WHERE devices.owner = EXCLUDED.owner`, d.ID, d.Owner, d.OS, d.Arch, d.AgentVersion, d.Name)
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
	d, err := scanDevice(p.pool.QueryRow(ctx, `SELECT `+deviceColumns+` FROM devices WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (p *PostgresStore) List(ctx context.Context, owner string) ([]Device, error) {
	return listDevices(ctx, p.pool, owner)
}

func listDevices(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, owner string) ([]Device, error) {
	rows, err := q.Query(ctx, `SELECT `+deviceColumns+` FROM devices WHERE owner = $1 ORDER BY enrolled_at`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Device, error) { return scanDevice(row) })
}

func (p *PostgresStore) Rename(ctx context.Context, owner, id, name string) (bool, error) {
	return p.changeAndBump(ctx, owner, `UPDATE devices SET display_name = $3 WHERE id = $1 AND owner = $2`, id, owner, name)
}

func (p *PostgresStore) Remove(ctx context.Context, owner, id string) (bool, error) {
	return p.changeAndBump(ctx, owner, `DELETE FROM devices WHERE id = $1 AND owner = $2`, id, owner)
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
		switch {
		case bytes.Equal(old, pub):
			return nil
		case old == nil:
			out = KeyFirst
			_, err = tx.Exec(ctx, `UPDATE devices SET noise_pub = $2, key_proven_at = now() WHERE id = $1`, id, pub)
		default:
			out = KeyChanged
			_, err = tx.Exec(ctx, `UPDATE devices SET noise_pub = $2, key_proven_at = now(), key_changed_at = now(), level = 'view' WHERE id = $1`, id, pub)
		}
		if err != nil {
			return err
		}
		return bumpRevision(ctx, tx, owner)
	})
	return out, err
}

func (p *PostgresStore) Directory(ctx context.Context, owner string) (rev int64, devices []Device, err error) {
	err = pgx.BeginTxFunc(ctx, p.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT revision FROM directory WHERE owner = $1`, owner).Scan(&rev); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		devices, err = listDevices(ctx, tx, owner)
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
