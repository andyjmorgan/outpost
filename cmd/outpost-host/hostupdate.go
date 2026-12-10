package main

import (
	"context"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/update"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// hostUpdates gives a manual update exclusive use of the updater. Cancelling and joining the
// automatic loop also interrupts its wait for quiet sessions, without racing its download or
// letting it restart before the manual call has answered. Failed manual checks resume the loop.
type hostUpdates struct {
	ctx       context.Context
	newManual func() (*update.Updater, error)
	automatic *update.Updater
	loop      update.Loop
	restart   func()

	mu         sync.Mutex
	cancel     context.CancelFunc
	done       chan struct{}
	restarting bool
}

// start is called with mu held, or before the handler becomes reachable.
func (s *hostUpdates) start() {
	if s.automatic == nil || s.ctx.Err() != nil || s.restarting {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	s.cancel, s.done = cancel, done
	go func() {
		rel := s.automatic.Run(ctx, s.loop)
		close(done) // a manual call may be joining us with mu held
		if rel == nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() == nil && !s.restarting {
			s.restarting = true
			s.restart()
		}
	}()
}

func (s *hostUpdates) register(r *rpc.Router) {
	r.Handle(wire.MethodHostUpdate, rpc.Typed(s.apply), false)
}

func (s *hostUpdates) apply(c *rpc.Call, p *wire.HostUpdateParams) (*wire.HostUpdateResult, error) {
	if !s.mu.TryLock() {
		return nil, wire.Errorf(wire.CodeConflict, "Outpost is already being updated")
	}
	defer s.mu.Unlock()
	if s.restarting {
		return nil, wire.Errorf(wire.CodeConflict, "Outpost is restarting")
	}
	u, err := s.newManual()
	if err != nil {
		return nil, err
	}
	if _, ok := update.Parse(u.Current); !ok {
		return nil, wire.Errorf(wire.CodeConflict, "This is a development build; it cannot be replaced by a release")
	}
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
	defer func() {
		if !s.restarting {
			s.start()
		}
	}()
	ctx, cancel := context.WithTimeout(c.Ctx, 16*time.Minute)
	defer cancel()
	// A client disconnect cannot leave a download running after the host stops, either.
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	checkCtx, checkCancel := context.WithTimeout(ctx, time.Minute)
	rel, newer, err := u.Check(checkCtx)
	checkCancel()
	if err != nil {
		return nil, err
	}
	if !newer {
		return &wire.HostUpdateResult{Version: u.Current}, nil
	}
	canRestart := func() error {
		if !wire.Val(p.Force, false) && s.loop.Busy != nil {
			if h := s.loop.Busy(); !h.Quiet() {
				return wire.Errorf(wire.CodeConflict, "Not restarting: %s. Confirm a forced update to interrupt this work", h)
			}
		}
		return nil
	}
	if err := canRestart(); err != nil {
		return nil, err
	}
	if err := u.Apply(ctx, rel); err != nil {
		return nil, err
	}
	// A session may have started while downloading.
	if err := canRestart(); err != nil {
		return nil, err
	}
	s.restarting = true
	c.After(s.restart)
	return &wire.HostUpdateResult{Version: rel.Version, Restarting: true}, nil
}
