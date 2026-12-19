package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	sc "github.com/andyjmorgan/outpost/internal/securechannel"
)

// The mesh carries a channel from the process a client or machine arrived at to the process
// that holds the machine it wants. It is gRPC: one long-lived connection to each other
// process, kept by that process's id (new on every start, so a restarted process is never
// mistaken for its predecessor), and one bidirectional stream on it per channel. Each message
// is one relay frame, kind and payload, carried unread: the frames are the same end-to-end
// encrypted ones the websockets carry.
//
// A stream names the process it is for, the device and the connection generation the caller
// looked up, and presents that process's token, which only the store hands out. A process
// that is not the one named, or no longer holds that connection, refuses, and the caller
// looks the device up again.
//
// The listener carries no TLS of its own: it must only be reachable by the other processes
// (a cluster-internal port with a network policy), like the database.

const (
	meshMethod = "/outpost.Mesh/Channel"
	// meshClient is a client's channel to a machine; meshLink is a machine's channel to
	// another machine of its account.
	meshClient = "client"
	meshLink   = "link"
	meshDial   = 5 * time.Second
)

var meshStreamDesc = grpc.StreamDesc{StreamName: "Channel", ServerStreams: true, ClientStreams: true}

type mesh struct {
	s   *Server
	srv *grpc.Server

	mu    sync.Mutex
	peers map[string]*grpc.ClientConn // by process id
}

func (s *Server) startMesh() error {
	lis, err := net.Listen("tcp", s.MeshListen)
	if err != nil {
		return err
	}
	m := &mesh{s: s, peers: map[string]*grpc.ClientConn{}}
	m.srv = grpc.NewServer(
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 20 * time.Second, Timeout: 10 * time.Second}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
		grpc.MaxRecvMsgSize(2*frameLimit))
	m.srv.RegisterService(&grpc.ServiceDesc{ServiceName: "outpost.Mesh", HandlerType: (*any)(nil),
		Streams: []grpc.StreamDesc{{StreamName: "Channel", Handler: m.serve, ServerStreams: true, ClientStreams: true}}}, m)
	s.mesh = m
	go func() { _ = m.srv.Serve(lis) }()
	return nil
}

func (m *mesh) stop() {
	if m == nil {
		return
	}
	done := make(chan struct{})
	go func() { m.srv.GracefulStop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		m.srv.Stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, cc := range m.peers {
		cc.Close()
		delete(m.peers, id)
	}
}

// peer is the connection to a process, made on first use.
func (m *mesh) peer(pod Pod) (*grpc.ClientConn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cc := m.peers[pod.ID]; cc != nil {
		return cc, nil
	}
	cc, err := grpc.NewClient(pod.MeshAddr, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 20 * time.Second, Timeout: 10 * time.Second, PermitWithoutStream: true}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(2*frameLimit)))
	if err != nil {
		return nil, err
	}
	m.peers[pod.ID] = cc
	return cc, nil
}

func (m *mesh) drop(id string, why string) {
	m.mu.Lock()
	cc := m.peers[id]
	delete(m.peers, id)
	m.mu.Unlock()
	if cc != nil {
		m.s.logf("mesh: dropped the connection to process %s (%s)", id, why)
		cc.Close()
	}
}

// sweep drops the connections to processes that are no longer running. Closing one ends every
// channel on it; each end sees its channel close and starts again.
func (m *mesh) sweep(ctx context.Context, within time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	n := len(m.peers)
	m.mu.Unlock()
	if n == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	pods, err := m.s.Devices.LivePods(ctx)
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, p := range pods {
		live[p.ID] = true
	}
	m.mu.Lock()
	var gone []string
	for id := range m.peers {
		if !live[id] {
			gone = append(gone, id)
		}
	}
	m.mu.Unlock()
	for _, id := range gone {
		m.drop(id, "it is no longer running")
	}
}

// meshStream is the calling end of a channel on the mesh.
type meshStream struct {
	cs     grpc.ClientStream
	cancel context.CancelFunc
	stats  *relayStats
	smu    sync.Mutex
	// finished is set, under smu, once the calling side has ended (finish).
	finished bool
	once     sync.Once
}

