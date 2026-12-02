// Package wire is the host agent's socket format: JSON-RPC 2.0 messages, one per WebSocket text
// frame. The method params and results (types.gen.go) and the method names (methods.gen.go) are
// generated from wire/host.openrpc.json by internal/tools/wiregen; change the document and run
// `go generate ./internal/host/wire` rather than editing them. This file is the hand-written
// envelope around them.
package wire

//go:generate go run ../../tools/wiregen

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
)

// Version is the JSON-RPC version every message carries.
const Version = "2.0"

// Limits of the wire (x-limits in the OpenRPC document).
const (
	// StreamChunk is the most raw bytes one stream.data carries.
	StreamChunk = 64 * 1024
	// StreamWindow is the most unacknowledged bytes a sender keeps in flight per channel.
	StreamWindow = 1024 * 1024
	// MessageLimit is the largest message either side accepts.
	MessageLimit = 32 * 1024 * 1024
)

// Error codes (components.errors).
const (
	CodeNotFound       = 404
	CodeConflict       = 409
	CodeBadParams      = 422
	CodeAgentError     = 500
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
)

// Message is one JSON-RPC 2.0 message: a request (method and id), a notification (method, no
// id) or a response (id with result or error). ID is kept raw so any id is echoed verbatim.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// IsRequest reports a message with a method and an id.
func (m *Message) IsRequest() bool { return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null" }

// IsNotification reports a message with a method and no id.
func (m *Message) IsNotification() bool { return m.Method != "" && !m.IsRequest() }

// IsResponse reports a message without a method.
func (m *Message) IsResponse() bool { return m.Method == "" }

// IDString is the id as a string ("" when it is not a JSON string).
func (m *Message) IDString() string {
	var s string
	if json.Unmarshal(m.ID, &s) != nil {
		return ""
	}
	return s
}

// Error is a JSON-RPC error object; it is also the Go error a handler returns to answer one.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

// Errorf builds an *Error.
func Errorf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// marshalParams encodes params; nil (or a JSON null) leaves params out, as JSON-RPC allows.
func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params)
	if err != nil || string(raw) == "null" {
		return nil, err
	}
	return raw, nil
}

// NewRequest builds a request with the id `<method>:<uuid>`.
func NewRequest(method string, params any) (*Message, string, error) {
	id := method + ":" + NewUUID()
	raw, err := marshalParams(params)
	if err != nil {
		return nil, "", err
	}
	idRaw, _ := json.Marshal(id)
	return &Message{JSONRPC: Version, ID: idRaw, Method: method, Params: raw}, id, nil
}

// NewNotification builds a notification.
func NewNotification(method string, params any) (*Message, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	return &Message{JSONRPC: Version, Method: method, Params: raw}, nil
}

// NewResult answers request id with result.
func NewResult(id json.RawMessage, result any) (*Message, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return &Message{JSONRPC: Version, ID: id, Result: raw}, nil
}

// NewError answers request id (null when unknown) with an error.
func NewError(id json.RawMessage, e *Error) *Message {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &Message{JSONRPC: Version, ID: id, Error: e}
}

// NewUUID returns a random (version 4) UUID.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Ptr returns a pointer to v (generated types use pointers for optional fields).
func Ptr[T any](v T) *T { return &v }

// Val returns *p, or def when p is nil.
func Val[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}
