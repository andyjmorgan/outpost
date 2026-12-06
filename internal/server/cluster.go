package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"maps"
	mrand "math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// One process among several. Each holds the sockets that arrived at it. The store says which
// process holds each machine's socket, under a generation that rises with every connection of
// the device, so the processes agree on the newest without talking to each other. Word of a
// change travels as an Event; because an event can be lost, each process also compares what
// it holds with the store on a timer.

var (
	// recheckEvery is how often a process compares the sockets it holds with the store. It
	// bounds how long a removed machine can stay connected, and a replaced socket stay open,
	// when the event that should have closed it was lost.
	recheckEvery = 15 * time.Second
	// presenceEvery is how often a process looks at which accounts have an app open on it,
	// and presenceTTL how long it vouches for them without looking again.
	presenceEvery = 2 * time.Second
	presenceTTL   = 30 * time.Second
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start makes the process known to the others and begins its housekeeping. Handler calls it;
// call it first to see an error (the mesh address cannot be listened on).
func (s *Server) Start() error {
	s.startOnce.Do(func() {
		s.pod = Pod{ID: randomHex(8)}
		ctx, stop := context.WithCancel(context.Background())
		s.stop = stop
		if s.MeshListen != "" {
			s.pod.MeshAddr, s.pod.MeshToken = s.MeshAdvertise, randomHex(32)
			if s.startErr = s.startMesh(); s.startErr != nil {
				return
			}
		}
		hb, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := s.Devices.Heartbeat(hb, s.pod); err != nil {
			s.logf("recording this process: %v", err)
		}
		cancel()
		go s.Devices.Subscribe(ctx, s.onEvent)
		s.housekept = make(chan struct{})
		go func() { defer close(s.housekept); s.housekeeping(ctx) }()
		s.logf("process %s started (mesh %q)", s.pod.ID, s.pod.MeshAddr)
	})
	return s.startErr
}

// Ready reports whether the process should be sent new connections.
func (s *Server) Ready() bool { return !s.notReady.Load() }

func (s *Server) housekeeping(ctx context.Context) {
	// Read once: a process keeps the timings it started with.
	beatEvery, checkEvery, presentEvery, presentFor := podHeartbeat, recheckEvery, presenceEvery, presenceTTL
	// The heartbeat has a goroutine to itself: a slow check or presence write must not make a
	// healthy process look dead to the others.
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		beat := time.NewTicker(beatEvery)
		defer beat.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-beat.C:
				c, cancel := context.WithTimeout(ctx, beatEvery)
				if err := s.Devices.Heartbeat(c, s.pod); err != nil {
					s.logf("heartbeat: %v", err)
				}
				cancel()
			}
		}
	}()
	defer func() { <-beating }()
	beat, check, present, kept := time.NewTicker(beatEvery), time.NewTicker(checkEvery), time.NewTicker(presentEvery), time.NewTicker(keptEvery)
	defer beat.Stop()
	defer check.Stop()
	defer present.Stop()
	defer kept.Stop()
	var vouched []string
	var vouchedAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			s.mesh.sweep(ctx, beatEvery)
		case <-check.C:
			s.recheck(ctx, checkEvery)
		case <-kept.C:
			c, cancel := context.WithTimeout(ctx, 15*time.Second)
			s.pushDue(c)
			cancel()
		case <-present.C:
			owners := s.appOwners()
			if equalStrings(owners, vouched) && (len(owners) == 0 || time.Since(vouchedAt) < presentFor/3) {
				continue
			}
			c, cancel := context.WithTimeout(ctx, presentEvery)
			if err := s.Devices.SetPresence(c, s.pod.ID, owners, presentFor); err == nil {
				vouched, vouchedAt = owners, time.Now()
			}
			cancel()
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// appOwners are the accounts with an app's socket attached to a machine held here (hasApp).
// With FeaturePresenceOnly no socket counts, so there are none.
func (s *Server) appOwners() []string {
	if s.Features.On(FeaturePresenceOnly) {
		return []string{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, h := range s.hosts {
		if !seen[h.owner] && h.hasApp() {
			seen[h.owner] = true
		}
	}
	out := make([]string, 0, len(seen))
	for o := range seen {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

// hasApp reports whether an app has a socket open to this machine: the iOS app, a browser tab
// or the desktop app. It is how the relay took someone to be using an app before clients said
// so themselves, and counts for nothing once FeaturePresenceOnly is on. An open socket shows
// little: a tab keeps one in the background, the desktop app in the tray, and the iOS app for
// as long as the system lets it after it leaves the screen.
func (h *hostConn) hasApp() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.clients {
		if c.clientType == "ios" || c.clientType == "browser" {
			return true
		}
	}
	return false
}

// onEvent acts on word from another process (or this one) that something changed.
func (s *Server) onEvent(e Event) {
	switch e.Kind {
	case EventClaim:
		s.mu.Lock()
		h := s.hosts[e.ID]
		s.mu.Unlock()
		if h != nil && h.gen.Load() < e.Gen {
			s.fence(h)
		}
	case EventGone:
		s.mu.Lock()
		h := s.hosts[e.ID]
		s.mu.Unlock()
		if h != nil && (e.Owner == "" || e.Owner == h.owner) {
			s.revoke(h)
		}
	case EventAccountGone:
		s.closeAccountSockets(e.Owner)
	case EventDirectory:
		s.mu.Lock()
		held := false
		for _, h := range s.hosts {
			if h.owner == e.Owner {
				held = true
				break
			}
		}
		s.mu.Unlock()
		if held {
			s.directoryChanged(e.Owner)
		}
	case EventSeen:
		s.mu.Lock()
		h := s.hosts[e.ID]
		s.mu.Unlock()
		if h != nil && h.owner == e.Owner {
			s.seen(e.Owner, e.ID, e.Session, e.Request)
		}
	case EventResync:
		s.stats.listens.Add(1)
		go s.recheck(context.Background(), 15*time.Second)
	}
}

// recheck compares every socket this process holds with the store: a machine that has been
// removed is revoked, a socket a newer connection replaced is fenced, and an account whose
// machines here are behind its directory is pushed it.
func (s *Server) recheck(ctx context.Context, within time.Duration) {
	s.mu.Lock()
	held := make([]*hostConn, 0, len(s.hosts))
	for _, h := range s.hosts {
		held = append(held, h)
	}
	muxOwners := map[string]bool{}
	for m := range s.muxes {
		muxOwners[m.owner] = true
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	if len(muxOwners) > 0 {
		revoked, err := s.Devices.RevokedOwners(ctx, slices.Collect(maps.Keys(muxOwners)))
		if err != nil {
			s.logf("checking client sockets: %v", err)
		}
		for _, owner := range revoked {
			s.closeAccountSockets(owner)
		}
	}
	if len(held) == 0 {
		return
	}
	ids, owners := make([]string, 0, len(held)), map[string]bool{}
	for _, h := range held {
		ids = append(ids, h.id)
		owners[h.owner] = true
	}
	claims, err := s.Devices.Claims(ctx, ids)
	if err != nil {
		s.logf("checking held sockets: %v", err)
		return
	}
	for _, h := range held {
		c, enrolled := claims[h.id]
		gen := h.gen.Load()
		switch {
		case !enrolled:
			s.stats.corrections[correctedRevoked].Add(1)
			s.revoke(h)
		// Any other claim than this socket's own: a machine removed and enrolled again starts
		// its numbering afresh, so a lower number is as foreign as a higher one.
		case c.Gen != gen || c.Pod != s.pod.ID:
			s.stats.corrections[correctedFenced].Add(1)
			s.fence(h)
		}
	}
	names := make([]string, 0, len(owners))
	for o := range owners {
		names = append(names, o)
	}
	revs, err := s.Devices.Revisions(ctx, names)
	if err != nil {
		return
	}
	behind := map[string]bool{}
	for _, h := range held {
		if h.proof.Load() == proofOK && (!h.snapshotSent.Load() || h.snapshotRev.Load() != revs[h.owner]) {
			behind[h.owner] = true
		}
	}
	for o := range behind {
		s.stats.corrections[correctedDirectory].Add(1)
		s.directoryChanged(o)
	}
}

// Drain empties the process before it stops, so that restarting it is not an outage for the
// machines and people on it.
//
// It first stops reporting ready and waits settle, the time the load balancer needs to stop
// sending it new connections. Then it tells every machine it holds to move (host.relocate): a
// current agent opens a second connection, which lands on another process and takes the
// device over there, and this process closes the old socket as fenced. The machine was never
// offline, and its clients are told relay_moved and connect again at once. Clients whose
// socket is here and whose machine is elsewhere are told the same. After grace, whatever is
// left (older agents) is closed with 4411 and reconnects the usual way.
func (s *Server) Drain(settle, grace time.Duration) {
	if s.notReady.Swap(true) {
		return
	}
	settle, grace = max(settle, 0), max(grace, 0)
	_ = s.Start()
	s.logf("draining: waiting %s to stop receiving connections", settle)
	time.Sleep(settle)
	s.drainUntil.Store(time.Now().Add(grace).UnixNano())
	s.draining.Store(true)
	s.mu.Lock()
	hosts := make([]*hostConn, 0, len(s.hosts))
	for _, h := range s.hosts {
		hosts = append(hosts, h)
	}
	edges := make([]*edge, 0, len(s.edges))
	for e := range s.edges {
		edges = append(edges, e)
	}
	muxes := make([]*muxSocket, 0, len(s.muxes))
	for m := range s.muxes {
		muxes = append(muxes, m)
	}
	s.mu.Unlock()
	s.logf("draining: asking %d machines to move and %d clients to connect again, within %s", len(hosts), len(edges)+len(muxes), grace)
	began, asked, askedClients := time.Now(), len(hosts), len(edges)+len(muxes)
	// A client with one socket for all its machines opens another at a process that stays,
	// moves its channels and closes this one.
	for _, m := range muxes {
		go m.relocate(grace)
	}
	for _, h := range hosts {
		go func() {
			_ = h.notify(wire.MethodHostRelocate, wire.HostRelocateParams{WithinSeconds: int64(grace.Seconds())})
		}()
	}
	// Not all in one instant: they all arrive at the processes that remain.
	spread := min(grace/4, 3*time.Second)
	var kicked sync.WaitGroup
	for _, e := range edges {
		kicked.Go(func() {
			time.Sleep(time.Duration(mrand.Int64N(int64(spread) + 1)))
			e.kick(sc.ReasonRelayMoved)
		})
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		left := len(s.hosts) + len(s.edges) + len(s.muxes)
		s.mu.Unlock()
		if left == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.mu.Lock()
	hosts = hosts[:0]
	for _, h := range s.hosts {
		hosts = append(hosts, h)
	}
	edges = edges[:0]
	for e := range s.edges {
		edges = append(edges, e)
	}
	muxes = muxes[:0]
	for m := range s.muxes {
		muxes = append(muxes, m)
	}
	s.mu.Unlock()
	s.stats.drainMoved.Add(int64(max(asked-len(hosts), 0)))
	s.stats.drainClosed.Add(int64(len(hosts)))
	clientsLeft := len(edges) + len(muxes)
	s.stats.drainClientsLeft.Add(int64(max(askedClients-clientsLeft, 0)))
	s.stats.drainClientsClosed.Add(int64(clientsLeft))
	s.stats.closes[closedRestarting].Add(int64(len(hosts)))
	s.logf("draining: after %s, %d of %d machines moved and %d of %d clients left; closing the %d machines and %d clients that are left",
		time.Since(began).Round(time.Millisecond), asked-len(hosts), asked, askedClients-clientsLeft, askedClients, len(hosts), clientsLeft)
	// The clients' sockets first, so that each channel is told the path has gone before the
	// machines' sockets closing can tell it the machine has.
	var telling sync.WaitGroup
	for _, m := range muxes {
		telling.Go(func() { m.tell(sc.ReasonRelayMoved) })
	}
	telling.Wait()
	var closing sync.WaitGroup
	for _, m := range muxes {
		closing.Go(m.shut)
	}
	for _, h := range hosts {
		closing.Go(func() { h.ws.Close(closeGoingAway, "this server is restarting") })
	}
	for _, e := range edges {
		closing.Go(func() { e.kick(sc.ReasonRelayMoved) })
	}
	// A client that never answers its close must not hold up the machines: both are waited for
	// only here, at the end.
	closing.Wait()
	kicked.Wait()
	s.Close()
}

// Close stops the process's housekeeping and takes it out of the store, so the others stop
// counting its sockets as live at once.
func (s *Server) Close() {
	s.notReady.Store(true)
	s.draining.Store(true)
	// Alerts still waiting to be seen would be lost with the process.
	s.flushHolds()
	if s.stop == nil {
		return
	}
	s.stop()
	if s.housekept != nil {
		<-s.housekept
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Devices.RemovePod(ctx, s.pod.ID); err != nil {
		s.logf("leaving the store: %v", err)
	}
	s.mesh.stop()
}
