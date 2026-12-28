package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// The machine directory: each account's machines, the Noise key each one proved it holds
// (host.prove) and its level, sent to every machine of the account in full (directory.snapshot)
// when it connects and whenever it changes.

// Where a connection stands with host.prove.
const (
	proofPending     int32 = iota // asked, no answer yet
	proofOK                       // proved the key in provenKey
	proofUnsupported              // an agent from before host.prove (-32601)
	proofFailed                   // a wrong answer, no answer in time, or no storage
)

// DefaultProveTimeout is how long a machine has to answer host.prove.
const DefaultProveTimeout = 10 * time.Second

// keyChangeShown is how long the Machines page says a machine's key changed, unless its owner
// sets a level first.
const keyChangeShown = 7 * 24 * time.Hour

// errProofUnsupported: the agent does not know host.prove.
var errProofUnsupported = errors.New("the agent does not know host.prove")

func (s *Server) proveTimeout() time.Duration {
	if s.ProveTimeout > 0 {
		return s.ProveTimeout
	}
	return DefaultProveTimeout
}

// call sends the machine a request on its socket and waits for the answer.
func (h *hostConn) call(ctx context.Context, method string, params any) (*wire.Message, error) {
	msg, id, err := wire.NewRequest(method, params)
	if err != nil {
		return nil, err
	}
	ch := make(chan *wire.Message, 1)
	h.pmu.Lock()
	if h.pending == nil {
		h.pending = map[string]chan *wire.Message{}
	}
	h.pending[id] = ch
	h.pmu.Unlock()
	defer func() {
		h.pmu.Lock()
		delete(h.pending, id)
		h.pmu.Unlock()
	}()
	data, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	if err := h.write(websocket.MessageText, data); err != nil {
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp, resp.Error
		}
		return resp, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// answered hands an answer from the machine to the call waiting for it; others are dropped.
func (h *hostConn) answered(msg *wire.Message) {
	h.pmu.Lock()
	ch := h.pending[msg.IDString()]
	h.pmu.Unlock()
	if ch != nil {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (h *hostConn) notify(method string, params any) error {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		return err
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return h.write(websocket.MessageText, data)
}

// askProof runs host.prove and returns the key the machine proved.
func (s *Server) askProof(ctx context.Context, h *hostConn) ([]byte, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	eph, err := sc.GenerateKeypair()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.proveTimeout())
	defer cancel()
	resp, err := h.call(ctx, wire.MethodHostProve, wire.HostProveParams{Nonce: hex.EncodeToString(nonce), Ephemeral: hex.EncodeToString(eph.Public)})
	if err != nil {
		if resp != nil && resp.Error != nil && resp.Error.Code == wire.CodeMethodNotFound {
			return nil, errProofUnsupported
		}
		return nil, err
	}
	var res wire.HostProveResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return nil, sc.ErrProof
	}
	pub, perr := hex.DecodeString(res.PublicKey)
	mac, merr := hex.DecodeString(res.MAC)
	if perr != nil || merr != nil || len(pub) != 32 {
		return nil, sc.ErrProof
	}
	if err := sc.VerifyProof(eph.Private, eph.Public, pub, nonce, mac, h.id, h.owner); err != nil {
		return nil, err
	}
	return pub, nil
}

// proveHost asks a new connection to prove its key, records the key, and sends the machine its
// directory. waiting is set when the connection was not claimed on arrival: its device has a
// proven key and a live connection, and it takes over only by proving the same key.
//
// A connection that does not prove (an older agent, a wrong answer) keeps working as before,
// without a directory, unless it was waiting: then it is told to try again later, so a device
// id cannot be taken over by another machine. The store decides, in one step with recording
// the key, so two connections at two processes cannot both pass.
func (s *Server) proveHost(ctx context.Context, h *hostConn, waiting bool) {
	pub, err := s.askProof(ctx, h)
	if err != nil {
		if errors.Is(err, errProofUnsupported) {
			// Believed only of a device that has never proved a key (Server.proven).
			dev, derr := s.Devices.Get(ctx, h.id)
			h.keyless.Store(derr == nil && dev != nil && dev.Owner == h.owner && dev.NoisePub == nil)
			h.proof.Store(proofUnsupported)
			s.recordSession(ctx, h)
			s.note(h, ConnNote{Proof: ProofStateUnsupported})
			s.logf("host %s cannot prove its key: its agent predates host.prove", h.id)
			// Wakes it asked for before it said so.
			s.deliverWakes(h)
		} else {
			h.proof.Store(proofFailed)
			if ctx.Err() == nil {
				s.note(h, ConnNote{Proof: ProofStateFailed})
				s.logf("host %s failed to prove its key: %v", h.id, err)
			}
		}
		if waiting {
			s.stats.closes[closedKeyHeld].Add(1)
			h.ws.Close(websocket.StatusTryAgainLater, "this device's proven connection is still live")
		}
		return
	}
	// From here the work outlives the socket: a key stored just before the machine went away
	// must still reach its siblings.
	sock := ctx
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pushTimeout)
	defer cancel()
	if sock.Err() != nil {
		return
	}
	if refuse, err := s.fencedKeyChange(ctx, h, pub); err != nil {
		h.proof.Store(proofFailed)
		s.logf("host %s: checking its sign-in: %v", h.id, err)
		h.ws.Close(websocket.StatusTryAgainLater, "storage error")
		return
	} else if refuse {
		// The sign-in of a removed machine, proving a key other than this device's: the removed
		// machine's token taking a sibling's id. A sibling sharing the sign-in proves its own
		// key and is let through.
		h.proof.Store(proofFailed)
		s.stats.signinRefused[refusedKey].Add(1)
		s.logf("host %s: refused another key from the sign-in of a removed machine", h.id)
		s.revoke(h)
		return
	}
	outcome, gen, err := s.Devices.ProveConn(ctx, h.owner, h.id, s.pod.ID, h.gen.Load(), pub)
	switch {
	case errors.Is(err, ErrNotEnrolled):
		h.proof.Store(proofFailed)
		s.revoke(h)
		return
	case errors.Is(err, ErrSuperseded):
		// Replaced by a newer connection while proving: that one speaks for the device.
		h.proof.Store(proofFailed)
		return
	case errors.Is(err, ErrKeyHeld):
		h.proof.Store(proofFailed)
		s.stats.closes[closedKeyHeld].Add(1)
		s.logf("host %s: a connection with another key was refused while its proven connection is live", h.id)
		h.ws.Close(websocket.StatusTryAgainLater, "this device's proven connection is still live")
		return
	case err != nil:
		// Not the machine's fault: it reconnects and proves again.
		h.proof.Store(proofFailed)
		s.logf("host %s: storing its proven key: %v", h.id, err)
		h.ws.Close(websocket.StatusTryAgainLater, "storage error")
		return
	}
	s.logf("host %s proved its key (%s)", h.id, [...]string{"same", "first", "changed: level reset to view"}[outcome])
	h.provenKey.Store(&pub)
	h.proof.Store(proofOK)
	if waiting && !s.admit(ctx, h, gen) {
		return
	}
	s.recordSession(ctx, h)
	// The machine is sent its directory before anything may route machine-to-machine traffic
	// to or from it (siblingReady). A changed key has already been told to every process.
	s.directoryChanged(h.owner)
	// Wakes it asked for before its proof was in.
	s.deliverWakes(h)
}