func (st *meshStream) send(frame []byte) error {
	st.smu.Lock()
	defer st.smu.Unlock()
	if st.finished {
		// gRPC aborts a stream that is sent on after its sending side was closed, and the abort
		// can overtake what was sent before it: the reason the channel was closed with.
		return io.ErrClosedPipe
	}
	err := st.cs.SendMsg(wrapperspb.Bytes(frame))
	if err == nil {
		st.stats.meshMessages[0].Add(1)
		st.stats.meshBytes[0].Add(int64(len(frame)))
	}
	return err
}

func (st *meshStream) recv() ([]byte, error) {
	var b wrapperspb.BytesValue
	if err := st.cs.RecvMsg(&b); err != nil {
		return nil, err
	}
	if len(b.Value) < 1 {
		return nil, io.ErrUnexpectedEOF
	}
	st.stats.meshMessages[1].Add(1)
	st.stats.meshBytes[1].Add(int64(len(b.Value)))
	return b.Value, nil
}

func (st *meshStream) close() { st.once.Do(st.cancel) }

// finish ends the calling side after what it has sent, and leaves the stream open for what the
// other process still sends; whoever is reading closes it. It is closed anyway after a while.
func (st *meshStream) finish() {
	st.smu.Lock()
	st.finished = true
	_ = st.cs.CloseSend()
	st.smu.Unlock()
	time.AfterFunc(meshDial, st.close)
}

var errNoMesh = errors.New("this process has no mesh")

// open asks the process that holds the device's connection for a channel to it. src is the
// calling machine of a link, and clientType the kind of client of a client channel.
func (m *mesh) open(ctx context.Context, route *Route, kind, device, src, clientType string) (st *meshStream, err error) {
	if m == nil || route.Pod.MeshAddr == "" {
		return nil, errNoMesh
	}
	stats, k, began := &m.s.stats, meshKind(kind), time.Now()
	defer func() {
		failed := 0
		if err != nil {
			failed = 1
		}
		stats.meshOpens[k][failed].Add(1)
		if rec := m.s.meshOpenTime.Load(); rec != nil {
			(*rec)(time.Since(began).Seconds(), kind, err != nil)
		}
	}()
	cc, err := m.peer(route.Pod)
	if err != nil {
		return nil, err
	}
	// The stream outlives the request that opened it only as long as its owner keeps it.
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	sctx = metadata.AppendToOutgoingContext(sctx, "pod", route.Pod.ID, "token", route.Pod.MeshToken, "kind", kind,
		"device", device, "gen", strconv.FormatInt(route.Gen, 10), "owner", route.Owner, "src", src, "client", clientType)
	timer := time.AfterFunc(meshDial, cancel)
	cs, err := cc.NewStream(sctx, &meshStreamDesc, meshMethod)
	if err == nil {
		// The other process answers with its header once it has attached the channel; a
		// refusal arrives as the stream's end instead.
		var hdr metadata.MD
		if hdr, err = cs.Header(); err == nil && len(hdr.Get("pod")) == 0 {
			if err = cs.RecvMsg(&wrapperspb.BytesValue{}); err == nil {
				err = status.Error(codes.Internal, "a frame before the header")
			}
		}
	}
	if !timer.Stop() && err == nil {
		err = context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		switch status.Code(err) {
		case codes.Aborted, codes.Unauthenticated:
			m.drop(route.Pod.ID, "it is another process now")
		case codes.Unavailable:
			m.drop(route.Pod.ID, "unreachable")
		}
		return nil, err
	}
	stats.meshChannels[k].Add(1)
	return &meshStream{cs: cs, stats: stats, cancel: func() {
		stats.meshChannels[k].Add(-1)
		cancel()
	}}, nil
}

// served is the answering end of a channel on the mesh.
type served struct {
	ss   grpc.ServerStream
	in   chan []byte
	smu  sync.Mutex
	done chan struct{} // closed to end the stream
	once sync.Once
}

func newServed(ss grpc.ServerStream) *served {
	st := &served{ss: ss, in: make(chan []byte), done: make(chan struct{})}
	go func() {
		defer close(st.in)
		for {
			var b wrapperspb.BytesValue
			if err := ss.RecvMsg(&b); err != nil {
				return
			}
			if len(b.Value) < 1 {
				continue
			}
			select {
			case st.in <- b.Value:
			case <-ss.Context().Done():
				return
			}
		}
	}()
	return st
}

func (st *served) send(_ context.Context, frame []byte) error {
	st.smu.Lock()
	defer st.smu.Unlock()
	return st.ss.SendMsg(wrapperspb.Bytes(frame))
}

