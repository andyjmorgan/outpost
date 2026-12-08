package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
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
	timerSummary(context.Context, string) ([]TimerSummary, error)
}

// TimerSummary is how many timers a machine has waiting here and when the next is due. It is all
// the control plane knows of a machine's schedules, wakes and reminders: what each one is, and
// for whom, stays on the machine.
type TimerSummary struct {
	Device string    `json:"device"`
	Count  int       `json:"count"`
	NextAt time.Time `json:"nextAt"`
}

// listTimers answers GET /api/v1/timers: the summary for each of the account's machines that has
// a timer. A client shows it for machines that are offline, whose own lists it cannot read.
func (s *Server) listTimers(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.relayClient(w, r)
	if !ok {
		return
	}
	timers, err := s.Devices.timerSummary(r.Context(), owner)
	if err != nil {
		s.logf("summarizing timers: %v", err)
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	if timers == nil {
		timers = []TimerSummary{}
	}
	writeJSON(w, map[string]any{"machines": timers})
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
	if errors.Is(err, errTooManyWakes) {
		h.reply(wire.NewError(msg.ID, wire.Errorf(429, "this machine already has %d wakes waiting; cancel some first", maxWakes)))
		return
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
	// Only to the device's proven connection (proven): another must not learn its wake ids. A
	// machine that says it is ready before its proof is in is sent them when it is (proveHost).
	if !h.wakesEnabled.Load() || !s.proven(h) {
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
	// Moving a wake the machine already has is always taken; a new one only below maxWakes.
	// Two new ones in the same instant may both be counted before either is stored, so the
	// bound can be passed by a few: it is there to stop millions.
	var known bool
	var n int64
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agent_wakes WHERE device_id=$1 AND owner=$2 AND id=$3),
	  (SELECT count(*) FROM agent_wakes WHERE device_id=$1 AND owner=$2)`, device, owner, w.ID).Scan(&known, &n)
	if err != nil {
		return err
	}
	if !known && n >= maxWakes {
		return errTooManyWakes
	}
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

func (p *PostgresStore) timerSummary(ctx context.Context, owner string) ([]TimerSummary, error) {
	rows, err := p.pool.Query(ctx, `SELECT device_id, count(*), min(due_at) FROM agent_wakes WHERE owner=$1 GROUP BY device_id ORDER BY device_id`, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TimerSummary, error) {
		var t TimerSummary
		err := row.Scan(&t.Device, &t.Count, &t.NextAt)
		return t, err
	})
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
	if _, known := m.wakes[device][w.ID]; !known && len(m.wakes[device]) >= maxWakes {
		return errTooManyWakes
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

func (m *MemoryStore) timerSummary(_ context.Context, owner string) ([]TimerSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []TimerSummary
	for device, timers := range m.wakes {
		if d, ok := m.devices[device]; !ok || d.Owner != owner || len(timers) == 0 {
			continue
		}
		t := TimerSummary{Device: device, Count: len(timers)}
		for _, at := range timers {
			if t.NextAt.IsZero() || at.Before(t.NextAt) {
				t.NextAt = at
			}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out, nil
}
