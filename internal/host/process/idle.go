package process

import (
	"context"
	"syscall"
	"time"
)

// DefaultTerminalIdle is how long a terminal may go without input or output before it is closed.
const DefaultTerminalIdle = 24 * time.Hour

func (p *Process) touch() { p.lastActive.Store(time.Now().UnixNano()) }

// LastActive is the time of the last input or output (the start when there was none).
func (p *Process) LastActive() time.Time {
	if v := p.lastActive.Load(); v != 0 {
		return time.Unix(0, v)
	}
	return p.StartedAt
}

// SweepIdle closes running terminals idle for longer than TerminalIdle at now: SIGHUP to the
// group (a closed terminal), SIGKILL 5 s later if it is still there. It returns their ids.
func (m *Manager) SweepIdle(now time.Time) []string {
	if m.TerminalIdle <= 0 {
		return nil
	}
	var closed []string
	for _, p := range m.List() {
		if p.Kind != KindTerminal || !p.Running() || now.Sub(p.LastActive()) < m.TerminalIdle {
			continue
		}
		closed = append(closed, p.ID)
		_ = p.Signal(syscall.SIGHUP)
		go func(p *Process) {
			select {
			case <-p.Exited():
			case <-time.After(5 * time.Second):
				_ = p.Signal(syscall.SIGKILL)
			}
		}(p)
	}
	return closed
}

// RunIdleSweeper sweeps every minute (or a tenth of TerminalIdle, if shorter) until ctx ends.
func (m *Manager) RunIdleSweeper(ctx context.Context) {
	if m.TerminalIdle <= 0 {
		return
	}
	every := min(time.Minute, max(m.TerminalIdle/10, time.Second))
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case now := <-t.C:
			m.SweepIdle(now)
		case <-ctx.Done():
			return
		}
	}
}
