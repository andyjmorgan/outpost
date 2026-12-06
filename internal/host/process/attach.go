package process

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/ring"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Attachment binds a process to channels on one connection.
type Attachment struct {
	p        *Process
	mux      *channel.Mux
	chans    map[string]*channel.Channel
	from     map[string]int64
	ctx      context.Context
	cancel   context.CancelFunc
	started  bool
	startMu  sync.Mutex
	finished chan struct{}
}

// Attached reports whether the process has live channels.
func (p *Process) Attached() bool {
	p.attMu.Lock()
	defer p.attMu.Unlock()
	if p.att == nil {
		return false
	}
	select {
	case <-p.att.mux.Done():
		return false
	case <-p.att.ctx.Done():
		return false
	default:
		return true
	}
}

// Attach opens the process's channels on mux, replaying output from the given offsets (nil:
// from 0). An earlier attachment is ended first (its channels fail with "reattached"). Start the
// returned attachment once the answer naming its channels has been sent.
func (p *Process) Attach(mux *channel.Mux, from *wire.ProcessOffsets) (*Attachment, error) {
	offsets := map[string]int64{}
	for _, s := range p.streams {
		off := getOffset(from, s)
		if err := p.rings[s].Check(off); err != nil {
			code := wire.CodeBadParams
			if errors.Is(err, ring.ErrTrimmed) {
				code = wire.CodeConflict
			}
			return nil, wire.Errorf(code, "%s: %v", s, err)
		}
		offsets[s] = off
	}
	p.attMu.Lock()
	prev := p.att
	p.att = nil
	p.attMu.Unlock()
	if prev != nil {
		prev.end("reattached")
	}

	ctx, cancel := context.WithCancel(context.Background())
	a := &Attachment{p: p, mux: mux, chans: map[string]*channel.Channel{}, from: offsets, ctx: ctx, cancel: cancel,
		finished: make(chan struct{})}
	stdinPos := p.StdinPos()
	for _, s := range p.streams {
		ch, err := mux.Open(channel.Options{Inbound: s == TTY, OutOffset: offsets[s], InOffset: stdinPos})
		if err != nil {
			a.end("")
			return nil, err
		}
		a.chans[s] = ch
	}
	if p.ptmx == nil && p.HasStdin() {
		ch, err := mux.Open(channel.Options{Inbound: true, InOffset: stdinPos})
		if err != nil {
			a.end("")
			return nil, err
		}
		a.chans[Stdin] = ch
	}
	p.attMu.Lock()
	p.att = a
	p.attMu.Unlock()
	return a, nil
}

// Channels returns the attachment's channel ids.
func (a *Attachment) Channels() wire.ProcessChannels {
	var c wire.ProcessChannels
	for name, ch := range a.chans {
		id := wire.Ptr(ch.ID)
		switch name {
		case Stdout:
			c.Stdout = id
		case Stderr:
			c.Stderr = id
		case Stdin:
			c.Stdin = id
		case TTY:
			c.TTY = id
		}
	}
	return c
}

// Offsets returns where each replay starts, and the stdin position.
func (a *Attachment) Offsets() wire.ProcessOffsets {
	var o wire.ProcessOffsets
	for s, off := range a.from {
		setOffset(&o, s, off)
	}
	if a.p.stdin != nil {
		o.Stdin = wire.Ptr(a.p.StdinPos())
	}
	return o
}

// Finished is closed when the attachment ended (process exited and reported, socket gone, or
// replaced).
func (a *Attachment) Finished() <-chan struct{} { return a.finished }

// Start forwards output and input. After every output channel reached eof and the process
// exited, it sends process.exited and closes the channels.
func (a *Attachment) Start() {
	a.startMu.Lock()
	if a.started {
		a.startMu.Unlock()
		return
	}
	a.started = true
	a.startMu.Unlock()

	var outputs sync.WaitGroup
	ok := make(chan bool, len(a.p.streams))
	for _, s := range a.p.streams {
		ch, rg, from := a.chans[s], a.p.rings[s], a.from[s]
		outputs.Go(func() { ok <- forward(a.ctx, rg, ch, from) })
	}
	if ch := a.inputChannel(); ch != nil {
		go a.feed(ch)
	}
	go func() {
		defer close(a.finished)
		outputs.Wait()
		close(ok)
		for good := range ok {
			if !good {
				a.end("")
				return
			}
		}
		select {
		case <-a.p.exited:
		case <-a.ctx.Done():
			return
		}
		code, sig, _ := a.p.ExitStatus()
		params := wire.ProcessExitedParams{ID: a.p.ID, PID: int64(a.p.PID), ExitCode: int64(code), Offsets: a.p.Offsets()}
		if sig != "" {
			params.Signal = wire.Ptr(sig)
		}
		_ = a.mux.Notify(wire.MethodProcessExited, params)
		a.end("")
	}()
}

func (a *Attachment) inputChannel() *channel.Channel {
	if ch := a.chans[TTY]; ch != nil {
		return ch
	}
	return a.chans[Stdin]
}

// feed writes what arrives on the input channel to the process, acknowledging each chunk once
// written (so a child that does not read holds the client back). eof closes stdin.
func (a *Attachment) feed(ch *channel.Channel) {
	for {
		data, err := ch.Read(a.ctx)
		if errors.Is(err, io.EOF) {
			_ = a.p.CloseStdin()
			if a.p.ptmx == nil {
				ch.Close()
			}
			return
		}
		if err != nil {
			return
		}
		if _, _, err := a.p.WriteStdin(data, nil); err != nil {
			if a.p.ptmx == nil {
				ch.Fail(wire.CodeConflict, err.Error())
			}
			return
		}
		ch.Ack(len(data))
	}
}

// forward copies a ring to a channel from an offset; true when it reached the stream's end.
func forward(ctx context.Context, rg *ring.Ring, ch *channel.Channel, from int64) bool {
	pos := from
	for {
		data, closed, wait, err := rg.ReadAt(pos, wire.StreamChunk)
		if err != nil {
			// The reader fell more than the ring behind (output faster than the client reads it).
			ch.Fail(wire.CodeConflict, "output lost: "+err.Error())
			return false
		}
		if len(data) > 0 {
			if err := ch.Write(ctx, data); err != nil {
				return false
			}
			pos += int64(len(data))
			continue
		}
		if closed {
			return ch.CloseWrite() == nil
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return false
		case <-ch.Done():
			return false
		}
	}
}

// end stops the attachment; with a reason its open channels fail with it.
func (a *Attachment) end(reason string) {
	// The channels are failed before the attachment is cancelled: cancelled first, its own
	// goroutines could close them quietly, and the connection would never hear the reason.
	for _, ch := range a.chans {
		if reason != "" {
			ch.Fail(wire.CodeConflict, reason)
		} else {
			ch.Close()
		}
	}
	a.cancel()
	a.p.attMu.Lock()
	if a.p.att == a {
		a.p.att = nil
	}
	a.p.attMu.Unlock()
	a.startMu.Lock()
	if !a.started {
		a.started = true
		close(a.finished)
	}
	a.startMu.Unlock()
}