// end lets the handler return, which ends the stream after everything sent.
func (st *served) end() { st.once.Do(func() { close(st.done) }) }

func (st *served) next(ctx context.Context) ([]byte, error) {
	select {
	case b, ok := <-st.in:
		if !ok {
			return nil, io.EOF
		}
		return b, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-st.done:
		return nil, io.EOF
	}
}

func (m *mesh) serve(_ any, ss grpc.ServerStream) error {
	s := m.s
	md, _ := metadata.FromIncomingContext(ss.Context())
	get := func(k string) string {
		if v := md.Get(k); len(v) > 0 {
			return v[0]
		}
		return ""
	}
	if get("pod") != s.pod.ID {
		return status.Error(codes.Aborted, "this is another process")
	}
	if subtle.ConstantTimeCompare([]byte(get("token")), []byte(s.pod.MeshToken)) != 1 {
		return status.Error(codes.Unauthenticated, "bad mesh token")
	}
	gen, _ := strconv.ParseInt(get("gen"), 10, 64)
	h := s.local(get("device"), gen)
	if h == nil || h.owner != get("owner") {
		return status.Error(codes.NotFound, "the device's connection is not here")
	}
	st := newServed(ss)
	accept := func() error { return ss.SendHeader(metadata.Pairs("pod", s.pod.ID)) }
	switch get("kind") {
	case meshClient:
		// No traffic counter: what this sends goes over the mesh, and is counted as a WebSocket
		// message where it reaches the client's socket.
		c := newClientConn(nil, get("client"))
		c.wire = st
		ch, ok := h.attach(c)
		if !ok {
			return status.Error(codes.NotFound, "the device's connection is not here")
		}
		if err := accept(); err != nil {
			h.detach(ch, c)
			// No writer was started: end the count here, and let a close that a limit on what
			// is held began (shed) finish.
			c.held.end()
			close(c.drained)
			return err
		}
		s.carryClient(ss.Context(), h, ch, c, st.next)
		return nil
	case meshLink:
		src := get("src")
		if !validDeviceID(src) || src == h.id || !h.siblingReady() {
			return status.Error(codes.PermissionDenied, sc.ReasonNotAllowed)
		}
		l := s.newLink(h)
		if !h.addLink(l, 0) {
			l.held.end()
			return status.Error(codes.NotFound, "the device's connection is not here")
		}
		if err := accept(); err != nil {
			l.end(false, nil)
			return err
		}
		l.wire(func(kind byte, payload []byte) error { return st.send(nil, append([]byte{kind}, payload...)) },
			func(reason []byte) {
				_ = st.send(nil, append([]byte{sc.KindClose}, reason...))
				st.end()
			})
		// The target learns who is calling from the relay, and checks it against the key the
		// handshake proves.
		open, _ := json.Marshal(map[string]any{"v": 1, "sibling": src, "pattern": "IK"})
		if h.frame(l.ch, sc.KindOpen, open) != nil {
			l.shut([]byte(sc.ReasonHostGone))
			return nil
		}
		go l.writer()
		s.pumpLink(ss.Context(), l, st.next)
		return nil
	}
	return status.Error(codes.InvalidArgument, "unknown channel kind")
}

// pumpLink writes what the far end of a link sends to this end's machine, until either ends.
func (s *Server) pumpLink(ctx context.Context, l *link, next func(context.Context) ([]byte, error)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-l.done:
			// Whoever ended this end tells the far end why next (hangup), and that is what
			// ends the stream. Stopping here at once would end it first, and the far end
			// would read a stream with no reason as host_gone. So this only cuts off a far
			// end that is not taking the reason.
			t := time.NewTimer(meshDial)
			defer t.Stop()
			select {
			case <-t.C:
				cancel()
			case <-ctx.Done():
			}
		case <-ctx.Done():
		}
	}()
	for {
		frame, err := next(ctx)
		if err != nil {
			// The far end's process went away without a reason.
			l.farGone([]byte(sc.ReasonHostGone))
			return
		}
		kind, payload := frame[0], frame[1:]
		if kind == sc.KindClose {
			l.farGone(payload)
			return
		}
		s.Observe(kind, payload)
		if l.host.frame(l.ch, kind, payload) != nil {
			l.shut([]byte(sc.ReasonHostGone))
			return
		}
	}
}

// peerCount is how many other processes this one holds a mesh connection to.
func (m *mesh) peerCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.peers)
}
