package server

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/update"
	"github.com/jackc/pgx/v5"
)

// AgentVersions is which agent release the server offers: one target for every machine, and
// pins that give single machines another (a canary). It is kept in the database, so every
// server process answers the same and a change needs no restart (docs/releases.md).
type AgentVersions interface {
	// AgentTarget is the release machines are offered ("" when none is set).
	AgentTarget(ctx context.Context) (string, error)
	// SetAgentTarget changes it; "" clears it.
	SetAgentTarget(ctx context.Context, version string) error
	// AgentPin is the release pinned for one device ("" when none).
	AgentPin(ctx context.Context, deviceID string) (string, error)
	// SetAgentPin pins an enrolled device to a release; "" removes the pin. A device that is
	// not enrolled is ErrNotEnrolled.
	SetAgentPin(ctx context.Context, deviceID, version string) error
	// AgentPins are every pin, by device id.
	AgentPins(ctx context.Context) (map[string]string, error)
	// FindDevice turns a device id or a machine name into a device id. A name more than one
	// machine has is an error, and so is one nobody has.
	FindDevice(ctx context.Context, ref string) (string, error)
}

const agentVersionsSchema = `
CREATE TABLE IF NOT EXISTS agent_target (
	only_row   boolean PRIMARY KEY DEFAULT true CHECK (only_row),
	version    text NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now()
);
-- A pin goes with its machine. Reads join devices as well, so a pin never outlives it.
CREATE TABLE IF NOT EXISTS agent_pins (
	device_id  text PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,
	version    text NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now()
);
`

func checkAgentVersion(version string) error {
	if version == "" {
		return nil
	}
	if _, ok := update.Parse(version); !ok {
		return fmt.Errorf("%q is not a release version (v0.1.N)", version)
	}
	return nil
}

func (p *PostgresStore) AgentTarget(ctx context.Context) (string, error) {
	var v string
	err := p.pool.QueryRow(ctx, `SELECT version FROM agent_target`).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (p *PostgresStore) SetAgentTarget(ctx context.Context, version string) error {
	if err := checkAgentVersion(version); err != nil {
		return err
	}
	if version == "" {
		_, err := p.pool.Exec(ctx, `DELETE FROM agent_target`)
		return err
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO agent_target (version) VALUES ($1)
		ON CONFLICT (only_row) DO UPDATE SET version = EXCLUDED.version, updated_at = now()`, version)
	return err
}

func (p *PostgresStore) AgentPin(ctx context.Context, deviceID string) (string, error) {
	var v string
	err := p.pool.QueryRow(ctx, `SELECT p.version FROM agent_pins p JOIN devices d ON d.id = p.device_id
		WHERE p.device_id = $1`, deviceID).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (p *PostgresStore) SetAgentPin(ctx context.Context, deviceID, version string) error {
	if err := checkAgentVersion(version); err != nil {
		return err
	}
	if version == "" {
		_, err := p.pool.Exec(ctx, `DELETE FROM agent_pins WHERE device_id = $1`, deviceID)
		return err
	}
	tag, err := p.pool.Exec(ctx, `INSERT INTO agent_pins (device_id, version)
		SELECT id, $2 FROM devices WHERE id = $1
		ON CONFLICT (device_id) DO UPDATE SET version = EXCLUDED.version, updated_at = now()`, deviceID, version)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotEnrolled
	}
	return err
}

func (p *PostgresStore) AgentPins(ctx context.Context) (map[string]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT p.device_id, p.version FROM agent_pins p JOIN devices d ON d.id = p.device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

func (p *PostgresStore) FindDevice(ctx context.Context, ref string) (string, error) {
	rows, err := p.pool.Query(ctx, `SELECT id FROM devices WHERE id = $1
		UNION SELECT id FROM devices WHERE lower(name) = lower($1) OR lower(display_name) = lower($1)`, ref)
	if err != nil {
		return "", err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	return oneDevice(ref, ids)
}

func oneDevice(ref string, ids []string) (string, error) {
	for _, id := range ids {
		if id == ref {
			return id, nil
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("no machine is called %q", ref)
	case 1:
		return ids[0], nil
	}
	sort.Strings(ids)
	return "", fmt.Errorf("%d machines are called %q (%v): use the device id", len(ids), ref, ids)
}

// memAgentVersions is MemoryStore's share of AgentVersions.
type memAgentVersions struct {
	target string
	pins   map[string]string
}

func (m *MemoryStore) AgentTarget(context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agents.target, nil
}

func (m *MemoryStore) SetAgentTarget(_ context.Context, version string) error {
	if err := checkAgentVersion(version); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agents.target = version
	return nil
}

func (m *MemoryStore) AgentPin(_ context.Context, id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.devices[id]; !ok {
		return "", nil
	}
	return m.agents.pins[id], nil
}

func (m *MemoryStore) SetAgentPin(_ context.Context, id, version string) error {
	if err := checkAgentVersion(version); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if version == "" {
		delete(m.agents.pins, id)
		return nil
	}
	if _, ok := m.devices[id]; !ok {
		return ErrNotEnrolled
	}
	if m.agents.pins == nil {
		m.agents.pins = map[string]string{}
	}
	m.agents.pins[id] = version
	return nil
}

func (m *MemoryStore) AgentPins(context.Context) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for id, v := range m.agents.pins {
		if _, ok := m.devices[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func (m *MemoryStore) FindDevice(_ context.Context, ref string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, d := range m.devices {
		if id == ref || (d.Name != "" && strings.EqualFold(d.Name, ref)) || (d.DisplayName != "" && strings.EqualFold(d.DisplayName, ref)) {
			ids = append(ids, id)
		}
	}
	return oneDevice(ref, ids)
}