// admit registers a connection that waited for its proof and has now been claimed under gen,
// replacing the one this process held for the device, if it held one.
func (s *Server) admit(ctx context.Context, h *hostConn, gen int64) bool {
	s.mu.Lock()
	if h.gone {
		// Its socket's handler has finished and cleaned up: registering it now would leave a
		// dead connection listed.
		s.mu.Unlock()
		_ = s.Devices.Release(ctx, h.id, s.pod.ID, gen)
		return false
	}
	// Registered under the lock the handler's cleanup takes: a socket that ends from here on
	// finds itself in the map and removes itself.
	h.gen.Store(gen)
	loser := s.place(h)
	s.mu.Unlock()
	if loser != nil {
		s.fence(loser)
		if loser == h {
			return false
		}
	}
	// What it said about itself while it waited.
	note := ConnNote{Hello: h.hello.Load(), Key: h.key.Load()}
	if note.Hello != nil || note.Key != nil {
		s.note(h, note)
	}
	// As in hostSocket: a removal that landed before the registration found nothing to close.
	dev, err := s.Devices.Get(ctx, h.id)
	switch {
	case err != nil:
		h.ws.Close(websocket.StatusTryAgainLater, "storage error")
		return false
	case dev == nil || dev.Owner != h.owner:
		s.revoke(h)
		return false
	}
	return true
}

// pushTimeout bounds the storage work of one proof or one push.
const pushTimeout = 30 * time.Second

// directoryChanged has the owner's machines at this process sent their directory: after a
// change to their keys, levels or membership (the store tells every process of those), and
// when a machine has newly proved its key. One pusher per account
// sends, so each machine gets snapshots in the order they were taken; changes that land while
// it is busy are folded into its next round. It never waits on the caller.
func (s *Server) directoryChanged(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirDirty == nil {
		s.dirDirty, s.dirPushing = map[string]bool{}, map[string]bool{}
	}
	s.dirDirty[owner] = true
	if !s.dirPushing[owner] {
		s.dirPushing[owner] = true
		go s.pushLoop(owner)
	}
}

