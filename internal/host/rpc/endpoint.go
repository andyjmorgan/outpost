package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Endpoint is one JSON-RPC conversation: it pairs our requests with their answers, feeds
// stream.* to its channel table, and runs the other side's calls through the router. The
// transport underneath is whatever write sends on: the relay socket, or one client's
// encrypted channel.
type Endpoint struct {
	Ctx    context.Context
	Router *Router // nil: no routed methods
	Mux    *channel.Mux
	Logf   func(format string, args ...any)
	// Local, when set, sees each incoming request or notification first and reports whether
	// it handled it.
	Local func(msg *wire.Message) bool
	// Allow, when set, decides whether the caller may run a routed method.
	Allow func(method string) error
	// Who, when set, names the caller of each routed call (Call.Caller). It is asked per call,
	// since a channel's key can be trusted or replaced while the channel is open.
	Who func() Caller

	write   func(*wire.Message) error
	pmu     sync.Mutex
	pending map[string]chan *wire.Message
	ordered chan func()
}

// NewEndpoint returns an endpoint that sends with write. Call Run to serve inline methods.
func NewEndpoint(ctx context.Context, router *Router, write func(*wire.Message) error) *Endpoint {
	e := &Endpoint{Ctx: ctx, Router: router, write: write, pending: map[string]chan *wire.Message{},
		ordered: make(chan func(), 4096), Logf: func(string, ...any) {}}
	e.Mux = channel.NewMux(e)
	return e
}

// Notify sends a notification (channel.Sender).
func (e *Endpoint) Notify(method string, params any) error {
	msg, err := wire.NewNotification(method, params)
	if err != nil {
		return err
	}
	return e.write(msg)
}

// Call sends a request and waits for its answer.
func (e *Endpoint) Call(ctx context.Context, method string, params any) (*wire.Message, error) {
	msg, id, err := wire.NewRequest(method, params)
	if err != nil {
		return nil, err
	}
	ch := make(chan *wire.Message, 1)
	e.pmu.Lock()
	e.pending[id] = ch
	e.pmu.Unlock()
	defer func() {
		e.pmu.Lock()
		delete(e.pending, id)
		e.pmu.Unlock()
	}()
	if err := e.write(msg); err != nil {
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

// Dispatch handles one incoming message.
func (e *Endpoint) Dispatch(msg *wire.Message) {
	if msg.IsResponse() {
		e.pmu.Lock()
		ch := e.pending[msg.IDString()]
		e.pmu.Unlock()
		if ch != nil {
			ch <- msg
		}
		return
	}
	switch msg.Method {
	case wire.MethodStreamData:
		var p wire.StreamDataParams
		if json.Unmarshal(msg.Params, &p) == nil {
			e.Mux.HandleData(p)
		}
		return
	case wire.MethodStreamEof:
		var p wire.StreamEOFParams
		if json.Unmarshal(msg.Params, &p) == nil {
			e.Mux.HandleEOF(p)
		}
		return
	case wire.MethodStreamError:
		var p wire.StreamErrorParams
		if json.Unmarshal(msg.Params, &p) == nil {
			e.Mux.HandleError(p)
		}
		return
	case wire.MethodStreamAck:
		var p wire.StreamACKParams
		if json.Unmarshal(msg.Params, &p) == nil {
			e.Mux.HandleAck(p)
		}
		return
	}
	if e.Local != nil && e.Local(msg) {
		return
	}
	var h Handler
	var inline, ok bool
	if e.Router != nil {
		h, inline, ok = e.Router.Lookup(msg.Method)
	}
	if !ok {
		if msg.IsRequest() {
			text := "method not found: " + msg.Method
			for _, r := range wire.Reserved {
				if r == msg.Method {
					text = msg.Method + " is not implemented by this agent version"
				}
			}
			_ = e.write(wire.NewError(msg.ID, wire.Errorf(wire.CodeMethodNotFound, "%s", text)))
		}
		return
	}
	if e.Allow != nil {
		if err := e.Allow(msg.Method); err != nil {
			e.Answer(msg, nil, err)
			return
		}
	}
	call := &Call{Ctx: e.Ctx, Method: msg.Method, Params: msg.Params, Mux: e.Mux}
	if e.Who != nil {
		call.Caller = e.Who()
	}
	run := func() {
		defer func() {
			if r := recover(); r != nil {
				e.Logf("%s panicked: %v", msg.Method, r)
				e.Answer(msg, nil, fmt.Errorf("internal error in %s", msg.Method))
			}
		}()
		res, err := h(call)
		e.Answer(msg, res, err)
		if err == nil {
			call.RunAfter()
		}
	}
	if inline {
		select {
		case e.ordered <- run:
		case <-e.Ctx.Done():
		}
		return
	}
	go run()
}

// Run runs inline methods one at a time in arrival order, off the read loop, so a child that
// stops reading stdin cannot stall acks and pings. It returns when the context ends.
func (e *Endpoint) Run() {
	for {
		select {
		case f := <-e.ordered:
			f()
		case <-e.Ctx.Done():
			return
		}
	}
}

// Answer replies to a request; notifications get no answer.
func (e *Endpoint) Answer(msg *wire.Message, result any, err error) {
	if !msg.IsRequest() {
		return
	}
	if err != nil {
		_ = e.write(wire.NewError(msg.ID, AsWireError(err)))
		return
	}
	resp, merr := wire.NewResult(msg.ID, result)
	if merr != nil {
		_ = e.write(wire.NewError(msg.ID, wire.Errorf(wire.CodeAgentError, "marshal result: %v", merr)))
		return
	}
	_ = e.write(resp)
}
