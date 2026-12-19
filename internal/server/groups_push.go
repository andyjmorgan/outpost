package server

import (
	"context"
	"time"
)

// MethodRelayGroups tells a client the account's groups have changed: read /api/v1/groups
// again. It carries nothing about the change (docs/contract.md, section 14).
const MethodRelayGroups = "relay.groups"

// How long the notice waits: until the account's groups have been still for groupsQuiet, and
// never longer than groupsMost after the first change, so a burst of moves is one reload.
var groupsQuiet, groupsMost = 300 * time.Millisecond, 1500 * time.Millisecond

// groupsDue is an account's notice waiting to be sent: when the first and the latest change
// since the last notice landed.
type groupsDue struct{ first, last time.Time }

// groupsChanged tells every process that owner's groups changed, so each tells the account's
// apps on its client sockets. It never waits on the caller.
func (s *Server) groupsChanged(owner string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Devices.Tell(ctx, Event{Kind: EventGroups, Owner: owner}); err != nil {
			s.logf("telling the processes a group changed: %v", err)
			// The sockets here at least hear of it.
			s.groupsNotice(owner)
		}
	}()
}

// groupsNotice sends relay.groups to the account's apps at this process, once its groups have
// settled (groupsQuiet, groupsMost). Changes that land meanwhile fold into the same notice.
func (s *Server) groupsNotice(owner string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.groupsDue[owner]; d != nil {
		d.last = now
		return
	}
	if s.groupsApps(owner) == nil {
		return
	}
	if s.groupsDue == nil {
		s.groupsDue = map[string]*groupsDue{}
	}
	s.groupsDue[owner] = &groupsDue{first: now, last: now}
	go s.groupsNoticeLoop(owner)
}

func (s *Server) groupsNoticeLoop(owner string) {
	for {
		s.mu.Lock()
		d := s.groupsDue[owner]
		at := d.last.Add(groupsQuiet)
		if most := d.first.Add(groupsMost); most.Before(at) {
			at = most
		}
		wait := time.Until(at)
		if wait > 0 {
			s.mu.Unlock()
			time.Sleep(wait)
			continue
		}
		delete(s.groupsDue, owner)
		apps := s.groupsApps(owner)
		s.mu.Unlock()
		for _, m := range apps {
			go func() { _ = m.notify(MethodRelayGroups, struct{}{}) }()
		}
		return
	}
}

// groupsApps are the account's app sockets at this process (with s.mu held). The MCP
// service's sockets show nothing, so they are not told.
func (s *Server) groupsApps(owner string) []*muxSocket {
	var out []*muxSocket
	for m := range s.muxes {
		if m.owner == owner && m.clientType != "other" {
			out = append(out, m)
		}
	}
	return out
}
