package server

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/jackc/pgx/v5"
)

// A device mints a fresh opaque ID for each wake. Only the device knows the
// permanent conversation it belongs to or the grant which authorised it.
type wake struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

type wakeStore interface {
	putWake(context.Context, string, string, wake) error
	clearWake(context.Context, string, string, string) error
	dueWakes(context.Context, string, string, time.Time) ([]string, error)
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (s *Server) changeWake(h *hostConn, msg *wire.Message) {
	var w wake
	if !msg.IsRequest() {
		return
	}
	if json.Unmarshal(msg.Params, &w) != nil || !uuidPattern.MatchString(w.ID) || (msg.Method == wire.MethodHostWakeSet && w.At.IsZero()) {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeBadParams, "invalid wake")))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := s.Devices
	var err error
	if msg.Method == wire.MethodHostWakeSet {
		err = store.putWake(ctx, h.owner, h.id, w)
	} else {
		err = store.clearWake(ctx, h.owner, h.id, w.ID)
	}
	if err != nil {
		h.reply(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "could not save the wake")))
		return
	}
	res, _ := wire.NewResult(msg.ID, wire.EmptyResult{})
	h.reply(res)
}

// deliverWakes sends the machine its due wakes, when it says it is ready for them and on each
// heartbeat. A wake is sent again until the machine clears it, so one that fell due while it was
// offline goes out once it reconnects.
func (s *Server) deliverWakes(h *hostConn) {
	if !h.wakesEnabled {
		return
	}
	// Only to the device's registered connection: one still waiting to prove its key may be
	// refused, and must not learn the device's wake ids.
	s.mu.Lock()
	registered := s.hosts[h.id] == h
	s.mu.Unlock()
	if !registered {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ids, err := s.Devices.dueWakes(ctx, h.owner, h.id, time.Now().UTC())
	if err != nil {
		s.logf("reading due wakes for %s: %v", h.id, err)
		return
	}
	if len(ids) > 0 {
		msg, _ := wire.NewNotification(wire.MethodHostWakeDue, wire.HostWakeDueParams{IDS: ids})
		h.reply(msg)
	}
}

func (p *PostgresStore) putWake(ctx context.Context, owner, device string, w wake) error {
	tag, err := p.pool.Exec(ctx, `INSERT INTO agent_wakes(device_id,owner,id,due_at)
	  SELECT id,owner,$3,$4 FROM devices WHERE id=$1 AND owner=$2
	  ON CONFLICT (device_id,owner,id) DO UPDATE SET due_at=EXCLUDED.due_at`, device, owner, w.ID, w.At)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("device is no longer enrolled")
	}
	return err
}

func (p *PostgresStore) clearWake(ctx context.Context, owner, device, id string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM agent_wakes WHERE device_id=$1 AND owner=$2 AND id=$3`, device, owner, id)
	return err
}

func (p *PostgresStore) dueWakes(ctx context.Context, owner, device string, now time.Time) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT id FROM agent_wakes WHERE device_id=$1 AND owner=$2 AND due_at <= $3 ORDER BY due_at,id LIMIT 32`, device, owner, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (m *MemoryStore) putWake(_ context.Context, owner, device string, w wake) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[device]; !ok || d.Owner != owner {
		return errors.New("device is no longer enrolled")
	}
	if m.wakes == nil {
		m.wakes = map[string]map[string]time.Time{}
	}
	if m.wakes[device] == nil {
		m.wakes[device] = map[string]time.Time{}
	}
	m.wakes[device][w.ID] = w.At
	return nil
}

func (m *MemoryStore) clearWake(_ context.Context, owner, device, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[device]; ok && d.Owner == owner {
		delete(m.wakes[device], id)
	}
	return nil
}

func (m *MemoryStore) dueWakes(_ context.Context, owner, device string, now time.Time) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	if d, ok := m.devices[device]; ok && d.Owner == owner {
		for id, at := range m.wakes[device] {
			if !at.After(now) {
				ids = append(ids, id)
			}
			if len(ids) == 32 {
				break
			}
		}
	}
	return ids, nil
}
