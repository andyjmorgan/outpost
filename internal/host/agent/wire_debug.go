package agent

import (
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// A debug capture belongs to the browser connection and session that opened it.
// It lives only in memory, outside the conversation store and shape telemetry.
type debugKey struct {
	mux       *channel.Mux
	sessionID string
}

type wireFrame struct {
	Seq       int64     `json:"seq"`
	At        time.Time `json:"at"`
	Direction string    `json:"direction"`
	Raw       string    `json:"raw"`
	Omitted   int       `json:"omitted,omitempty"`
}

const (
	debugFrames = 512
	debugBytes  = 4 << 20
)

type capture struct {
	frames  []wireFrame
	bytes   int
	seq     int64
	done    chan struct{}
	claimed bool
}

type wireDebug struct {
	mu       sync.Mutex
	captures map[debugKey]*capture
}

func (d *wireDebug) record(sessionID, direction string, line []byte) {
	if sessionID == "" {
		return // A catalog probe has no session.
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, c := range d.captures {
		if k.sessionID != sessionID {
			continue
		}
		size := min(len(line), debugBytes)
		for len(c.frames) >= debugFrames || c.bytes+size > debugBytes {
			c.bytes -= len(c.frames[0].Raw)
			c.frames[0] = wireFrame{}
			c.frames = c.frames[1:]
		}
		c.seq++
		c.frames = append(c.frames, wireFrame{c.seq, time.Now().UTC(), direction, string(line[:size]), len(line) - size})
		c.bytes += size
	}
}

// drop is called with d.mu held.
func (d *wireDebug) drop(k debugKey) {
	if c := d.captures[k]; c != nil {
		delete(d.captures, k)
		c.frames = nil
		close(c.done)
	}
}

// open runs with d.mu held. A prime starts capture before the session.start or fork
// command, so even the handshake is visible when the browser opens the session page.
func (d *wireDebug) open(k debugKey, prime bool) {
	if c := d.captures[k]; c != nil {
		if !prime {
			c.claimed = true
		}
		return
	}
	c := &capture{done: make(chan struct{}), claimed: !prime}
	d.captures[k] = c
	go func() {
		var expire <-chan time.Time
		if prime {
			timer := time.NewTimer(time.Minute)
			defer timer.Stop()
			expire = timer.C
		}
		for {
			select {
			case <-c.done:
				return
			case <-expire:
				d.mu.Lock()
				if d.captures[k] == c && !c.claimed {
					d.drop(k)
				}
				d.mu.Unlock()
				expire = nil
			case <-k.mux.Done():
				d.mu.Lock()
				if d.captures[k] == c {
					d.drop(k)
				}
				d.mu.Unlock()
				return
			}
		}
	}()
}

type debugPage struct {
	First  int64       `json:"first"`
	Last   int64       `json:"last"`
	Frames []wireFrame `json:"frames"`
}

func (c *capture) page(after int64) debugPage {
	page := debugPage{Frames: []wireFrame{}}
	if c == nil || len(c.frames) == 0 {
		return page
	}
	page.First, page.Last = c.frames[0].Seq, c.seq
	size := 0
	for _, f := range c.frames {
		if f.Seq <= after {
			continue
		}
		page.Frames = append(page.Frames, f)
		size += len(f.Raw)
		if size >= 256<<10 {
			break
		}
	}
	return page
}

func (p debugPage) wire() wire.SessionDebugPage {
	return wire.SessionDebugPage{First: p.First, Last: p.Last, Frames: wire.Each(p.Frames, func(f wireFrame) wire.Frame {
		return wire.Frame{Seq: f.Seq, At: wire.Time(f.At), Direction: wire.Direction(f.Direction), Raw: f.Raw, Omitted: wire.Opt(int64(f.Omitted))}
	})}
}

func (d *wireDebug) register(r *rpc.Router) {
	r.Handle(wire.MethodSessionDebug, rpc.Typed(func(call *rpc.Call, p *wire.SessionDebugParams) (any, error) {
		if p.SessionID == "" || len(p.SessionID) > 256 {
			return nil, wire.Errorf(wire.CodeBadParams, "invalid session id")
		}
		k := debugKey{call.Mux, p.SessionID}
		d.mu.Lock()
		defer d.mu.Unlock()
		switch p.Action {
		case wire.ActionClose:
			d.drop(k)
		case wire.ActionOpen, wire.ActionPrime:
			d.open(k, p.Action == wire.ActionPrime)
		case wire.ActionRead:
			return d.captures[k].page(wire.Val(p.After, 0)).wire(), nil
		default:
			return nil, wire.Errorf(wire.CodeBadParams, "invalid debug action")
		}
		return wire.EmptyResult{}, nil
	}), true) // Ordered: close/open on the same connection takes effect in the order sent.
}