func (s *Server) pushLoop(owner string) {
	for {
		s.mu.Lock()
		if !s.dirDirty[owner] {
			delete(s.dirPushing, owner)
			delete(s.dirDirty, owner)
			s.mu.Unlock()
			return
		}
		s.dirDirty[owner] = false
		s.mu.Unlock()
		if err := s.pushOnce(owner); err != nil {
			s.logf("pushing the directory: %v; trying again", err)
			time.Sleep(pushRetry)
			s.mu.Lock()
			s.dirDirty[owner] = true
			s.mu.Unlock()
		}
	}
}

// pushRetry is the wait before a push that could not read the directory tries again.
var pushRetry = 2 * time.Second

// pushOnce sends the current directory to each of the owner's proven machines that does not
// have this revision yet, all at once; a slow machine holds up only the next round.
func (s *Server) pushOnce(owner string) error {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	rev, devices, err := s.Devices.Directory(ctx, owner)
	if err != nil {
		return err
	}
	s.mu.Lock()
	var targets []*hostConn
	for _, h := range s.hosts {
		if h.owner == owner && h.proof.Load() == proofOK && (!h.snapshotSent.Load() || h.snapshotRev.Load() != rev) {
			targets = append(targets, h)
		}
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return nil
	}
	openCode, pi := s.featureFor(ctx, owner, FeatureOpenCode), s.featureFor(ctx, owner, FeaturePi)
	migration := s.featureFor(ctx, owner, FeatureAgentMigration)
	reply := s.featureFor(ctx, owner, FeatureSessionReply)
	inbox := s.featureFor(ctx, owner, FeatureInbox)
	startRetry := s.featureFor(ctx, owner, FeatureStartRetry)
	cliAutoUpdate := s.featureFor(ctx, owner, FeatureCLIAutoUpdate)
	var wg sync.WaitGroup
	for _, h := range targets {
		wg.Go(func() {
			// Full state every time: a machine left out has been removed.
			if h.notify(wire.MethodDirectorySnapshot, s.snapshotFor(owner, h.id, rev, devices, openCode, pi, migration, reply, inbox, startRetry, cliAutoUpdate)) == nil {
				h.snapshotRev.Store(rev)
				h.snapshotSent.Store(true)
			}
		})
	}
	wg.Wait()
	return nil
}

// snapshotFor is the directory as the machine self sees it: every other machine of the owner
// with a proven key.
func (s *Server) snapshotFor(owner, self string, rev int64, devices []Device, openCode, pi, migration, reply, inbox, startRetry, cliAutoUpdate bool) wire.DirectorySnapshotParams {
	// Warm compaction, usage in MCP and named schedules are not switches. Older hosts still gate
	// on the fields and treat a missing one as off, so every snapshot sends them.
	out := wire.DirectorySnapshotParams{Owner: owner, Revision: rev, LocalMCP: s.LocalMCP, SiblingAccess: s.SiblingAccess,
		OpenCode:               wire.Ptr(openCode),
		Pi:                     wire.Ptr(pi),
		AgentMigration:         wire.Ptr(migration),
		MultipleAgentSchedules: wire.Ptr(true),
		SessionReply:           wire.Ptr(reply),
		Inbox:                  wire.Ptr(inbox),
		StartRetry:             wire.Ptr(startRetry),
		CLIAutoUpdate:          wire.Ptr(cliAutoUpdate),
		MCPUsage:               wire.Ptr(true), WarmCompaction: wire.Ptr(true), Relay: wire.Ptr(true), Siblings: []wire.DirectorySibling{}}
	for _, d := range devices {
		if d.ID == self || len(d.NoisePub) != 32 {
			continue
		}
		name := d.DisplayName
		if name == "" {
			name = d.Name
		}
		if name == "" {
			name = d.ID
		}
		out.Siblings = append(out.Siblings, wire.DirectorySibling{DeviceID: d.ID, Name: name, NoisePub: hex.EncodeToString(d.NoisePub), Level: wire.MachineLevel(sentLevel(d.Level))})
	}
	sort.Slice(out.Siblings, func(i, j int) bool { return out.Siblings[i].DeviceID < out.Siblings[j].DeviceID })
	return out
}

// accessState is what the Machines page says about a machine's level: waiting (no proven key
// yet), update (its agent cannot prove one), changed (its key changed and the level went back
// to view) or applied.
func accessState(d Device, now time.Time) string {
	switch {
	case d.Live && d.Proof == ProofStateUnsupported:
		return "update"
	case d.NoisePub == nil:
		return "waiting"
	case d.KeyChangedAt != nil && now.Sub(*d.KeyChangedAt) < keyChangeShown:
		return "changed"
	}
	return "applied"
}

// siblingReady reports whether a connection may carry machine-to-machine traffic: it proved its
// key and has been sent its directory.
func (h *hostConn) siblingReady() bool {
	return h.proof.Load() == proofOK && h.snapshotSent.Load()
}
