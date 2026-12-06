// Package rpc dispatches JSON-RPC calls, from a client's encrypted channel or the relay socket,
// to typed handlers.
package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

// Call is one incoming request or notification.
type Call struct {
	Ctx    context.Context
	Method string
	Params json.RawMessage
	// Mux is the connection's channel table (channels a handler opens belong to it).
	Mux *channel.Mux
	// Caller is who sent the call. The zero Caller may do nothing beyond reaching the method,
	// so a handler that checks it refuses a caller nobody vouched for.
	Caller Caller
	after  []func()
}

// Caller is the key a call came from. The endpoint's Allow hook has already let it reach the
// method; a handler looks here when what it may do depends on the arguments as well.
type Caller struct {
	ClientID string // authenticated key, used to scope idempotent creations
	Scopes   []string
	// Delegated says the key is a grant held by a service acting for the owner, not one of the
	// owner's own browsers.
	Delegated bool
	// Name is what the machine lists the key as.
	Name string
	// Kind says what sort of caller this is: CallerKey (a browser's or a grant's key, as
	// Delegated tells), CallerLocal (a named agent on this machine, through the on-device MCP
	// server) or CallerSibling (another of the owner's machines).
	Kind string
	// Device is the machine a local or sibling caller acts from.
	Device string
	// SessionID is the kernel-attributed session ID when Kind == CallerLocal and the
	// caller connected over outpost-local under a tracked session process. It is never
	// populated from request parameters or remote channels.
	SessionID string
}

// Caller kinds.
const (
	CallerKey     = ""
	CallerLocal   = "local"
	CallerSibling = "sibling"
)

// LocalCaller is a session on this machine (device), through the on-device MCP server: it
// may do anything on the machine an owner's browser may, bar the account's own settings
// (admin), and it is always allowed, whatever the outside-app MCP setting says.
func LocalCaller(device string, scopes []string) Caller {
	return LocalSessionCaller(device, "", scopes)
}

// LocalSessionCaller is LocalCaller attributed to one local session on this machine.
func LocalSessionCaller(device, sessionID string, scopes []string) Caller {
	return Caller{ClientID: CallerLocal + ":" + device, Scopes: scopes, Kind: CallerLocal, Device: device, SessionID: sessionID}
}

// Stored is how a wake or schedule records who set it, to check it still may when it falls
// due: "" for an owner's browser (always), the key's client id for a grant (as before typed
// callers, so a rolled-back agent still reads it), and "local:<device>" or
// "sibling:<device>" for the other kinds. ok is false for a grant without a key.
func (c Caller) Stored() (string, bool) {
	switch {
	case c.Kind == CallerLocal || c.Kind == CallerSibling:
		return c.Kind + ":" + c.Device, c.Device != ""
	case c.Delegated:
		return c.ClientID, c.ClientID != ""
	}
	return "", true
}

// StoredCaller is a caller as Stored recorded it.
type StoredCaller struct {
	Kind string // CallerKey for a grant's client id, CallerLocal or CallerSibling
	ID   string // the client id, or the device
}

// ParseStored reads what Stored wrote ("" is an owner's browser: Kind CallerKey, no ID).
func ParseStored(s string) StoredCaller {
	if kind, dev, ok := strings.Cut(s, ":"); ok && (kind == CallerLocal || kind == CallerSibling) {
		return StoredCaller{Kind: kind, ID: dev}
	}
	return StoredCaller{Kind: CallerKey, ID: s}
}

// Has reports whether the caller holds scope.
func (c Caller) Has(scope string) bool { return slices.Contains(c.Scopes, scope) }

// After runs f once the answer has been written, so stream data a handler starts never
// precedes the result that names its channel.
func (c *Call) After(f func()) { c.after = append(c.after, f) }

// RunAfter runs the hooks registered with After (the connection calls it).
func (c *Call) RunAfter() {
	for _, f := range c.after {
		f()
	}
}

// Handler answers a call: a result to marshal, or an error (a *wire.Error keeps its code).
type Handler func(c *Call) (any, error)

type route struct {
	h      Handler
	inline bool
}

// Router maps method names to handlers.
type Router struct {
	routes map[string]route
}

// NewRouter returns an empty router.
func NewRouter() *Router { return &Router{routes: map[string]route{}} }

// Handle registers h for method. Inline handlers run one at a time in arrival order (stdin
// writes, resizes), on the endpoint's Run loop; the rest run concurrently.
func (r *Router) Handle(method string, h Handler, inline bool) {
	r.routes[method] = route{h: h, inline: inline}
}

// Lookup returns the handler for method.
func (r *Router) Lookup(method string) (Handler, bool, bool) {
	rt, ok := r.routes[method]
	return rt.h, rt.inline, ok
}

// Methods lists the registered method names, sorted.
func (r *Router) Methods() []string {
	out := make([]string, 0, len(r.routes))
	for name := range r.routes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Typed adapts fn to a Handler that decodes the params into P. Unknown fields are ignored, so a
// newer client can add optional fields without breaking older agents; missing params
// decode as the zero P.
func Typed[P any, R any](fn func(c *Call, p *P) (R, error)) Handler {
	return func(c *Call) (any, error) {
		var p P
		raw := bytes.TrimSpace(c.Params)
		// No params, null, or an empty by-position list all mean "no params".
		if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) && !bytes.Equal(raw, []byte("[]")) {
			if err := json.Unmarshal(c.Params, &p); err != nil {
				return nil, wire.Errorf(wire.CodeBadParams, "invalid params for %s: %v", c.Method, err)
			}
		}
		return fn(c, &p)
	}
}

// AsWireError turns any handler error into a JSON-RPC error object.
func AsWireError(err error) *wire.Error {
	var we *wire.Error
	if errors.As(err, &we) {
		return we
	}
	return &wire.Error{Code: wire.CodeAgentError, Message: err.Error()}
}

// Require returns a 422 naming the first empty field.
func Require(fields ...any) error {
	for i := 0; i+1 < len(fields); i += 2 {
		name, _ := fields[i].(string)
		switch v := fields[i+1].(type) {
		case string:
			if v == "" {
				return wire.Errorf(wire.CodeBadParams, "%s must be a non-empty string", name)
			}
		case []string:
			if len(v) == 0 {
				return wire.Errorf(wire.CodeBadParams, "%s must be a non-empty list", name)
			}
		default:
			panic(fmt.Sprintf("rpc.Require: unsupported type %T", v))
		}
	}
	return nil
}
