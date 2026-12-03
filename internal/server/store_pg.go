package server

import (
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
ALTER TABLE github_accounts ADD COLUMN IF NOT EXISTS expires_at timestamptz;`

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
	// The owner never changes on conflict: the WHERE makes a foreign owner update zero rows.
	tag, err := p.pool.Exec(ctx, `
		INSERT INTO devices (id, owner, os, arch, agent_version, name) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO UPDATE SET os = EXCLUDED.os, arch = EXCLUDED.arch, agent_version = EXCLUDED.agent_version, name = EXCLUDED.name
		WHERE devices.owner = EXCLUDED.owner`, d.ID, d.Owner, d.OS, d.Arch, d.AgentVersion, d.Name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOtherOwner
	}
	return nil
}

func (p *PostgresStore) Get(ctx context.Context, id string) (*Device, error) {
	var d Device
	err := p.pool.QueryRow(ctx, `SELECT id, owner, os, arch, agent_version, enrolled_at, name, display_name FROM devices WHERE id = $1`, id).
		Scan(&d.ID, &d.Owner, &d.OS, &d.Arch, &d.AgentVersion, &d.EnrolledAt, &d.Name, &d.DisplayName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (p *PostgresStore) List(ctx context.Context, owner string) ([]Device, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, owner, os, arch, agent_version, enrolled_at, name, display_name FROM devices WHERE owner = $1 ORDER BY enrolled_at`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Device, error) {
		var d Device
		err := row.Scan(&d.ID, &d.Owner, &d.OS, &d.Arch, &d.AgentVersion, &d.EnrolledAt, &d.Name, &d.DisplayName)
		return d, err
	})
}

func (p *PostgresStore) Rename(ctx context.Context, owner, id, name string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE devices SET display_name = $3 WHERE id = $1 AND owner = $2`, id, owner, name)
	return tag.RowsAffected() > 0, err
}

func (p *PostgresStore) Remove(ctx context.Context, owner, id string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM devices WHERE id = $1 AND owner = $2`, id, owner)
	return tag.RowsAffected() > 0, err
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func (p *PostgresStore) CountDevices(ctx context.Context) (int64, error) {
	var n int64
	err := p.pool.QueryRow(ctx, "SELECT count(*) FROM devices").Scan(&n)
	return n, err
}
